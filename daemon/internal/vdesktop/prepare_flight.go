package vdesktop

import (
	"context"
	"sync"
)

// prepareFlight deduplicates concurrent Prepare calls so later requests share progress instead of canceling the first.
type prepareFlight struct {
	forcePull bool
	done      chan struct{}
	cancel    context.CancelFunc

	mu        sync.Mutex
	waiters   int
	listeners []func(Progress)
	state     State
	err       error
}

func (f *prepareFlight) addWaiter(onProgress func(Progress)) {
	f.mu.Lock()
	f.waiters++
	if onProgress != nil {
		f.listeners = append(f.listeners, onProgress)
	}
	f.mu.Unlock()
}

func (f *prepareFlight) leaveWaiter() {
	f.mu.Lock()
	f.waiters--
	shouldCancel := f.waiters == 0
	cancel := f.cancel
	f.mu.Unlock()
	if shouldCancel && cancel != nil {
		cancel()
	}
}

func (f *prepareFlight) broadcast(p Progress) {
	f.mu.Lock()
	listeners := append(([]func(Progress))(nil), f.listeners...)
	f.mu.Unlock()
	for _, fn := range listeners {
		fn(p)
	}
}

func (m *Manager) acquireOp(ctx context.Context) error {
	select {
	case m.opCh <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (m *Manager) releaseOp() {
	<-m.opCh
}

func (m *Manager) tryJoinPrepare(forcePull bool, onProgress func(Progress)) *prepareFlight {
	m.mu.Lock()
	defer m.mu.Unlock()
	flight := m.activePrepare
	if flight == nil || (forcePull && !flight.forcePull) {
		return nil
	}
	flight.addWaiter(onProgress)
	return flight
}

func (m *Manager) waitPrepareFlight(ctx context.Context, flight *prepareFlight) (State, error) {
	select {
	case <-flight.done:
		return flight.state, flight.err
	case <-ctx.Done():
		flight.leaveWaiter()
		return m.Status(context.Background()), ctx.Err()
	}
}
