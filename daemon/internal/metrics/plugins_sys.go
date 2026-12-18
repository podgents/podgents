package metrics

import (
	"context"
	"fmt"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/shirou/gopsutil/v4/host"
	"github.com/shirou/gopsutil/v4/load"
	gopsnet "github.com/shirou/gopsutil/v4/net"
	"github.com/shirou/gopsutil/v4/process"
)

// netPlugin collects per-interface network counters.
type netPlugin struct {
	commonPluginConfig
	Interfaces           []string          `toml:"interfaces"`
	IgnoreProtocolStats  bool              `toml:"ignore_protocol_stats"`
	CollectProtocolStats bool              `toml:"collect_protocol_stats"`
	Mapping              map[string]string `toml:"mapping"`
	ifaceFilter          *globFilter
}

func (p *netPlugin) common() *commonPluginConfig { return &p.commonPluginConfig }

func buildNetPlugin(fileName string, raw []byte) (nativePlugin, error) {
	p := &netPlugin{}
	if err := decodeCategraf(configFile{name: fileName, data: raw}, p); err != nil {
		return nil, err
	}
	var err error
	if p.ifaceFilter, err = compileGlobFilter(p.Interfaces); err != nil {
		return nil, fmt.Errorf("Categraf %s: %w", fileName, err)
	}
	return p, nil
}

func (p *netPlugin) gather(out *sampleSink) error {
	stats, err := gopsnet.IOCounters(true)
	if err != nil {
		return err
	}
	for _, st := range stats {
		if p.ifaceFilter != nil && !p.ifaceFilter.match(st.Name) {
			continue
		}
		iface := st.Name
		if mapped, ok := p.Mapping[iface]; ok && mapped != "" {
			iface = mapped
		}
		lbl := map[string]string{"interface": iface}
		out.add("net_bytes_sent", float64(st.BytesSent), lbl)
		out.add("net_bytes_recv", float64(st.BytesRecv), lbl)
		out.add("net_packets_sent", float64(st.PacketsSent), lbl)
		out.add("net_packets_recv", float64(st.PacketsRecv), lbl)
		out.add("net_err_in", float64(st.Errin), lbl)
		out.add("net_err_out", float64(st.Errout), lbl)
		out.add("net_drop_in", float64(st.Dropin), lbl)
		out.add("net_drop_out", float64(st.Dropout), lbl)
	}
	return nil
}

// systemPlugin collects load average, uptime, CPU count, and user count.
type systemPlugin struct {
	commonPluginConfig
	CollectUserNumber bool `toml:"collect_user_number"`
}

func (p *systemPlugin) common() *commonPluginConfig { return &p.commonPluginConfig }

func buildSystemPlugin(fileName string, raw []byte) (nativePlugin, error) {
	p := &systemPlugin{}
	if err := decodeCategraf(configFile{name: fileName, data: raw}, p); err != nil {
		return nil, err
	}
	return p, nil
}

func (p *systemPlugin) gather(out *sampleSink) error {
	nCPUs := runtime.NumCPU()
	if nCPUs < 1 {
		nCPUs = 1
	}
	out.add("system_n_cpus", float64(nCPUs), nil)
	if avg, err := load.Avg(); err == nil {
		out.add("system_load1", avg.Load1, nil)
		out.add("system_load5", avg.Load5, nil)
		out.add("system_load15", avg.Load15, nil)
		out.add("system_load_norm_1", avg.Load1/float64(nCPUs), nil)
		out.add("system_load_norm_5", avg.Load5/float64(nCPUs), nil)
		out.add("system_load_norm_15", avg.Load15/float64(nCPUs), nil)
	}
	if up, err := host.Uptime(); err == nil {
		out.add("system_uptime", float64(up), nil)
	}
	if p.CollectUserNumber {
		if users, err := host.Users(); err == nil {
			out.add("system_n_users", float64(len(users)), nil)
		}
	}
	return nil
}

// processesPlugin collects aggregate host process counts by state.
type processesPlugin struct {
	commonPluginConfig
	ForcePS   bool `toml:"force_ps"`
	ForceProc bool `toml:"force_proc"`
}

func (p *processesPlugin) common() *commonPluginConfig { return &p.commonPluginConfig }

func buildProcessesPlugin(fileName string, raw []byte) (nativePlugin, error) {
	p := &processesPlugin{}
	if err := decodeCategraf(configFile{name: fileName, data: raw}, p); err != nil {
		return nil, err
	}
	return p, nil
}

func (p *processesPlugin) gather(out *sampleSink) error {
	if runtime.GOOS == "darwin" || p.ForcePS {
		if total, running, sleeping, stopped, zombies, blocked, idle, ok := gatherProcessesPS(); ok {
			out.add("processes_total", float64(total), nil)
			out.add("processes_running", float64(running), nil)
			out.add("processes_sleeping", float64(sleeping), nil)
			out.add("processes_stopped", float64(stopped), nil)
			out.add("processes_zombies", float64(zombies), nil)
			out.add("processes_blocked", float64(blocked), nil)
			out.add("processes_idle", float64(idle), nil)
			return nil
		}
	}
	procs, err := process.Processes()
	if err != nil {
		return err
	}
	var running, sleeping, stopped, zombies, blocked, idle int
	for _, proc := range procs {
		statuses, err := proc.Status()
		if err != nil || len(statuses) == 0 {
			continue
		}
		switch statuses[0] {
		case process.Running:
			running++
		case process.Sleep:
			sleeping++
		case process.Stop:
			stopped++
		case process.Zombie:
			zombies++
		case process.Blocked, process.Wait:
			blocked++
		case process.Idle:
			idle++
		}
	}
	out.add("processes_total", float64(len(procs)), nil)
	out.add("processes_running", float64(running), nil)
	out.add("processes_sleeping", float64(sleeping), nil)
	out.add("processes_stopped", float64(stopped), nil)
	out.add("processes_zombies", float64(zombies), nil)
	out.add("processes_blocked", float64(blocked), nil)
	out.add("processes_idle", float64(idle), nil)
	return nil
}

