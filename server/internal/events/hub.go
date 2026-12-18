// Package events provides event publishing, O(1) pre-encoded SSE fanout, and bounded async observer dispatch.
//
// Write order: persist to event_journal to get a sequence, then broadcast to subscribers.
// Clients can always resume from a sequence, so a lost broadcast leaves no state gap.
// A full subscription buffer is not dropped silently: it is marked as overflowed and
// the handler sends stream.reset, so clients rebuild the whole page rather than
// treating a discontinuous event sequence as complete state.
package events

import (
	"context"
	"encoding/json"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

const (
	// DefaultObserverQueueSize bounds the async observer queue so slow observers never stall write requests.
	DefaultObserverQueueSize = 1024
	// DefaultObserverTimeout bounds each background observer callback invocation.
	DefaultObserverTimeout = 10 * time.Second
)

// Journal is the minimal read/write interface for the event log. Production uses store.Store; tests can use an in-memory implementation.
type Journal interface {
	AppendEvent(ctx context.Context, envelope v1.EventEnvelope) (v1.EventEnvelope, error)
	EventsAfter(ctx context.Context, workspaceID string, after int64, limit int) ([]v1.EventEnvelope, error)
	LatestSequence(ctx context.Context, workspaceID string) (int64, error)
}

// BroadcastFrame pairs an event envelope with its pre-encoded SSE wire frame shared across all subscribers.
type BroadcastFrame struct {
	Envelope v1.EventEnvelope
	SSE      []byte
}

// EncodeSSEFrame serializes an event envelope once into the SSE frame wire format.
func EncodeSSEFrame(envelope v1.EventEnvelope) ([]byte, error) {
	data, err := json.Marshal(envelope)
	if err != nil {
		return nil, err
	}
	var seqBuf [24]byte
	seq := strconv.AppendInt(seqBuf[:0], envelope.Sequence, 10)
	frame := make([]byte, 0, len("event: event\nid: \ndata: \n\n")+len(seq)+len(data))
	frame = append(frame, "event: event\nid: "...)
	frame = append(frame, seq...)
	frame = append(frame, "\ndata: "...)
	frame = append(frame, data...)
	frame = append(frame, '\n', '\n')
	return frame, nil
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

// FrameSubscription receives pre-encoded SSE frames for O(1) fanout across N concurrent clients.
type FrameSubscription struct {
	WorkspaceID string
	Frames      chan BroadcastFrame
	Overflow    bool

	mu     sync.Mutex
	closed bool
}

func (s *FrameSubscription) markOverflow() {
	s.mu.Lock()
	s.Overflow = true
	s.mu.Unlock()
}

// Overflowed reports whether an overflow occurred.
func (s *FrameSubscription) Overflowed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.Overflow
}

func (s *FrameSubscription) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.closed {
		s.closed = true
		close(s.Frames)
	}
}

// Hub is an in-process live broadcaster. In multi-replica deployments each replica broadcasts independently and clients catch up by sequence.
type Hub struct {
	mu        sync.RWMutex
	subs      map[string]map[*Subscription]struct{}
	frameSubs map[string]map[*FrameSubscription]struct{}
}

// NewHub creates a broadcaster.
func NewHub() *Hub {
	return &Hub{
		subs:      map[string]map[*Subscription]struct{}{},
		frameSubs: map[string]map[*FrameSubscription]struct{}{},
	}
}

// Subscribe subscribes to a workspace's raw event envelope stream.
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

// Unsubscribe removes a raw subscription and closes its channel.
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

// SubscribeFrames subscribes to a workspace's pre-encoded SSE frame stream.
func (h *Hub) SubscribeFrames(workspaceID string) *FrameSubscription {
	sub := &FrameSubscription{WorkspaceID: workspaceID, Frames: make(chan BroadcastFrame, 256)}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.frameSubs == nil {
		h.frameSubs = map[string]map[*FrameSubscription]struct{}{}
	}
	if h.frameSubs[workspaceID] == nil {
		h.frameSubs[workspaceID] = map[*FrameSubscription]struct{}{}
	}
	h.frameSubs[workspaceID][sub] = struct{}{}
	return sub
}

// UnsubscribeFrames removes a frame subscription and closes its channel.
func (h *Hub) UnsubscribeFrames(sub *FrameSubscription) {
	if sub == nil {
		return
	}
	h.mu.Lock()
	if subs, ok := h.frameSubs[sub.WorkspaceID]; ok {
		delete(subs, sub)
		if len(subs) == 0 {
			delete(h.frameSubs, sub.WorkspaceID)
		}
	}
	h.mu.Unlock()
	sub.close()
}

