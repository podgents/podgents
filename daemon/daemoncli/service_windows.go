//go:build windows

package daemoncli

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/podgents/podgents/daemon/internal/service"
	"golang.org/x/sys/windows/svc"
)

// windowsServiceShutdownTimeout bounds the graceful stop after an SCM stop request. It matches
// the SCM's default WaitToKillServiceTimeout: once that period expires the SCM terminates the
// process itself, so a longer local wait would never be observed.
const windowsServiceShutdownTimeout = 10 * time.Second

// runAsWindowsService takes over when the SCM started this process. The SCM requires the binary
// to register a control dispatcher before it is considered started, so the daemon loop runs
// inside a handler that reports state and turns stop/shutdown requests into context cancellation.
// handled is false for a normal foreground start, and the caller runs the loop itself.
func runAsWindowsService(cancel context.CancelFunc, run func() error) (bool, error) {
	isService, err := svc.IsWindowsService()
	if err != nil {
		return false, fmt.Errorf("detect Windows service context: %w", err)
	}
	if !isService {
		return false, nil
	}
	handler := &windowsServiceHandler{cancel: cancel, run: run, done: make(chan struct{})}
	if err := svc.Run(service.WindowsServiceName, handler); err != nil {
		return true, fmt.Errorf("run as Windows service: %w", err)
	}
	return true, handler.result()
}

// windowsServiceHandler owns the SCM control loop for one daemon run.
type windowsServiceHandler struct {
	cancel context.CancelFunc
	run    func() error
	done   chan struct{}

	mu     sync.Mutex
	runErr error
}

// result reports the daemon outcome; it is only meaningful after done is closed.
func (h *windowsServiceHandler) result() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.runErr
}

func (h *windowsServiceHandler) Execute(_ []string, requests <-chan svc.ChangeRequest, status chan<- svc.Status) (bool, uint32) {
	status <- svc.Status{State: svc.StartPending}
	go func() {
		err := h.run()
		h.mu.Lock()
		h.runErr = err
		h.mu.Unlock()
		close(h.done)
	}()
	status <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	for {
		select {
		case <-h.done:
			// The loop ended on its own (configuration or control-plane failure): the dispatcher
			// reports Stopped with this exit code, so the SCM's recovery actions can restart a
			// crashed daemon instead of leaving the service "running" with nothing serving.
			return false, exitCode(h.result())
		case request, ok := <-requests:
			if !ok {
				h.cancel()
				<-h.done
				return false, 0
			}
			switch request.Cmd {
			case svc.Interrogate:
				status <- request.CurrentStatus
			case svc.Stop, svc.Shutdown:
				status <- svc.Status{State: svc.StopPending}
				h.cancel()
				select {
				case <-h.done:
				case <-time.After(windowsServiceShutdownTimeout):
				}
				status <- svc.Status{State: svc.Stopped}
				return false, 0
			}
		}
	}
}

// exitCode maps the daemon result to an SCM exit code so recovery actions can distinguish a crash.
func exitCode(err error) uint32 {
	if err != nil {
		return 1
	}
	return 0
}
