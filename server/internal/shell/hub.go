package shell

import "sync"

// signalHub wakes sessions waiting for frames without polling the database in the common case.
// It is process-local on purpose: the database remains the source of truth, and the periodic
// fallback still works when a session's writer and reader hit different control-plane instances.
type signalHub struct {
	mu     sync.Mutex
	waiter map[string]map[chan struct{}]struct{}
}

func newSignalHub() *signalHub {
	return &signalHub{waiter: map[string]map[chan struct{}]struct{}{}}
}

// subscribe returns a channel closed on the next publish for the session and a cancel function.
func (h *signalHub) subscribe(sessionID string) (<-chan struct{}, func()) {
	channel := make(chan struct{}, 1)
	h.mu.Lock()
	if h.waiter[sessionID] == nil {
		h.waiter[sessionID] = map[chan struct{}]struct{}{}
	}
	h.waiter[sessionID][channel] = struct{}{}
	h.mu.Unlock()
	cancel := func() {
		h.mu.Lock()
		if group := h.waiter[sessionID]; group != nil {
			delete(group, channel)
			if len(group) == 0 {
				delete(h.waiter, sessionID)
			}
		}
		h.mu.Unlock()
	}
	return channel, cancel
}

// publish wakes every waiter of the session; it never blocks.
func (h *signalHub) publish(sessionID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for channel := range h.waiter[sessionID] {
		select {
		case channel <- struct{}{}:
		default:
		}
	}
}
