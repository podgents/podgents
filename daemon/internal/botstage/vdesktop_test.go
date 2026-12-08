package botstage

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/daemon/internal/vdesktop"
)

func TestDiscoverVirtualDesktopAndScreenshotAuth(t *testing.T) {
	dataDir := t.TempDir()
	if _, ok := DiscoverVirtualDesktop(dataDir); ok {
		t.Fatalf("expected no virtual desktop when state.json is absent")
	}

	// Sleeping state must not advertise an active stream.
	if err := vdesktop.WriteState(dataDir, vdesktop.State{
		Enabled: true,
		State:   v1.VirtualDesktopStateSleeping,
	}); err != nil {
		t.Fatalf("write sleeping state: %v", err)
	}
	if _, ok := DiscoverVirtualDesktop(dataDir); ok {
		t.Fatalf("expected sleeping virtual desktop not to discover as live")
	}

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/screenshot" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer tok-123" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write([]byte{0xff, 0xd8, 0xff, 0xd9})
	}))
	defer ts.Close()

	_, portStr, _ := net.SplitHostPort(ts.Listener.Addr().String())
	port, _ := strconv.Atoi(portStr)

	if err := vdesktop.WriteState(dataDir, vdesktop.State{
		Enabled:     true,
		State:       v1.VirtualDesktopStateRunning,
		StreamPort:  port,
		StreamToken: "tok-123",
	}); err != nil {
		t.Fatalf("write running state: %v", err)
	}
	disc, ok := DiscoverVirtualDesktop(dataDir)
	if !ok || disc.StreamPort != port || disc.StreamToken != "tok-123" || disc.Title != "Linux" {
		t.Fatalf("unexpected discovered virtual desktop: ok=%v disc=%+v", ok, disc)
	}

	raw, isJPEG, err := fetchVirtualDesktopScreenshot(context.Background(), disc)
	if err != nil || !isJPEG || len(raw) != 4 {
		t.Fatalf("fetchVirtualDesktopScreenshot failed: len=%d isJPEG=%v err=%v", len(raw), isJPEG, err)
	}
}
