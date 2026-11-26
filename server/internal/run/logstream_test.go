package run

import (
	"testing"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// TestLogStreamIsolatesRunsAndKeepsOrder verifies broadcasts are isolated per run and preserve ID order: a UI opened for one run must not receive chunks from another run, nor lose its own chunks when others publish logs.
func TestLogStreamIsolatesRunsAndKeepsOrder(t *testing.T) {
	stream := NewLogStream()
	first := stream.Subscribe("run-1")
	second := stream.Subscribe("run-2")
	defer stream.Unsubscribe(first)
	defer stream.Unsubscribe(second)

	stream.Publish("run-1", []v1.RunLogChunk{
		{ID: 1, Content: "a"},
		{ID: 2, Content: "b"},
	})
	stream.Publish("run-2", []v1.RunLogChunk{{ID: 9, Content: "other"}})

	for _, want := range []int64{1, 2} {
		select {
		case chunk := <-first.Chunks:
			if chunk.ID != want {
				t.Fatalf("chunk id = %d, want %d", chunk.ID, want)
			}
		default:
			t.Fatalf("missing chunk %d", want)
		}
	}
	select {
	case chunk := <-first.Chunks:
		t.Fatalf("run-1 must not receive foreign chunk %d", chunk.ID)
	default:
	}
	if chunk := <-second.Chunks; chunk.ID != 9 {
		t.Fatalf("run-2 chunk = %d, want 9", chunk.ID)
	}
	if first.Overflowed() {
		t.Fatal("in-order delivery must not be marked as overflow")
	}
}

// TestLogStreamMarksOverflow verifies a full buffer is not silently dropped: overflow is marked so the handler emits stream.reset.
func TestLogStreamMarksOverflow(t *testing.T) {
	stream := NewLogStream()
	sub := stream.Subscribe("run-overflow")
	defer stream.Unsubscribe(sub)

	chunks := make([]v1.RunLogChunk, logStreamBuffer+8)
	for index := range chunks {
		chunks[index] = v1.RunLogChunk{ID: int64(index + 1)}
	}
	stream.Publish("run-overflow", chunks)

	if !sub.Overflowed() {
		t.Fatal("overflow must be observable: a silently dropped chunk is a lie about completeness")
	}
}

// TestLogStreamUnsubscribeStopsDelivery verifies delivery stops after unsubscribe and the channel closes cleanly.
func TestLogStreamUnsubscribeStopsDelivery(t *testing.T) {
	stream := NewLogStream()
	sub := stream.Subscribe("run-closed")
	stream.Unsubscribe(sub)

	stream.Publish("run-closed", []v1.RunLogChunk{{ID: 1}})
	if _, open := <-sub.Chunks; open {
		t.Fatal("unsubscribed channel must be closed")
	}
}
