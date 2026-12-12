//go:build windows

package tools

import (
	"os/exec"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

// TrackProcessTree assigns a started tool to a job that ends its descendants on close.
// The caller may release it on both cancellation and normal completion.
func TrackProcessTree(command *exec.Cmd) (func(), error) {
	if command == nil || command.Process == nil {
		return nil, nil
	}
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, err
	}
	limits := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); err != nil {
		windows.CloseHandle(job)
		return nil, err
	}
	var assignErr error
	if err := command.Process.WithHandle(func(handle uintptr) {
		assignErr = windows.AssignProcessToJobObject(job, windows.Handle(handle))
	}); err != nil {
		windows.CloseHandle(job)
		return nil, err
	}
	if assignErr != nil {
		windows.CloseHandle(job)
		return nil, assignErr
	}
	return sync.OnceFunc(func() { _ = windows.CloseHandle(job) }), nil
}
