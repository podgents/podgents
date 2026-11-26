package infra

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// slowStreamServer writes one line per interval for lines lines, then closes.
func slowStreamServer(t *testing.T, interval time.Duration, lines int) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		w.WriteHeader(http.StatusOK)
		flusher, _ := w.(http.Flusher)
		for index := 0; index < lines; index++ {
			if _, err := fmt.Fprintf(w, "line-%d\n", index); err != nil {
				return
			}
			if flusher != nil {
				flusher.Flush()
			}
			select {
			case <-r.Context().Done():
				return
			case <-time.After(interval):
			}
		}
	}))
	t.Cleanup(server.Close)
	return server
}

func streamEndpoint(server *httptest.Server, client HTTPDoer) kubeEndpoint {
	return kubeEndpoint{client: client, stream: nil, base: server.URL, token: "token"}
}

// TestStreamClientOutlivesWholeRequestTimeout verifies that a client with a
// whole-request timeout truncates the body mid-read, while a stream client
// without one reads the same content fully.
func TestStreamClientOutlivesWholeRequestTimeout(t *testing.T) {
	// 4 lines × 40ms ≈ 160ms, well above the whole-request timeout (60ms).
	server := slowStreamServer(t, 40*time.Millisecond, 4)
	prober := &kubeProber{client: &http.Client{Timeout: 60 * time.Millisecond}, timeout: 60 * time.Millisecond}

	bounded, err := prober.clientFor("")
	if err != nil {
		t.Fatalf("clientFor: %v", err)
	}
	boundedClient := &ClusterClient{endpoint: streamEndpoint(server, bounded)}
	body, status, err := boundedClient.Stream(context.Background(), "/log")
	if err == nil && status == http.StatusOK {
		payload, readErr := io.ReadAll(body)
		_ = body.Close()
		if readErr == nil && strings.Count(string(payload), "line-") == 4 {
			t.Fatal("bounded client must not complete a stream longer than its whole-request timeout")
		}
	}

	streamed, err := prober.streamClientFor("")
	if err != nil {
		t.Fatalf("streamClientFor: %v", err)
	}
	streamClient := &ClusterClient{endpoint: kubeEndpoint{
		client: bounded, stream: streamed, base: server.URL, token: "token",
	}}
	body, status, err = streamClient.Stream(context.Background(), "/log")
	if err != nil {
		t.Fatalf("stream read failed: %v", err)
	}
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200", status)
	}
	payload, err := io.ReadAll(body)
	_ = body.Close()
	if err != nil {
		t.Fatalf("stream body must not be cut by the whole-request timeout: %v", err)
	}
	if got := strings.Count(string(payload), "line-"); got != 4 {
		t.Fatalf("streamed %d lines, want 4 (payload %q)", got, string(payload))
	}
}

// TestStreamClientKeepsHeaderWaitBounded verifies that waiting for response
// headers stays bounded without a whole-request timeout.
func TestStreamClientKeepsHeaderWaitBounded(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(400 * time.Millisecond):
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(server.Close)

	prober := &kubeProber{client: &http.Client{}, timeout: 80 * time.Millisecond}
	streamed, err := prober.streamClientFor("")
	if err != nil {
		t.Fatalf("streamClientFor: %v", err)
	}
	client := &ClusterClient{endpoint: streamEndpoint(server, streamed)}
	started := time.Now()
	_, _, err = client.Stream(context.Background(), "/log")
	elapsed := time.Since(started)
	if err == nil {
		t.Fatal("header wait must be bounded")
	}
	if elapsed > 300*time.Millisecond {
		t.Fatalf("header wait took %v, want bounded by ResponseHeaderTimeout", elapsed)
	}
}

// TestStreamClientCancelReleasesBody verifies reads return promptly after ctx
// cancellation without leaking connections or goroutines.
func TestStreamClientCancelReleasesBody(t *testing.T) {
	blocked := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		w.WriteHeader(http.StatusOK)
		if flusher, ok := w.(http.Flusher); ok {
			flusher.Flush()
		}
		select {
		case <-r.Context().Done():
		case <-blocked:
		}
	}))
	t.Cleanup(server.Close)
	t.Cleanup(func() { close(blocked) })

	prober := &kubeProber{client: &http.Client{}, timeout: time.Second}
	streamed, err := prober.streamClientFor("")
	if err != nil {
		t.Fatalf("streamClientFor: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	client := &ClusterClient{endpoint: streamEndpoint(server, streamed)}
	body, status, err := client.Stream(ctx, "/log")
	if err != nil || status != http.StatusOK {
		t.Fatalf("stream open failed: status=%d err=%v", status, err)
	}
	time.AfterFunc(30*time.Millisecond, cancel)
	started := time.Now()
	_, readErr := io.ReadAll(body)
	_ = body.Close()
	if readErr == nil {
		t.Fatal("canceled stream must return an error")
	}
	if elapsed := time.Since(started); elapsed > 2*time.Second {
		t.Fatalf("cancel took %v, want prompt release", elapsed)
	}
	if !isCanceledOrDeadline(readErr) {
		t.Fatalf("cancel error should be context-typed, got %v", readErr)
	}
}

func isCanceledOrDeadline(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}
