package httpapi_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/podgents/podgents/server/internal/httpapi"
)

func TestShutdownDrainsStreamsButFinishesOrdinaryRequests(t *testing.T) {
	api := httpapi.New(testConfig(), newFakeJournal(), nil, testResolver(), nil)
	started := make(chan struct{})
	release := make(chan struct{})
	api.Ready = func(ctx context.Context) error {
		close(started)
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	srv := httptest.NewServer(api.Routes())
	defer srv.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		srv.URL+"/api/v1/workspaces/"+workspaceJia+"/events/stream?after_sequence=1", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+tokenJia)
	stream, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Body.Close()
	if stream.StatusCode != http.StatusOK {
		t.Fatalf("stream: %s", stream.Status)
	}

	readyReq, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/readyz", nil)
	if err != nil {
		t.Fatal(err)
	}
	ready := make(chan int, 1)
	go func() {
		resp, err := srv.Client().Do(readyReq)
		if err != nil {
			ready <- 0
			return
		}
		defer resp.Body.Close()
		ready <- resp.StatusCode
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	shutdownCtx, stop := context.WithTimeout(ctx, 2*time.Second)
	defer stop()
	shutdown := make(chan error, 1)
	api.CloseEventStreams()
	go func() { shutdown <- srv.Config.Shutdown(shutdownCtx) }()
	// The live request must end without a client disconnect or a heartbeat.
	if _, err := io.Copy(io.Discard, stream.Body); err != nil {
		t.Fatal(err)
	}
	close(release)
	if err := <-shutdown; err != nil {
		t.Fatal(err)
	}
	if status := <-ready; status != http.StatusOK {
		t.Fatalf("ordinary request: status %d", status)
	}
}
