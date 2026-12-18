package stats

import (
	"fmt"
	"testing"
	"time"
)

func TestSortAttentionOrderingAndTieBreak(t *testing.T) {
	base := time.Date(2026, 11, 4, 12, 0, 0, 0, time.UTC)
	items := []AttentionItem{
		{ResourceID: "b", OccurredAt: base.Add(-time.Minute)},
		{ResourceID: "c", OccurredAt: base},
		{ResourceID: "a", OccurredAt: base},
		{ResourceID: "d", OccurredAt: base.Add(time.Minute)},
	}
	sortAttention(items)
	want := []string{"d", "a", "c", "b"}
	for i, id := range want {
		if items[i].ResourceID != id {
			t.Fatalf("items[%d].ResourceID = %q, want %q", i, items[i].ResourceID, id)
		}
	}
}

func BenchmarkSortAttention(b *testing.B) {
	base := time.Date(2026, 11, 4, 12, 0, 0, 0, time.UTC)
	src := make([]AttentionItem, 200)
	for i := range src {
		src[i] = AttentionItem{
			ResourceID: fmt.Sprintf("res-%04d", (i*73)%200),
			OccurredAt: base.Add(time.Duration(i%25) * time.Second),
		}
	}
	buf := make([]AttentionItem, len(src))
	b.ResetTimer()
	for range b.N {
		copy(buf, src)
		sortAttention(buf)
	}
}

func BenchmarkCursorRoundTrip(b *testing.B) {
	at := time.Date(2026, 11, 3, 10, 45, 0, 123000000, time.UTC)
	id := "7c6f0d1e-0000-4000-8000-000000000000"
	b.ResetTimer()
	for range b.N {
		encoded := formatCursor(at, id)
		if _, _, err := parseCursor(encoded); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkAggregateResourceSamples(b *testing.B) {
	now := time.Date(2026, 11, 4, 10, 0, 0, 0, time.UTC)
	ttl := time.Minute
	targets := make([]SampleTarget, 64)
	samples := make(map[string]storedSample, len(targets))
	for i := range targets {
		targets[i] = SampleTarget{
			AppID:         fmt.Sprintf("app-%02d", i),
			EnvironmentID: "env-1",
			ClusterID:     "cluster-1",
		}
		cpu := int64(250 + i*10)
		mem := int64(1<<28 + i*(1<<20))
		samples[targets[i].key()] = storedSample{
			ObservedAt:    now.Add(-time.Duration(i%30) * time.Second),
			CPUMillicores: &cpu,
			MemoryBytes:   &mem,
			Pods:          2,
		}
	}
	b.ResetTimer()
	for range b.N {
		_ = aggregateResourceSamples(targets, samples, now, ttl)
	}
}
