package events_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/events"
)

type memJournal struct {
	mu  sync.Mutex
	seq int64
}

func (m *memJournal) AppendEvent(_ context.Context, env v1.EventEnvelope) (v1.EventEnvelope, error) {
	m.mu.Lock()
	m.seq++
	env.Sequence = m.seq
	m.mu.Unlock()
	return env, nil
}

func (m *memJournal) EventsAfter(_ context.Context, _ string, _ int64, _ int) ([]v1.EventEnvelope, error) {
	return nil, nil
}

func (m *memJournal) LatestSequence(_ context.Context, _ string) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.seq, nil
}

type slowObserver struct {
	delay time.Duration
	count atomic.Int64
	gate  chan struct{}
}

func (o *slowObserver) HandleEvent(_ context.Context, _ v1.EventEnvelope) {
	if o.gate != nil {
		<-o.gate
	}
	if o.delay > 0 {
		time.Sleep(o.delay)
	}
	o.count.Add(1)
}

func testEnvelope(ws string, seq int64) v1.EventEnvelope {
	return v1.EventEnvelope{
		EventID:       "evt-1",
		Sequence:      seq,
		Type:          v1.EventMessageCreated,
		SchemaVersion: v1.SchemaVersion,
		WorkspaceID:   ws,
		OccurredAt:    time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC),
		Source:        v1.EventSource{Kind: v1.SourceKindUser, ID: "user-1"},
		Subject:       v1.Subject{TopicID: "topic-1", RoundID: "round-1"},
		Causality:     v1.Causality{TraceID: "trace-1", CorrelationID: "corr-1"},
		Payload:       json.RawMessage(`{"message_id":"msg-1","body":"hello podgents"}`),
	}
}

func TestHubPreEncodedSSEFrameSharedAcrossSubscribers(t *testing.T) {
	hub := events.NewHub()
	subA := hub.SubscribeFrames("ws-1")
	subB := hub.SubscribeFrames("ws-1")
	defer hub.UnsubscribeFrames(subA)
	defer hub.UnsubscribeFrames(subB)

	env := testEnvelope("ws-1", 7)
	hub.Publish(env)

	fA := <-subA.Frames
	fB := <-subB.Frames
	if !bytes.Equal(fA.SSE, fB.SSE) {
		t.Fatalf("frames differ: %q vs %q", fA.SSE, fB.SSE)
	}
	if !bytes.HasPrefix(fA.SSE, []byte("event: event\nid: 7\ndata: {")) || !bytes.HasSuffix(fA.SSE, []byte("}\n\n")) {
		t.Fatalf("unexpected SSE wire format: %q", fA.SSE)
	}
	// Shared backing array confirms single encode for both subscribers.
	if &fA.SSE[0] != &fB.SSE[0] {
		t.Fatal("expected pre-encoded SSE byte slice to be shared across subscribers")
	}
}

func TestPublisherAsyncObserversNonBlockingAndDrainable(t *testing.T) {
	gate := make(chan struct{})
	obs := &slowObserver{gate: gate}
	pub := &events.Publisher{
		Journal:           &memJournal{},
		Hub:               events.NewHub(),
		Observers:         []events.Observer{obs},
		ObserverQueueSize: 4,
	}

	reqCtx, cancel := context.WithCancel(context.Background())
	start := time.Now()
	if _, err := pub.Append(reqCtx, testEnvelope("ws-1", 0)); err != nil {
		t.Fatalf("append: %v", err)
	}
	// Caller cancels request context right after Append; async observer must still run cleanly.
	cancel()
	if elapsed := time.Since(start); elapsed > 50*time.Millisecond {
		t.Fatalf("Append blocked on slow observer (%v)", elapsed)
	}

	close(gate)
	drainCtx, drainCancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer drainCancel()
	if err := pub.Drain(drainCtx); err != nil {
		t.Fatalf("drain: %v", err)
	}
	if got := obs.count.Load(); got != 1 {
		t.Fatalf("observer count = %d, want 1", got)
	}
	if err := pub.Close(drainCtx); err != nil {
		t.Fatalf("close: %v", err)
	}
}

func TestPublisherCloseBeforeAppendAndConcurrentLifecycle(t *testing.T) {
	ctx := context.Background()

	// Closing before first Append must not start or leak a worker on subsequent Appends.
	obs := &slowObserver{}
	pub := &events.Publisher{
		Journal:   &memJournal{},
		Hub:       events.NewHub(),
		Observers: []events.Observer{obs},
	}
	if err := pub.Close(ctx); err != nil {
		t.Fatalf("close before append: %v", err)
	}
	if _, err := pub.Append(ctx, testEnvelope("ws-1", 0)); err != nil {
		t.Fatalf("append after close: %v", err)
	}
	if pub.DroppedObserverEvents() != 1 || obs.count.Load() != 0 {
		t.Fatalf("after-close state: dropped=%d count=%d, want (1, 0)", pub.DroppedObserverEvents(), obs.count.Load())
	}

	// Concurrent first Append + Drain + Close must be race-free.
	pub2 := &events.Publisher{
		Journal:           &memJournal{},
		Hub:               events.NewHub(),
		Observers:         []events.Observer{&slowObserver{}},
		ObserverQueueSize: 16,
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 10 {
				_, _ = pub2.Append(ctx, testEnvelope("ws-1", 0))
			}
		}()
	}
	wg.Add(2)
	go func() {
		defer wg.Done()
		_ = pub2.Drain(ctx)
	}()
	go func() {
		defer wg.Done()
		_ = pub2.Close(ctx)
	}()
	wg.Wait()
}

func BenchmarkEventFanout(b *testing.B) {
	const subscribers = 100
	hub := events.NewHub()
	subs := make([]*events.FrameSubscription, subscribers)
	for i := range subs {
		subs[i] = hub.SubscribeFrames("ws-1")
	}
	defer func() {
		for _, sub := range subs {
			hub.UnsubscribeFrames(sub)
		}
	}()
	env := testEnvelope("ws-1", 42)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		hub.Publish(env)
		for _, sub := range subs {
			frame := <-sub.Frames
			_, _ = io.Discard.Write(frame.SSE)
		}
	}
}
