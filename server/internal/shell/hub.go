package shell

import "sync"

// signalHub wakes callers waiting for queued sessions or frames.
// It is process-local on purpose: the database remains the source of truth, and the periodic
// fallback still works when a session's writer and reader hit different control-plane instances.
type signalHub struct {
	mu     sync.Mutex
	waiter map[string]map[chan struct{}]struct{}
}

func newSignalHub() *signalHub {
	return &signalHub{waiter: map[string]map[chan struct{}]struct{}{}}
}

// subscribe returns a reusable, coalescing signal channel and a cancel function.
func (h *signalHub) subscribe(key string) (<-chan struct{}, func()) {
	channel := make(chan struct{}, 1)
	h.mu.Lock()
	if h.waiter[key] == nil {
		h.waiter[key] = map[chan struct{}]struct{}{}
	}
	h.waiter[key][channel] = struct{}{}
	h.mu.Unlock()
	cancel := func() {
		h.mu.Lock()
		if group := h.waiter[key]; group != nil {
			delete(group, channel)
			if len(group) == 0 {
				delete(h.waiter, key)
			}
		}
		h.mu.Unlock()
	}
	return channel, cancel
}

// publish wakes every waiter for the key; it never blocks.
func (h *signalHub) publish(key string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for channel := range h.waiter[key] {
		select {
		case channel <- struct{}{}:
		default:
		}
	}
}
