//go:build linux

package executor

import (
	"os"
	"strconv"
	"strings"
)

// platformStartToken reads starttime (field 22, clock ticks since boot) from /proc/<pid>/stat.
//
// This field always changes when the process is recreated, making it kernel-provided
// process identity evidence that requires no extra privileges.
func platformStartToken(pid int) (string, bool) {
	if pid <= 0 {
		return "", false
	}
	info, ok := readLinuxProcStat(pid)
	if !ok || info.token == "" {
		return "", false
	}
	return info.token, true
}

// platformProcessSnapshot enumerates /proc/<pid>/stat so process tree cleanup can see
// children across process groups before they reparent to PID 1.
func platformProcessSnapshot() ([]processInfo, bool) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, false
	}
	out := make([]processInfo, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(entry.Name())
		if err != nil || pid <= 0 {
			continue
		}
		if info, ok := readLinuxProcStat(pid); ok {
			out = append(out, info)
		}
	}
	return out, true
}

func readLinuxProcStat(pid int) (processInfo, bool) {
	payload, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return processInfo{}, false
	}
	// The comm field may contain spaces and parentheses, so split after the last ')'.
	text := string(payload)
	index := strings.LastIndex(text, ")")
	if index < 0 || index+2 >= len(text) {
		return processInfo{}, false
	}
	fields := strings.Fields(text[index+2:])
	// After splitting, index 0 is state (col 3), 1 is ppid (col 4), 2 is pgrp (col 5), 19 is starttime (col 22).
	if len(fields) < 20 {
		return processInfo{}, false
	}
	ppid, err := strconv.Atoi(fields[1])
	if err != nil {
		return processInfo{}, false
	}
	pgid, err := strconv.Atoi(fields[2])
	if err != nil {
		return processInfo{}, false
	}
	start, err := strconv.ParseUint(fields[19], 10, 64)
	if err != nil {
		return processInfo{}, false
	}
	return processInfo{
		pid:   pid,
		ppid:  ppid,
		pgid:  pgid,
		token: formatStartToken(pid, start, 0),
	}, true
}

// platformProcessCmdline reads /proc/<pid>/cmdline to verify process ownership before cleanup.
func platformProcessCmdline(pid int) (string, bool) {
	if pid <= 0 {
		return "", false
	}
	payload, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/cmdline")
	if err != nil || len(payload) == 0 {
		return "", false
	}
	cmd := strings.TrimSpace(strings.ReplaceAll(string(payload), "\x00", " "))
	if cmd == "" {
		return "", false
	}
	return cmd, true
}
