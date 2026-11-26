//go:build !linux && !darwin

package service

import "os"

// ownerUID does not participate in ownership checks on non-unix platforms; migration is Linux-only.
func ownerUID(os.FileInfo) int { return -1 }
