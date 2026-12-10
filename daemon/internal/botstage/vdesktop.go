package botstage

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/daemon/internal/vdesktop"
)

// DiscoverVirtualDesktop checks whether the machine's optional Linux virtual desktop is live
// and returns its loopback x11stage stream coordinates.
func DiscoverVirtualDesktop(dataDir string) (DiscoveredSession, bool) {
	return DiscoverVirtualDesktopSession(dataDir, "", v1.VirtualDesktopStageSession)
}

// DiscoverVirtualDesktopSession locates either the local singleton virtual desktop ("vdesktop")
// or a workspace-scoped pooled Docker virtual desktop ("vdesktop-<compact_id>").
func DiscoverVirtualDesktopSession(dataDir, workspaceID, sessionName string) (DiscoveredSession, bool) {
	if compactID, ok := v1.ParseVirtualDesktopInstanceStageSession(sessionName); ok {
		if workspaceID == "" {
			return DiscoveredSession{}, false
		}
		_, st, found := vdesktop.FindPoolInstanceByCompactID(dataDir, workspaceID, compactID)
		if !found || st.State != v1.VirtualDesktopStateRunning || st.StreamPort <= 0 {
			return DiscoveredSession{}, false
		}
		return DiscoveredSession{
			SessionName: sessionName,
			StreamPort:  st.StreamPort,
			StreamToken: st.StreamToken,
			PID:         st.PID,
			Title:       "Linux",
			Engine:      "x11stage",
		}, true
	}
	st, ok := vdesktop.ReadState(dataDir)
	if !ok || !st.Enabled || st.State != v1.VirtualDesktopStateRunning || st.StreamPort <= 0 {
		return DiscoveredSession{}, false
	}
	return DiscoveredSession{
		SessionName: v1.VirtualDesktopStageSession,
		StreamPort:  st.StreamPort,
		StreamToken: st.StreamToken,
		PID:         st.PID,
		Title:       "Linux",
		Engine:      "x11stage",
	}, true
}

func fetchVirtualDesktopScreenshot(ctx context.Context, disc DiscoveredSession) ([]byte, bool, error) {
	if disc.StreamPort <= 0 {
		return nil, false, fmt.Errorf("virtual desktop stream port unavailable")
	}
	reqCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/screenshot", disc.StreamPort), nil)
	if err != nil {
		return nil, false, err
	}
	if disc.StreamToken != "" {
		req.Header.Set("Authorization", "Bearer "+disc.StreamToken)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return nil, false, fmt.Errorf("virtual desktop screenshot HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, false, err
	}
	return data, true, nil
}