func gatherProcessesPS() (total, running, sleeping, stopped, zombies, blocked, idle int, ok bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	raw, err := exec.CommandContext(ctx, "ps", "-axo", "stat=").Output()
	if err != nil {
		return 0, 0, 0, 0, 0, 0, 0, false
	}
	for _, line := range strings.Split(string(raw), "\n") {
		s := strings.TrimSpace(line)
		if s == "" {
			continue
		}
		total++
		switch s[0] {
		case 'R':
			running++
		case 'S':
			sleeping++
		case 'T':
			stopped++
		case 'Z':
			zombies++
		case 'U', 'D':
			blocked++
		case 'I':
			idle++
		}
	}
	return total, running, sleeping, stopped, zombies, blocked, idle, true
}

// procstatPlugin monitors matching processes by executable, cmdline, or user.
type procstatInstance struct {
	Labels                 map[string]string `toml:"labels"`
	SearchExecSubstring    string            `toml:"search_exec_substring"`
	SearchCmdlineSubstring string            `toml:"search_cmdline_substring"`
	SearchWinService       string            `toml:"search_win_service"`
	SearchUser             string            `toml:"search_user"`
	GatherTotal            *bool             `toml:"gather_total"`
	GatherPerPID           bool              `toml:"gather_per_pid"`
	GatherMoreMetrics      []string          `toml:"gather_more_metrics"`
	Mode                   string            `toml:"mode"`
}

type procstatPlugin struct {
	commonPluginConfig
	Instances []procstatInstance `toml:"instances"`
}

func (p *procstatPlugin) common() *commonPluginConfig { return &p.commonPluginConfig }

func buildProcstatPlugin(fileName string, raw []byte) (nativePlugin, error) {
	p := &procstatPlugin{}
	if err := decodeCategraf(configFile{name: fileName, data: raw}, p); err != nil {
		return nil, err
	}
	return p, nil
}

func (p *procstatPlugin) gather(out *sampleSink) error {
	if len(p.Instances) == 0 {
		return nil
	}
	procs, err := process.Processes()
	if err != nil {
		return err
	}
	for _, inst := range p.Instances {
		var count int
		var totalCPU float64
		var totalRSS uint64
		for _, proc := range procs {
			if !matchProc(proc, inst) {
				continue
			}
			count++
			cpuPct, _ := proc.CPUPercent()
			memInfo, _ := proc.MemoryInfo()
			totalCPU += cpuPct
			if memInfo != nil {
				totalRSS += memInfo.RSS
			}
			if inst.GatherPerPID {
				lbl := map[string]string{
					"pid":          fmt.Sprintf("%d", proc.Pid),
					"search_value": procSearchLabel(inst),
				}
				out.add("procstat_cpu_usage", cpuPct, lbl, inst.Labels)
				if memInfo != nil {
					out.add("procstat_mem_rss", float64(memInfo.RSS), lbl, inst.Labels)
					out.add("procstat_mem_vms", float64(memInfo.VMS), lbl, inst.Labels)
				}
			}
		}
		if inst.GatherTotal == nil || *inst.GatherTotal {
			lbl := map[string]string{"search_value": procSearchLabel(inst)}
			out.add("procstat_lookup_count", float64(count), lbl, inst.Labels)
			out.add("procstat_cpu_usage", totalCPU, lbl, inst.Labels)
			out.add("procstat_mem_rss", float64(totalRSS), lbl, inst.Labels)
		}
	}
	return nil
}

func matchProc(proc *process.Process, inst procstatInstance) bool {
	if inst.SearchExecSubstring == "" && inst.SearchCmdlineSubstring == "" && inst.SearchUser == "" {
		return false
	}
	if inst.SearchExecSubstring != "" {
		name, err := proc.Name()
		if err != nil || !strings.Contains(name, inst.SearchExecSubstring) {
			return false
		}
	}
	if inst.SearchCmdlineSubstring != "" {
		cmd, err := proc.Cmdline()
		if err != nil || !strings.Contains(cmd, inst.SearchCmdlineSubstring) {
			return false
		}
	}
	if inst.SearchUser != "" {
		user, err := proc.Username()
		if err != nil || user != inst.SearchUser {
			return false
		}
	}
	return true
}

func procSearchLabel(inst procstatInstance) string {
	if inst.SearchExecSubstring != "" {
		return inst.SearchExecSubstring
	}
	if inst.SearchCmdlineSubstring != "" {
		return inst.SearchCmdlineSubstring
	}
	return inst.SearchUser
}
