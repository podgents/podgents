package notification

import "sync"

// Event kinds sent over a user's notification stream.
const (
	EventNotification = "notification"
	EventRead         = "read"
)

// Event is one frame for a user's notification subscription.
type Event struct {
	Kind         string
	Notification *Item
	Read         *ReadEvent
}

// Subscription is a live notification stream for one user in one workspace.
type Subscription struct {
	WorkspaceID string
	UserID      string
	Events      chan Event
	Overflow    bool

	mu     sync.Mutex
	closed bool
}

func (s *Subscription) markOverflow() {
	s.mu.Lock()
	s.Overflow = true
	s.mu.Unlock()
}

// Overflowed reports whether the subscriber missed frames and must resynchronize.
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

// Hub broadcasts notifications to the open tabs of a single user.
type Hub struct {
	mu   sync.RWMutex
	subs map[string]map[*Subscription]struct{}
}

// NewHub creates an empty notification hub.
func NewHub() *Hub {
	return &Hub{subs: map[string]map[*Subscription]struct{}{}}
}

func hubKey(workspaceID, userID string) string {
	return workspaceID + "\x00" + userID
}

// Subscribe registers a stream before replay starts, so no frame falls between replay and live.
func (h *Hub) Subscribe(workspaceID, userID string) *Subscription {
	sub := &Subscription{WorkspaceID: workspaceID, UserID: userID, Events: make(chan Event, 64)}
	key := hubKey(workspaceID, userID)
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.subs[key] == nil {
		h.subs[key] = map[*Subscription]struct{}{}
	}
	h.subs[key][sub] = struct{}{}
	return sub
}

// Unsubscribe removes and closes a subscription.
func (h *Hub) Unsubscribe(sub *Subscription) {
	if sub == nil {
		return
	}
	key := hubKey(sub.WorkspaceID, sub.UserID)
	h.mu.Lock()
	if subs, ok := h.subs[key]; ok {
		delete(subs, sub)
		if len(subs) == 0 {
			delete(h.subs, key)
		}
	}
	h.mu.Unlock()
	sub.close()
}

// Publish sends a frame to every open tab of the recipient. A full buffer marks overflow and the
// stream handler asks the client to resynchronize instead of silently dropping a gap.
func (h *Hub) Publish(workspaceID, userID string, event Event) {
	key := hubKey(workspaceID, userID)
	h.mu.RLock()
	defer h.mu.RUnlock()
	for sub := range h.subs[key] {
		select {
		case sub.Events <- event:
		default:
			sub.markOverflow()
		}
	}
}
