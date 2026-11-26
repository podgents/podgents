package run

import (
	"sync"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// Live streaming of run logs.
//
// Ordering is fixed: persist to run_log_chunks first (obtaining the auto-increment id), then
// broadcast. Broadcasting only lets the UI see logs sooner; it is not the source of truth.
// Subscribers re-read from an id cursor after disconnecting, so a lost broadcast leaves no
// permanent gap. When a subscription buffer is full, chunks are not silently dropped: overflow
// is flagged and the handler emits stream.reset so the client re-reads the whole segment.
const logStreamBuffer = 256

// LogSubscription is a live subscription to one run's logs.
type LogSubscription struct {
	RunID  string
	Chunks chan v1.RunLogChunk

	mu       sync.Mutex
	overflow bool
	closed   bool
}

// Overflowed reports whether chunks were dropped since the subscription was created.
func (s *LogSubscription) Overflowed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.overflow
}

func (s *LogSubscription) markOverflow() {
	s.mu.Lock()
	s.overflow = true
	s.mu.Unlock()
}

func (s *LogSubscription) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.closed {
		s.closed = true
		close(s.Chunks)
	}
}

// LogStream is an in-process log broadcaster isolated per run.
//
// One channel per run: a UI opened on one run receives only that run's chunks and won't drop its
// own because another run is flooding logs. In multi-replica deployments each replica broadcasts
// independently and clients catch up using the id cursor.
type LogStream struct {
	mu   sync.RWMutex
	subs map[string]map[*LogSubscription]struct{}
}

// NewLogStream creates a broadcaster.
func NewLogStream() *LogStream {
	return &LogStream{subs: map[string]map[*LogSubscription]struct{}{}}
}

// Subscribe subscribes to log chunks of a run.
func (l *LogStream) Subscribe(runID string) *LogSubscription {
	sub := &LogSubscription{RunID: runID, Chunks: make(chan v1.RunLogChunk, logStreamBuffer)}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.subs[runID] == nil {
		l.subs[runID] = map[*LogSubscription]struct{}{}
	}
	l.subs[runID][sub] = struct{}{}
	return sub
}

// Unsubscribe cancels the subscription and closes the channel.
func (l *LogStream) Unsubscribe(sub *LogSubscription) {
	if sub == nil {
		return
	}
	l.mu.Lock()
	if subs, ok := l.subs[sub.RunID]; ok {
		delete(subs, sub)
		if len(subs) == 0 {
			delete(l.subs, sub.RunID)
		}
	}
	l.mu.Unlock()
	sub.close()
}

// Publish broadcasts already-persisted log chunks (ascending by id).
func (l *LogStream) Publish(runID string, chunks []v1.RunLogChunk) {
	if len(chunks) == 0 {
		return
	}
	l.mu.RLock()
	defer l.mu.RUnlock()
	subs := l.subs[runID]
	for sub := range subs {
		for _, chunk := range chunks {
			select {
			case sub.Chunks <- chunk:
			default:
				sub.markOverflow()
			}
		}
	}
}

// LogStreams returns the run log broadcaster for HTTP-layer subscriptions. Returns nil when the service is not wired up.
func (s *Service) LogStreams() *LogStream { return s.logStream }
