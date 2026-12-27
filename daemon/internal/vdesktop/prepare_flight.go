package vdesktop

import (
	"context"
	"sync"
)

type progressWaiter struct {
	mu     sync.Mutex
	active bool
	fn     func(Progress)
}

func (w *progressWaiter) notify(p Progress) {
	w.mu.Lock()
	if w.active && w.fn != nil {
		w.fn(p)
	}
	w.mu.Unlock()
}

func (w *progressWaiter) unregister() {
	w.mu.Lock()
	w.active = false
	w.fn = nil
	w.mu.Unlock()
}

// prepareFlight deduplicates concurrent Prepare calls so later requests share progress instead of canceling the first.
type prepareFlight struct {
	forcePull bool
	done      chan struct{}
	cancel    context.CancelFunc

	mu        sync.Mutex
	closed    bool
	waiters   int
	nextID    uint64
	listeners map[uint64]*progressWaiter
	state     State
	err       error
}

func newPrepareFlight(forcePull bool, cancel context.CancelFunc) *prepareFlight {
	return &prepareFlight{
		forcePull: forcePull,
		done:      make(chan struct{}),
		cancel:    cancel,
		listeners: make(map[uint64]*progressWaiter),
	}
}

func (f *prepareFlight) addWaiterLocked(onProgress func(Progress)) (uint64, *progressWaiter) {
	f.waiters++
	f.nextID++
	id := f.nextID
	var w *progressWaiter
	if onProgress != nil {
		w = &progressWaiter{active: true, fn: onProgress}
		f.listeners[id] = w
	}
	return id, w
}

func (f *prepareFlight) broadcast(p Progress) {
	f.mu.Lock()
	snapshot := make([]*progressWaiter, 0, len(f.listeners))
	for _, w := range f.listeners {
		snapshot = append(snapshot, w)
	}
	f.mu.Unlock()
	for _, w := range snapshot {
		w.notify(p)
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

func (m *Manager) tryJoinPrepare(forcePull bool, onProgress func(Progress)) (*prepareFlight, uint64, *progressWaiter) {
	m.mu.Lock()
	defer m.mu.Unlock()
	flight := m.activePrepare
	if flight == nil || (forcePull && !flight.forcePull) {
		return nil, 0, nil
	}
	flight.mu.Lock()
	defer flight.mu.Unlock()
	if flight.closed {
		return nil, 0, nil
	}
	id, waiter := flight.addWaiterLocked(onProgress)
	return flight, id, waiter
}

// leavePrepareFlight unregisters the departing waiter's callback and, when the last waiter leaves,
// atomically stops accepting new joiners before canceling the underlying prepare context.
func (m *Manager) leavePrepareFlight(flight *prepareFlight, waiterID uint64, waiter *progressWaiter) {
	if waiter != nil {
		waiter.unregister()
	}
	var cancel context.CancelFunc
	m.mu.Lock()
	flight.mu.Lock()
	delete(flight.listeners, waiterID)
	flight.waiters--
	if flight.waiters <= 0 && !flight.closed {
		flight.closed = true
		if m.activePrepare == flight {
			m.activePrepare = nil
		}
		cancel = flight.cancel
	}
	flight.mu.Unlock()
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (m *Manager) waitPrepareFlight(ctx context.Context, flight *prepareFlight, waiterID uint64, waiter *progressWaiter) (State, error) {
	select {
	case <-flight.done:
		if waiter != nil {
			waiter.unregister()
		}
		return flight.state, flight.err
	case <-ctx.Done():
		m.leavePrepareFlight(flight, waiterID, waiter)
		return m.Status(context.Background()), ctx.Err()
	}
}
