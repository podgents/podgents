package metrics

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// netResponsePlugin probes TCP/UDP endpoints for reachability and optional banner match.
type netResponseInstance struct {
	Labels      map[string]string `toml:"labels"`
	Targets     []string          `toml:"targets"`
	Protocol    string            `toml:"protocol"`
	Timeout     any               `toml:"timeout"`
	ReadTimeout any               `toml:"read_timeout"`
	Send        string            `toml:"send"`
	Expect      string            `toml:"expect"`

	timeout     time.Duration
	readTimeout time.Duration
}

type netResponsePlugin struct {
	commonPluginConfig
	Instances []netResponseInstance `toml:"instances"`
}

func (p *netResponsePlugin) common() *commonPluginConfig { return &p.commonPluginConfig }

func buildNetResponsePlugin(fileName string, raw []byte) (nativePlugin, error) {
	p := &netResponsePlugin{}
	if err := decodeCategraf(configFile{name: fileName, data: raw}, p); err != nil {
		return nil, err
	}
	for i := range p.Instances {
		inst := &p.Instances[i]
		if inst.Protocol == "" {
			inst.Protocol = "tcp"
		}
		var err error
		if inst.timeout, err = parseDurationField(inst.Timeout, 3*time.Second); err != nil {
			return nil, fmt.Errorf("Categraf %s: %w", fileName, err)
		}
		if inst.readTimeout, err = parseDurationField(inst.ReadTimeout, 3*time.Second); err != nil {
			return nil, fmt.Errorf("Categraf %s: %w", fileName, err)
		}
	}
	return p, nil
}

func (p *netResponsePlugin) gather(out *sampleSink) error {
	for i := range p.Instances {
		inst := &p.Instances[i]
		for _, target := range inst.Targets {
			start := time.Now()
			conn, err := net.DialTimeout(inst.Protocol, target, inst.timeout)
			elapsed := time.Since(start).Seconds()
			lbl := map[string]string{"target": target, "protocol": inst.Protocol}
			if err != nil {
				code, res := 2.0, "connection_failed"
				var netErr net.Error
				if errors.As(err, &netErr) && netErr.Timeout() {
					code, res = 1.0, "timeout"
				}
				lbl["result"] = res
				out.add("net_response_result_code", code, lbl, inst.Labels)
				out.add("net_response_response_time", elapsed, lbl, inst.Labels)
				continue
			}
			code, res := 0.0, "success"
			if inst.Send != "" {
				_ = conn.SetWriteDeadline(time.Now().Add(inst.timeout))
				_, _ = conn.Write([]byte(inst.Send))
			}
			if inst.Expect != "" {
				_ = conn.SetReadDeadline(time.Now().Add(inst.readTimeout))
				buf := make([]byte, 4096)
				n, rerr := conn.Read(buf)
				if rerr != nil {
					code, res = 3.0, "read_failed"
				} else if !strings.Contains(string(buf[:n]), inst.Expect) {
					code, res = 4.0, "string_mismatch"
				}
			}
			_ = conn.Close()
			lbl["result"] = res
			out.add("net_response_result_code", code, lbl, inst.Labels)
			out.add("net_response_response_time", elapsed, lbl, inst.Labels)
		}
	}
	return nil
}

// pingPlugin executes ICMP echo checks via system ping.
type pingInstance struct {
	Labels       map[string]string `toml:"labels"`
	Targets      []string          `toml:"targets"`
	Count        int               `toml:"count"`
	PingInterval float64           `toml:"ping_interval"`
	Timeout      float64           `toml:"timeout"`
	Method       string            `toml:"method"`
	Interface    string            `toml:"interface"`
	IPv6         bool              `toml:"ipv6"`
}

type pingPlugin struct {
	commonPluginConfig
	Instances []pingInstance `toml:"instances"`
}

func (p *pingPlugin) common() *commonPluginConfig { return &p.commonPluginConfig }

func buildPingPlugin(fileName string, raw []byte) (nativePlugin, error) {
	p := &pingPlugin{}
	if err := decodeCategraf(configFile{name: fileName, data: raw}, p); err != nil {
		return nil, err
	}
	return p, nil
}

func (p *pingPlugin) gather(out *sampleSink) error {
	for _, inst := range p.Instances {
		count := inst.Count
		if count <= 0 {
			count = 3
		}
		timeoutSec := inst.Timeout
		if timeoutSec <= 0 {
			timeoutSec = float64(count)*2 + 3
		}
		for _, target := range inst.Targets {
			lbl := map[string]string{"target": target}
			if strings.TrimSpace(target) == "" || strings.HasPrefix(strings.TrimSpace(target), "-") {
				out.add("ping_result_code", 1, lbl, inst.Labels)
				out.add("ping_percent_packet_loss", 100, lbl, inst.Labels)
				continue
			}
			ctx, cancel := context.WithTimeout(context.Background(), time.Duration(timeoutSec*float64(time.Second)))
			args := []string{"-c", strconv.Itoa(count)}
			if runtime.GOOS == "linux" {
				args = append(args, "-W", "2")
			}
			args = append(args, target)
			rawOut, err := exec.CommandContext(ctx, "ping", args...).CombinedOutput()
			cancel()
			tx, rx, loss, minMS, avgMS, maxMS, ok := parsePingOutput(string(rawOut))
			if !ok || (err != nil && rx == 0) {
				out.add("ping_result_code", 1, lbl, inst.Labels)
				if ok {
					out.add("ping_packets_transmitted", float64(tx), lbl, inst.Labels)
					out.add("ping_packets_received", float64(rx), lbl, inst.Labels)
					out.add("ping_percent_packet_loss", loss, lbl, inst.Labels)
				} else {
					out.add("ping_percent_packet_loss", 100, lbl, inst.Labels)
				}
				continue
			}
			out.add("ping_result_code", 0, lbl, inst.Labels)
			out.add("ping_packets_transmitted", float64(tx), lbl, inst.Labels)
			out.add("ping_packets_received", float64(rx), lbl, inst.Labels)
			out.add("ping_percent_packet_loss", loss, lbl, inst.Labels)
			if avgMS > 0 {
				out.add("ping_minimum_response_ms", minMS, lbl, inst.Labels)
				out.add("ping_average_response_ms", avgMS, lbl, inst.Labels)
				out.add("ping_maximum_response_ms", maxMS, lbl, inst.Labels)
			}
		}
	}
	return nil
}

func parsePingOutput(output string) (tx, rx int, loss, minMS, avgMS, maxMS float64, ok bool) {
	for _, line := range strings.Split(output, "\n") {
		if strings.Contains(line, "packets transmitted") {
			fields := strings.Fields(line)
			if len(fields) >= 4 {
				tx, _ = strconv.Atoi(fields[0])
				rx, _ = strconv.Atoi(fields[3])
				ok = true
			}
			for _, f := range fields {
				if strings.HasSuffix(f, "%") {
					loss, _ = strconv.ParseFloat(strings.TrimSuffix(f, "%"), 64)
					break
				}
			}
		}
		if idx := strings.Index(line, " = "); idx != -1 && (strings.Contains(line, "min/avg/max") || strings.Contains(line, "round-trip")) {
			rttFields := strings.Fields(line[idx+3:])
			if len(rttFields) > 0 {
				parts := strings.Split(rttFields[0], "/")
				if len(parts) >= 3 {
					minMS, _ = strconv.ParseFloat(parts[0], 64)
					avgMS, _ = strconv.ParseFloat(parts[1], 64)
					maxMS, _ = strconv.ParseFloat(parts[2], 64)
				}
			}
		}
	}
	return
}
