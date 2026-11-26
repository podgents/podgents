package httpapi_test

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

// TestInstallScriptIsPublicAndSecretFree covers the bootstrap script endpoint: it is public like the login page,
// but its content must not contain any tokens, repository credentials, or install session info (parameters come from the setup instructions).
func TestInstallScriptIsPublicAndSecretFree(t *testing.T) {
	httpServer, _ := newTestServer(t, newFakeJournal())
	response, err := http.Get(httpServer.URL + "/install.sh")
	if err != nil {
		t.Fatalf("get install.sh: %v", err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("install.sh status = %d", response.StatusCode)
	}
	if contentType := response.Header.Get("Content-Type"); !strings.HasPrefix(contentType, "text/x-shellscript") {
		t.Fatalf("content type = %q", contentType)
	}
	if cache := response.Header.Get("Cache-Control"); cache != "no-store" {
		t.Fatalf("cache-control = %q, want no-store", cache)
	}
	body, _ := io.ReadAll(response.Body)
	script := string(body)
	if !strings.Contains(script, "--server") || !strings.Contains(script, "--token") {
		t.Fatalf("installer must document its parameters: %s", script[:200])
	}
	for _, forbidden := range []string{"ts_sess_", "github_token", "GITHUB_TOKEN"} {
		if strings.Contains(script, forbidden) {
			t.Fatalf("installer must not contain %q", forbidden)
		}
	}
}

// TestInstallManifestRequiresConnectToken covers token auth: without a token it returns 401 per contract,
// without accessing the database or revealing whether the artifact exists.
func TestInstallManifestRequiresConnectToken(t *testing.T) {
	httpServer, _ := newTestServer(t, newFakeJournal())
	response, err := http.Get(httpServer.URL + "/api/v1/install/manifest")
	if err != nil {
		t.Fatalf("get manifest: %v", err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("manifest without token status = %d, want 401", response.StatusCode)
	}
}

// TestInstallProgressRequiresConnectToken covers that progress reporting also accepts only the connect token.
func TestInstallProgressRequiresConnectToken(t *testing.T) {
	httpServer, _ := newTestServer(t, newFakeJournal())
	request, err := http.NewRequest(http.MethodPost, httpServer.URL+"/api/v1/install/progress",
		strings.NewReader(`{"stage":"downloaded"}`))
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("post progress: %v", err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("progress without token status = %d, want 401", response.StatusCode)
	}
}

