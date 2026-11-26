//go:build !linux

package main

// restrictProcessDump is a no-op outside Linux: reading another process's environment through
// /proc is a Linux feature.
func restrictProcessDump() error { return nil }
