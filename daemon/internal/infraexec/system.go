package infraexec

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// SystemFacts is the local facts collected during preflight. It describes only this machine, not cluster state.
type SystemFacts struct {
	GOOS               string   `json:"os"`
	GOARCH             string   `json:"arch"`
	EffectiveUID       int      `json:"effective_uid"`
	CPUMillicores      int      `json:"cpu_millicores"`
	MemoryBytes        int64    `json:"memory_bytes"`
	DiskFreeBytes      int64    `json:"disk_free_bytes"`
	PortsInUse         []int    `json:"ports_in_use,omitempty"`
	ExistingComponents []string `json:"existing_components,omitempty"`
	Hostname           string   `json:"hostname"`
	PrimaryIP          string   `json:"primary_ip,omitempty"`
	// IPv4Addresses lists all non-loopback IPv4 addresses in interface and address order (deterministic).
	// On multi-NIC machines the controller may not reach the first address, so cluster install adds
	// all addresses to the TLS SAN and the controller picks the reachable one after actual connectivity checks.
	IPv4Addresses []string `json:"ipv4_addresses,omitempty"`
	KernelRelease string   `json:"kernel_release,omitempty"`
}

// kubernetesComponentPaths are evidence locations for existing Kubernetes components.
// A match on any entry means an existing cluster/component: never overwrite or reinstall, report unsupported.
var kubernetesComponentPaths = []string{
	"/usr/local/bin/k3s",
	"/usr/local/bin/rke2",
	"/usr/bin/rke2",
	"/usr/local/bin/kubelet",
	"/usr/bin/kubelet",
	"/usr/bin/kubeadm",
	"/etc/rancher/k3s",
	"/var/lib/rancher/k3s",
	"/etc/rancher/rke2",
	"/var/lib/rancher/rke2",
	"/etc/kubernetes",
	"/var/lib/kubelet",
}

// kubernetesProcessNames are the names of running Kubernetes processes.
var kubernetesProcessNames = []string{"k3s", "k3s-server", "k3s-agent", "rke2", "rke2-server", "rke2-agent",
	"kubelet", "kubeadm", "kube-apiserver", "kube-controller", "kube-scheduler", "etcd"}

// probeSystem collects local facts. Non-Linux platforms return only OS/arch and are rejected by preflight.
func probeSystem() (SystemFacts, error) {
	facts := SystemFacts{
		GOOS:          runtime.GOOS,
		GOARCH:        runtime.GOARCH,
		EffectiveUID:  os.Geteuid(),
		CPUMillicores: runtime.NumCPU() * 1000,
	}
	facts.Hostname, _ = os.Hostname()
	facts.IPv4Addresses = ipv4Addresses()
	if len(facts.IPv4Addresses) > 0 {
		facts.PrimaryIP = facts.IPv4Addresses[0]
	}
	if facts.GOOS != "linux" {
		return facts, nil
	}
	if release, err := os.ReadFile("/proc/sys/kernel/osrelease"); err == nil {
		facts.KernelRelease = strings.TrimSpace(string(release))
	}
	if memory, err := memoryTotalBytes("/proc/meminfo"); err == nil {
		facts.MemoryBytes = memory
	}
	if free, err := diskFreeBytes("/var/lib"); err == nil {
		facts.DiskFreeBytes = free
	}
	facts.ExistingComponents = existingComponents("/proc")
	return facts, nil
}

// memoryTotalBytes parses MemTotal from /proc/meminfo (in kB).
func memoryTotalBytes(path string) (int64, error) {
	file, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer func() { _ = file.Close() }()
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "MemTotal:") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			return 0, errors.New("meminfo MemTotal malformed")
		}
		kilobytes, err := strconv.ParseInt(fields[1], 10, 64)
		if err != nil {
			return 0, err
		}
		return kilobytes * 1024, nil
	}
	return 0, errors.New("meminfo MemTotal missing")
}

// existingComponents returns matched evidence of existing Kubernetes components (paths or processes).
func existingComponents(procRoot string) []string {
	found := make([]string, 0, 2)
	for _, path := range kubernetesComponentPaths {
		if _, err := os.Stat(path); err == nil {
			found = append(found, path)
		}
	}
	entries, err := os.ReadDir(procRoot)
	if err != nil {
		return found
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		if _, err := strconv.Atoi(entry.Name()); err != nil {
			continue
		}
		payload, err := os.ReadFile(filepath.Join(procRoot, entry.Name(), "comm"))
		if err != nil {
			continue
		}
		name := strings.TrimSpace(string(payload))
		for _, candidate := range kubernetesProcessNames {
			if name == candidate {
				found = append(found, "process:"+name)
				break
			}
		}
	}
	return found
}

// isVirtualNetworkInterface reports whether an interface belongs to a container, bridge, or overlay network
// whose addresses are not reachable from external nodes or the control plane.
func isVirtualNetworkInterface(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	for _, prefix := range []string{
		"docker", "cni", "virbr", "br-", "flannel", "veth",
		"cali", "tunl", "vxlan", "kube-ipvs", "cilium", "lxc", "podman",
	} {
		if strings.HasPrefix(lower, prefix) {
			return true
		}
	}
	return false
}

// ipv4Addresses returns all non-loopback IPv4 addresses on host interfaces ordered by interface and address.
func ipv4Addresses() []string {
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	out := make([]string, 0, 4)
	for _, item := range interfaces {
		if item.Flags&net.FlagUp == 0 || item.Flags&net.FlagLoopback != 0 {
			continue
		}
		if isVirtualNetworkInterface(item.Name) {
			continue
		}
		addresses, err := item.Addrs()
		if err != nil {
			continue
		}
		for _, address := range addresses {
			ipNet, ok := address.(*net.IPNet)
			if !ok {
				continue
			}
			ip := ipNet.IP.To4()
			if ip == nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
				continue
			}
			out = append(out, ip.String())
		}
	}
	return out
}

// portAvailable tries to bind the port to check whether it is in use.
// Port 8472 is Flannel VXLAN and is verified over UDP; all other cluster ports use TCP.
func portAvailable(port int) bool {
	if port == 8472 {
		conn, err := net.ListenPacket("udp", fmt.Sprintf("0.0.0.0:%d", port))
		if err != nil {
			return false
		}
		_ = conn.Close()
		return true
	}
	listener, err := net.Listen("tcp", fmt.Sprintf("0.0.0.0:%d", port))
	if err != nil {
		return false
	}
	_ = listener.Close()
	return true
}

// waitFor retries a check at the given interval until it succeeds, times out, or attempts run out.
func waitFor(ctx context.Context, attempts int, interval time.Duration, check func(context.Context) (bool, error)) (bool, error) {
	var lastErr error
	for attempt := 0; attempt < attempts; attempt++ {
		ok, err := check(ctx)
		if err == nil && ok {
			return true, nil
		}
		if err != nil {
			lastErr = err
		}
		if attempt == attempts-1 {
			break
		}
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-time.After(interval):
		}
	}
	if lastErr != nil {
		return false, lastErr
	}
	return false, nil
}
