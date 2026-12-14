package httpapi_test

import (
	"context"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/events"
)

// Pause the handler on either side of the journal snapshot while the publisher keeps running.
type streamJournal struct {
	*fakeJournal
	before, after chan chan struct{}
}

func (j *streamJournal) LatestSequence(ctx context.Context, workspaceID string) (int64, error) {
	pause := func(gate chan chan struct{}) {
		resume := make(chan struct{})
		select {
		case gate <- resume:
			select {
			case <-resume:
			case <-ctx.Done():
			}
		case <-ctx.Done():
		}
	}
	pause(j.before)
	latest, err := j.fakeJournal.LatestSequence(ctx, workspaceID)
	pause(j.after)
	return latest, err
}

// Simulate a storage page limit smaller than the configured replay window.
func (j *streamJournal) EventsAfter(ctx context.Context, workspaceID string, after int64, limit int) ([]v1.EventEnvelope, error) {
	return j.fakeJournal.EventsAfter(ctx, workspaceID, after, min(limit, 1))
}

type streamVisibility struct {
	checks atomic.Int32
	denied atomic.Bool
}

func (v *streamVisibility) CanViewTopic(_ context.Context, _, topicID, _ string) (bool, error) {
	if topicID != "topic-1" {
		return true, nil
	}
	v.checks.Add(1)
	return !v.denied.Load(), nil
}

func TestEventStreamConcurrentSubscription(t *testing.T) {
	for _, tc := range []struct {
		name   string
		replay int
	}{
		{"empty snapshot", 0},
		{"replay overlaps live", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			journal := &streamJournal{newFakeJournal(), make(chan chan struct{}), make(chan chan struct{})}
			server, api := newTestServer(t, journal)
			visibility := &streamVisibility{}
			api.TopicVisibility = visibility
			publisher := events.Publisher{Journal: journal, Hub: api.Hub}
			publish := func(topicID string) {
				event := sampleEnvelope(workspaceJia, v1.EventRoundSilent)
				event.Subject.TopicID = topicID
				if _, err := publisher.Append(t.Context(), event); err != nil {
					t.Fatal(err)
				}
			}

			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/api/v1/workspaces/"+workspaceJia+"/events/stream", nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Authorization", "Bearer "+tokenJia)
			response := make(chan *http.Response, 1)
			go func() {
				resp, err := http.DefaultClient.Do(req)
				if err != nil {
					t.Errorf("open stream: %v", err)
				}
				response <- resp
			}()
			waitFor := func(gate chan chan struct{}) chan struct{} {
				select {
				case resume := <-gate:
					return resume
				case <-ctx.Done():
					t.Fatal(ctx.Err())
					return nil
				}
			}
			resume := waitFor(journal.before)
			for range tc.replay {
				publish("topic-1")
			}
			close(resume)
			resume = waitFor(journal.after)
			if tc.replay == 0 {
				publish("topic-1")
				publish("topic-1")
			}
			// The third write commits first, but the fourth reaches the hub first.
			third, err := journal.AppendEvent(ctx, sampleEnvelope(workspaceJia, v1.EventRoundSilent))
			if err != nil {
				t.Fatal(err)
			}
			publish("topic-1")
			api.Hub.Publish(third)
			close(resume)
			resp := <-response
			if resp == nil {
				return
			}
			defer resp.Body.Close()
			frames := readFrames(t, resp.Body, func(fs []frame) bool { return len(fs) == 4 }, 3*time.Second)
			if len(frames) != 4 || frames[0].id != "1" || frames[1].id != "2" || frames[2].id != "3" || frames[3].id != "4" {
				t.Fatalf("want sequences 1..4 exactly once, got %+v", frames)
			}
			if checks, want := visibility.checks.Load(), int32(1+tc.replay/2); checks != want {
				t.Fatalf("visibility checks = %d, want %d (one per nonempty batch)", checks, want)
			}

			// A later burst must not inherit a previous allow decision.
			visibility.denied.Store(true)
			publish("topic-1")
			publish("topic-2")
			frames = readFrames(t, resp.Body, func(fs []frame) bool { return len(fs) == 1 }, time.Second)
			if len(frames) != 1 || frames[0].id != "6" {
				t.Fatalf("want only the still-visible topic, got %+v", frames)
			}
		})
	}
}
