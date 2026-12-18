package metrics

import (
	"fmt"
	"strings"
	"sync"

	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/disk"
	"github.com/shirou/gopsutil/v4/mem"
)

// cpuPlugin collects host CPU utilization percentages.
type cpuPlugin struct {
	commonPluginConfig
	CollectPerCPU  bool `toml:"collect_per_cpu"`
	PerCPU         bool `toml:"percpu"`
	TotalCPU       bool `toml:"totalcpu"`
	ReportActive   bool `toml:"report_active"`
	CollectCPUTime bool `toml:"collect_cpu_time"`

	mu   sync.Mutex
	prev map[string]cpu.TimesStat
}

func (p *cpuPlugin) common() *commonPluginConfig { return &p.commonPluginConfig }

func buildCPUPlugin(fileName string, raw []byte) (nativePlugin, error) {
	p := &cpuPlugin{TotalCPU: true, ReportActive: true}
	if err := decodeCategraf(configFile{name: fileName, data: raw}, p); err != nil {
		return nil, err
	}
	return p, nil
}

func (p *cpuPlugin) gather(out *sampleSink) error {
	perCPU := p.CollectPerCPU || p.PerCPU
	totalStats, err := cpu.Times(false)
	if err != nil {
		return err
	}
	var all []cpu.TimesStat
	if p.TotalCPU || !perCPU {
		all = append(all, totalStats...)
	}
	if perCPU {
		if per, err := cpu.Times(true); err == nil {
			all = append(all, per...)
		}
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	if p.prev == nil {
		p.prev = make(map[string]cpu.TimesStat, len(all))
	}
	for _, cur := range all {
		prev, hasPrev := p.prev[cur.CPU]
		p.prev[cur.CPU] = cur
		lbl := map[string]string{"cpu": cur.CPU}
		var dUser, dSys, dIdle, dNice, dIowait, dIrq, dSoftirq, dSteal, dGuest, dGuestNice float64
		if hasPrev {
			dUser = nonNeg(cur.User - prev.User)
			dSys = nonNeg(cur.System - prev.System)
			dIdle = nonNeg(cur.Idle - prev.Idle)
			dNice = nonNeg(cur.Nice - prev.Nice)
			dIowait = nonNeg(cur.Iowait - prev.Iowait)
			dIrq = nonNeg(cur.Irq - prev.Irq)
			dSoftirq = nonNeg(cur.Softirq - prev.Softirq)
			dSteal = nonNeg(cur.Steal - prev.Steal)
			dGuest = nonNeg(cur.Guest - prev.Guest)
			dGuestNice = nonNeg(cur.GuestNice - prev.GuestNice)
		} else {
			dUser, dSys, dIdle, dNice = cur.User, cur.System, cur.Idle, cur.Nice
			dIowait, dIrq, dSoftirq, dSteal = cur.Iowait, cur.Irq, cur.Softirq, cur.Steal
			dGuest, dGuestNice = cur.Guest, cur.GuestNice
		}
		total := dUser + dSys + dIdle + dNice + dIowait + dIrq + dSoftirq + dSteal + dGuest + dGuestNice
		if total <= 0 {
			continue
		}
		scale := 100.0 / total
		idlePct := dIdle * scale
		out.add("cpu_usage_active", clampPct(100.0-idlePct), lbl)
		out.add("cpu_usage_user", dUser*scale, lbl)
		out.add("cpu_usage_system", dSys*scale, lbl)
		out.add("cpu_usage_idle", idlePct, lbl)
		out.add("cpu_usage_iowait", dIowait*scale, lbl)
		out.add("cpu_usage_nice", dNice*scale, lbl)
		out.add("cpu_usage_irq", dIrq*scale, lbl)
		out.add("cpu_usage_softirq", dSoftirq*scale, lbl)
		out.add("cpu_usage_steal", dSteal*scale, lbl)
		out.add("cpu_usage_guest", dGuest*scale, lbl)
		out.add("cpu_usage_guest_nice", dGuestNice*scale, lbl)
		if p.CollectCPUTime {
			out.add("cpu_time_user", cur.User, lbl)
			out.add("cpu_time_system", cur.System, lbl)
			out.add("cpu_time_idle", cur.Idle, lbl)
		}
	}
	return nil
}

func nonNeg(v float64) float64 {
	if v < 0 {
		return 0
	}
	return v
}

func clampPct(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}

// memPlugin collects host virtual and swap memory metrics.
type memPlugin struct {
	commonPluginConfig
	CollectPlatformFields bool `toml:"collect_platform_fields"`
}

func (p *memPlugin) common() *commonPluginConfig { return &p.commonPluginConfig }

func buildMemPlugin(fileName string, raw []byte) (nativePlugin, error) {
	p := &memPlugin{CollectPlatformFields: true}
	if err := decodeCategraf(configFile{name: fileName, data: raw}, p); err != nil {
		return nil, err
	}
	return p, nil
}

func (p *memPlugin) gather(out *sampleSink) error {
	vm, err := mem.VirtualMemory()
	if err != nil {
		return err
	}
	out.add("mem_total", float64(vm.Total), nil)
	out.add("mem_available", float64(vm.Available), nil)
	out.add("mem_used", float64(vm.Used), nil)
	out.add("mem_free", float64(vm.Free), nil)
	out.add("mem_used_percent", vm.UsedPercent, nil)
	if vm.Total > 0 {
		out.add("mem_available_percent", 100.0*float64(vm.Available)/float64(vm.Total), nil)
	}
	if p.CollectPlatformFields {
		out.add("mem_cached", float64(vm.Cached), nil)
		out.add("mem_buffered", float64(vm.Buffers), nil)
		out.add("mem_active", float64(vm.Active), nil)
		out.add("mem_inactive", float64(vm.Inactive), nil)
		out.add("mem_wired", float64(vm.Wired), nil)
	}
	if sm, err := mem.SwapMemory(); err == nil {
		out.add("mem_swap_total", float64(sm.Total), nil)
		out.add("mem_swap_used", float64(sm.Used), nil)
		out.add("mem_swap_free", float64(sm.Free), nil)
		out.add("mem_swap_used_percent", sm.UsedPercent, nil)
	}
	return nil
}

// diskPlugin collects filesystem capacity and inode metrics.
type diskPlugin struct {
	commonPluginConfig
	MountPoints          []string `toml:"mount_points"`
	IgnoreFS             []string `toml:"ignore_fs"`
	IgnoreMountPoints    []string `toml:"ignore_mount_points"`
	UseMountPointsForDev bool     `toml:"use_mount_points_for_device"`
	mountFilter          *globFilter
	ignoreMountFilter    *globFilter
	ignoreFSSet          map[string]bool
}

func (p *diskPlugin) common() *commonPluginConfig { return &p.commonPluginConfig }

func buildDiskPlugin(fileName string, raw []byte) (nativePlugin, error) {
	p := &diskPlugin{IgnoreFS: []string{"tmpfs", "devtmpfs", "devfs", "iso9660", "overlay", "aufs", "squashfs"}}
	if err := decodeCategraf(configFile{name: fileName, data: raw}, p); err != nil {
		return nil, err
	}
	var err error
	if p.mountFilter, err = compileGlobFilter(p.MountPoints); err != nil {
		return nil, fmt.Errorf("Categraf %s: %w", fileName, err)
	}
	if p.ignoreMountFilter, err = compileGlobFilter(p.IgnoreMountPoints); err != nil {
		return nil, fmt.Errorf("Categraf %s: %w", fileName, err)
	}
	p.ignoreFSSet = make(map[string]bool, len(p.IgnoreFS))
	for _, fs := range p.IgnoreFS {
		p.ignoreFSSet[strings.ToLower(fs)] = true
	}
	return p, nil
}

func (p *diskPlugin) gather(out *sampleSink) error {
	parts, err := disk.Partitions(false)
	if err != nil {
		return err
	}
	for _, part := range parts {
		if p.ignoreFSSet[strings.ToLower(part.Fstype)] {
			continue
		}
		if p.mountFilter != nil && !p.mountFilter.match(part.Mountpoint) {
			continue
		}
		if p.ignoreMountFilter != nil && p.ignoreMountFilter.match(part.Mountpoint) {
			continue
		}
		usage, err := disk.Usage(part.Mountpoint)
		if err != nil || usage.Total == 0 {
			continue
		}
		dev := strings.TrimPrefix(part.Device, "/dev/")
		if p.UseMountPointsForDev {
			dev = part.Mountpoint
		}
		lbl := map[string]string{
			"path":   part.Mountpoint,
			"device": dev,
			"fstype": part.Fstype,
		}
		out.add("disk_total", float64(usage.Total), lbl)
		out.add("disk_free", float64(usage.Free), lbl)
		out.add("disk_used", float64(usage.Used), lbl)
		out.add("disk_used_percent", usage.UsedPercent, lbl)
		out.add("disk_inodes_total", float64(usage.InodesTotal), lbl)
		out.add("disk_inodes_free", float64(usage.InodesFree), lbl)
		out.add("disk_inodes_used", float64(usage.InodesUsed), lbl)
		out.add("disk_inodes_used_percent", usage.InodesUsedPercent, lbl)
	}
	return nil
}

// diskIOPlugin collects block device I/O counters.
type diskIOPlugin struct {
	commonPluginConfig
	Devices          []string `toml:"devices"`
	SkipSerialNumber bool     `toml:"skip_serial_number"`
	deviceFilter     *globFilter
}

func (p *diskIOPlugin) common() *commonPluginConfig { return &p.commonPluginConfig }

func buildDiskIOPlugin(fileName string, raw []byte) (nativePlugin, error) {
	p := &diskIOPlugin{}
	if err := decodeCategraf(configFile{name: fileName, data: raw}, p); err != nil {
		return nil, err
	}
	var err error
	if p.deviceFilter, err = compileGlobFilter(p.Devices); err != nil {
		return nil, fmt.Errorf("Categraf %s: %w", fileName, err)
	}
	return p, nil
}

func (p *diskIOPlugin) gather(out *sampleSink) error {
	counters, err := disk.IOCounters()
	if err != nil {
		return err
	}
	for name, ioStat := range counters {
		if p.deviceFilter != nil && !p.deviceFilter.match(name) {
			continue
		}
		lbl := map[string]string{"name": name}
		out.add("diskio_reads", float64(ioStat.ReadCount), lbl)
		out.add("diskio_writes", float64(ioStat.WriteCount), lbl)
		out.add("diskio_read_bytes", float64(ioStat.ReadBytes), lbl)
		out.add("diskio_write_bytes", float64(ioStat.WriteBytes), lbl)
		out.add("diskio_read_time", float64(ioStat.ReadTime), lbl)
		out.add("diskio_write_time", float64(ioStat.WriteTime), lbl)
		out.add("diskio_io_time", float64(ioStat.IoTime), lbl)
		out.add("diskio_weighted_io_time", float64(ioStat.WeightedIO), lbl)
		out.add("diskio_iops_in_progress", float64(ioStat.IopsInProgress), lbl)
	}
	return nil
}
