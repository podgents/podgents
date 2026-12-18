package shell

import "sync"

// signalHub wakes callers waiting for queued sessions or frames.
// It is process-local: PostgreSQL remains the source of truth and periodic fallbacks cover cross-replica writes.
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

func (s *Service) resubscribe(key string, stop func()) (<-chan struct{}, func()) {
	stop()
	return s.hub.subscribe(key)
}

func claimSignalKey(workspaceID, machineID string) string {
	return "claim:" + workspaceID + ":" + machineID
}

func inputSignalKey(sessionID string) string  { return "in:" + sessionID }
func outputSignalKey(sessionID string) string { return "out:" + sessionID }

func (s *Service) publishBoth(sessionID string) {
	s.hub.publish(inputSignalKey(sessionID))
	s.hub.publish(outputSignalKey(sessionID))
}
