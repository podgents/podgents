//go:build linux || darwin

package service

import (
	"os"
	"syscall"
)

// ownerUID returns the file owner's uid; used to check data directory ownership before migration.
func ownerUID(info os.FileInfo) int {
	if stat, ok := info.Sys().(*syscall.Stat_t); ok {
		return int(stat.Uid)
	}
	return -1
}