// Publish broadcasts an already-persisted event, pre-encoding the SSE frame at most once for all frame subscribers.
func (h *Hub) Publish(envelope v1.EventEnvelope) {
	h.mu.RLock()
	hasLegacy := len(h.subs[envelope.WorkspaceID]) > 0
	hasFrames := len(h.frameSubs[envelope.WorkspaceID]) > 0
	if !hasLegacy && !hasFrames {
		h.mu.RUnlock()
		return
	}
	if !hasFrames {
		for sub := range h.subs[envelope.WorkspaceID] {
			select {
			case sub.Events <- envelope:
			default:
				sub.markOverflow()
			}
		}
		h.mu.RUnlock()
		return
	}
	h.mu.RUnlock()

	sse, _ := EncodeSSEFrame(envelope)
	frame := BroadcastFrame{Envelope: envelope, SSE: sse}

	h.mu.RLock()
	defer h.mu.RUnlock()
	for sub := range h.frameSubs[envelope.WorkspaceID] {
		select {
		case sub.Frames <- frame:
		default:
			sub.markOverflow()
		}
	}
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

type observerTask struct {
	ctx       context.Context
	envelope  v1.EventEnvelope
	observers []Observer
	done      chan struct{}
}

// Publisher combines the journal, the hub, and optional observers (dispatched asynchronously by default).
type Publisher struct {
	Journal   Journal
	Hub       *Hub
	Observers []Observer

	// SyncObservers forces synchronous observer execution inside Append (useful for deterministic tests).
	SyncObservers bool
	// ObserverQueueSize overrides DefaultObserverQueueSize for the bounded async dispatch queue.
	ObserverQueueSize int
	// ObserverTimeout overrides DefaultObserverTimeout for each background observer call.
	ObserverTimeout time.Duration

	mu      sync.RWMutex
	closed  bool
	queue   chan observerTask
	wg      sync.WaitGroup
	dropped atomic.Int64
}

// Append writes to the event log, broadcasts to live subscribers, and dispatches observers.
func (p *Publisher) Append(ctx context.Context, envelope v1.EventEnvelope) (v1.EventEnvelope, error) {
	stored, err := p.Journal.AppendEvent(ctx, envelope)
	if err != nil {
		return v1.EventEnvelope{}, err
	}
	if p.Hub != nil {
		p.Hub.Publish(stored)
	}
	if len(p.Observers) == 0 {
		return stored, nil
	}
	if p.SyncObservers {
		for _, observer := range p.Observers {
			if observer != nil {
				observer.HandleEvent(ctx, stored)
			}
		}
		return stored, nil
	}
	p.enqueueObservers(ctx, stored)
	return stored, nil
}

func (p *Publisher) enqueueObservers(ctx context.Context, envelope v1.EventEnvelope) {
	task := observerTask{
		ctx:       context.WithoutCancel(ctx),
		envelope:  envelope,
		observers: p.Observers,
	}
	p.mu.RLock()
	if p.closed {
		p.mu.RUnlock()
		p.dropped.Add(1)
		return
	}
	if p.queue != nil {
		select {
		case p.queue <- task:
		default:
			p.dropped.Add(1)
		}
		p.mu.RUnlock()
		return
	}
	p.mu.RUnlock()

	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		p.dropped.Add(1)
		return
	}
	if p.queue == nil {
		size := p.ObserverQueueSize
		if size <= 0 {
			size = DefaultObserverQueueSize
		}
		q := make(chan observerTask, size)
		p.queue = q
		p.wg.Add(1)
		go p.runObserverWorker(q)
	}
	select {
	case p.queue <- task:
	default:
		p.dropped.Add(1)
	}
	p.mu.Unlock()
}

func (p *Publisher) runObserverWorker(queue <-chan observerTask) {
	defer p.wg.Done()
	timeout := p.ObserverTimeout
	if timeout <= 0 {
		timeout = DefaultObserverTimeout
	}
	for task := range queue {
		if task.done != nil {
			close(task.done)
			continue
		}
		runCtx, cancel := context.WithTimeout(task.ctx, timeout)
		for _, observer := range task.observers {
			if observer == nil {
				continue
			}
			func() {
				defer func() { _ = recover() }()
				observer.HandleEvent(runCtx, task.envelope)
			}()
		}
		cancel()
	}
}

// DroppedObserverEvents returns the count of observer notifications dropped because the queue was full or closed.
func (p *Publisher) DroppedObserverEvents() int64 {
	return p.dropped.Load()
}

// Drain waits until all currently queued async observer tasks have completed.
func (p *Publisher) Drain(ctx context.Context) error {
	p.mu.RLock()
	q := p.queue
	closed := p.closed
	if q == nil || closed {
		p.mu.RUnlock()
		return nil
	}
	done := make(chan struct{})
	select {
	case q <- observerTask{done: done}:
		p.mu.RUnlock()
	case <-ctx.Done():
		p.mu.RUnlock()
		return ctx.Err()
	}
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Close stops accepting new async observer tasks and waits for queued tasks to finish.
func (p *Publisher) Close(ctx context.Context) error {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil
	}
	p.closed = true
	q := p.queue
	if q != nil {
		close(q)
	}
	p.mu.Unlock()
	if q == nil {
		return nil
	}
	finished := make(chan struct{})
	go func() {
		p.wg.Wait()
		close(finished)
	}()
	select {
	case <-finished:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
