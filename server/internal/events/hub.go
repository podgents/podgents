// Package events provides the skeleton for event publishing and live subscriptions.
//
// Write order: persist to event_journal to get a sequence, then broadcast to subscribers.
// Clients can always resume from a sequence, so a lost broadcast leaves no state gap.
// A full subscription buffer is not dropped silently: it is marked as overflowed and
// the handler sends stream.reset, so clients rebuild the whole page rather than
// treating a discontinuous event sequence as complete state.
package events

import (
	"context"
	"sync"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// Journal is the minimal read/write interface for the event log. Production uses store.Store; tests can use an in-memory implementation.
type Journal interface {
	AppendEvent(ctx context.Context, envelope v1.EventEnvelope) (v1.EventEnvelope, error)
	EventsAfter(ctx context.Context, workspaceID string, after int64, limit int) ([]v1.EventEnvelope, error)
	LatestSequence(ctx context.Context, workspaceID string) (int64, error)
}

// Subscription is an event subscription within a workspace.
type Subscription struct {
	WorkspaceID string
	Events      chan v1.EventEnvelope
	// Overflow is true when the subscription buffer has filled; the sequence is incomplete and clients must resync.
	Overflow bool

	mu     sync.Mutex
	closed bool
}

func (s *Subscription) markOverflow() {
	s.mu.Lock()
	s.Overflow = true
	s.mu.Unlock()
}

// Overflowed reports whether an overflow occurred.
func (s *Subscription) Overflowed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.Overflow
}

func (s *Subscription) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.closed {
		s.closed = true
		close(s.Events)
	}
}

// Hub is an in-process live broadcaster. In multi-replica deployments each replica broadcasts independently and clients catch up by sequence.
type Hub struct {
	mu   sync.RWMutex
	subs map[string]map[*Subscription]struct{}
}

// NewHub creates a broadcaster.
func NewHub() *Hub {
	return &Hub{subs: map[string]map[*Subscription]struct{}{}}
}

// Subscribe subscribes to a workspace's event stream.
func (h *Hub) Subscribe(workspaceID string) *Subscription {
	sub := &Subscription{WorkspaceID: workspaceID, Events: make(chan v1.EventEnvelope, 256)}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.subs[workspaceID] == nil {
		h.subs[workspaceID] = map[*Subscription]struct{}{}
	}
	h.subs[workspaceID][sub] = struct{}{}
	return sub
}

// Unsubscribe removes the subscription and closes its channel.
func (h *Hub) Unsubscribe(sub *Subscription) {
	if sub == nil {
		return
	}
	h.mu.Lock()
	if subs, ok := h.subs[sub.WorkspaceID]; ok {
		delete(subs, sub)
		if len(subs) == 0 {
			delete(h.subs, sub.WorkspaceID)
		}
	}
	h.mu.Unlock()
	sub.close()
}

// Publish broadcasts an already-persisted event.
func (h *Hub) Publish(envelope v1.EventEnvelope) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	for sub := range h.subs[envelope.WorkspaceID] {
		select {
		case sub.Events <- envelope:
		default:
			sub.markOverflow()
		}
	}
}

// Observer receives an event after it is committed to the journal. It is optional and must not
// change the business result: a notification or other derived write may fail without failing the event.
type Observer interface {
	HandleEvent(ctx context.Context, envelope v1.EventEnvelope)
}

// Publisher combines the journal and the hub: append-then-broadcast.
type Publisher struct {
	Journal   Journal
	Hub       *Hub
	Observers []Observer
}

// Append writes to the event log and broadcasts. Returns the event with its sequence.
func (p *Publisher) Append(ctx context.Context, envelope v1.EventEnvelope) (v1.EventEnvelope, error) {
	stored, err := p.Journal.AppendEvent(ctx, envelope)
	if err != nil {
		return v1.EventEnvelope{}, err
	}
	if p.Hub != nil {
		p.Hub.Publish(stored)
	}
	for _, observer := range p.Observers {
		if observer != nil {
			observer.HandleEvent(ctx, stored)
		}
	}
	return stored, nil
}
