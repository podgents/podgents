package install

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

const testDigest = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

func testManifest() Manifest {
	return Manifest{
		Version:          "0.1.3",
		MinDaemonVersion: "0.1.0",
		Targets: []ManifestTarget{
			{OS: "darwin", Arch: "arm64", Size: 10, SHA256: testDigest},
			{OS: "linux", Arch: "amd64", Size: 20, SHA256: testDigest},
			{OS: "linux", Arch: "arm64", Size: 30, SHA256: testDigest},
		},
	}
}

func TestManifestValidateRejectsNonAllowlistAndBadDigest(t *testing.T) {
	if err := testManifest().Validate(DefaultTargets); err != nil {
		t.Fatalf("valid manifest rejected: %v", err)
	}
	cases := map[string]Manifest{
		"intel mac": {Version: "0.1.3", Targets: []ManifestTarget{
			{OS: "darwin", Arch: "amd64", Size: 1, SHA256: testDigest},
		}},
		"duplicate": {Version: "0.1.3", Targets: []ManifestTarget{
			{OS: "linux", Arch: "amd64", Size: 1, SHA256: testDigest},
			{OS: "linux", Arch: "amd64", Size: 1, SHA256: testDigest},
		}},
		"bad sha": {Version: "0.1.3", Targets: []ManifestTarget{
			{OS: "linux", Arch: "amd64", Size: 1, SHA256: "zz"},
		}},
		"zero size": {Version: "0.1.3", Targets: []ManifestTarget{
			{OS: "linux", Arch: "amd64", Size: 0, SHA256: testDigest},
		}},
		"no version": {Targets: []ManifestTarget{
			{OS: "linux", Arch: "amd64", Size: 1, SHA256: testDigest},
		}},
	}
	for name, manifest := range cases {
		if err := manifest.Validate(DefaultTargets); err == nil {
			t.Fatalf("%s: invalid manifest must be rejected", name)
		}
	}
}

func TestValidatePublicURLRejectsUnreachableValues(t *testing.T) {
	cases := []struct {
		name        string
		raw         string
		environment string
		wantReason  string
	}{
		{"empty", "", "production", "public_url_unconfigured"},
		{"loopback", "https://127.0.0.1:8080", "production", "public_url_loopback"},
		{"localhost", "https://localhost", "production", "public_url_loopback"},
		{"plain http", "http://podgents.example.com", "production", "public_url_requires_https"},
		{"whitespace", "https://podgents.example.com/ path", "production", "public_url_invalid"},
		{"no host", "https://", "production", "public_url_invalid"},
	}
	for _, testCase := range cases {
		err := ValidatePublicURL(testCase.raw, testCase.environment)
		if err == nil {
			t.Fatalf("%s: %q must be rejected", testCase.name, testCase.raw)
		}
		var apiErr v1.APIError
		if !errors.As(err, &apiErr) {
			t.Fatalf("%s: expected contract error, got %T", testCase.name, err)
		}
		if apiErr.Code != v1.ErrUnavailable {
			t.Fatalf("%s: code = %s, want unavailable", testCase.name, apiErr.Code)
		}
		if apiErr.Details["reason"] != testCase.wantReason {
			t.Fatalf("%s: reason = %v, want %s", testCase.name, apiErr.Details["reason"], testCase.wantReason)
		}
	}
	for _, allowed := range []string{"https://podgents.example.com", "http://localhost:8080/"} {
		environment := "production"
		if strings.HasPrefix(allowed, "http://") {
			environment = "dev"
		}
		if err := ValidatePublicURL(allowed, environment); err != nil {
			t.Fatalf("%q should be accepted in %s: %v", allowed, environment, err)
		}
	}
}

func TestInstallCommandIsSingleLineAndCarriesWorkspace(t *testing.T) {
	service := New(nil, Options{
		PublicURL: "https://podgents.example.com/", Environment: "production",
		Version: "0.1.3", LocalDir: t.TempDir(),
	})
	if !service.Configured() {
		t.Fatal("local artifact directory must count as a configured source")
	}
	command, err := service.InstallCommand("ws-1", "tok-1")
	if err != nil {
		t.Fatalf("install command: %v", err)
	}
	if strings.Contains(command, "\n") {
		t.Fatalf("install command must be single-line: %q", command)
	}
	for _, want := range []string{
		"curl -fsSL https://podgents.example.com/install.sh",
		"--server https://podgents.example.com",
		"--workspace ws-1",
		"--token tok-1",
	} {
		if !strings.Contains(command, want) {
			t.Fatalf("install command missing %q: %s", want, command)
		}
	}
	// No GitHub URL or repository credential is emitted; the installer only talks to the control plane.
	if strings.Contains(command, "github.com") {
		t.Fatalf("install command must not point at GitHub: %s", command)
	}
}

func TestUnconfiguredServiceFailsClosed(t *testing.T) {
	for name, options := range map[string]Options{
		"no version":   {PublicURL: "https://podgents.example.com", LocalDir: t.TempDir()},
		"latest":       {PublicURL: "https://podgents.example.com", Version: "latest", LocalDir: t.TempDir()},
		"no source":    {PublicURL: "https://podgents.example.com", Version: "0.1.3"},
		"empty config": {},
	} {
		service := New(nil, options)
		if service.Configured() {
			t.Fatalf("%s: service must not be configured", name)
		}
		if _, err := service.Manifest(context.Background(), "tok"); err == nil {
			t.Fatalf("%s: manifest must fail closed", name)
		}
	}
}

func TestDeriveSessionStatePriority(t *testing.T) {
	now := time.Date(2026, 11, 5, 10, 0, 0, 0, time.UTC)
	used := now.Add(-time.Minute)
	reused := StageReusedExisting
	future := now.Add(10 * time.Minute)
	past := now.Add(-time.Minute)
	machineID := "machine-1"

	cases := []struct {
		name      string
		record    tokenRecord
		machineID *string
		revoked   *time.Time
		want      string
	}{
		{"revoked wins", tokenRecord{ExpiresAt: future, UsedAt: &used}, &machineID, &past, StateRevoked},
		{"reused is terminal", tokenRecord{ExpiresAt: past, Stage: &reused}, &machineID, nil, StateReused},
		{"enrolled", tokenRecord{ExpiresAt: past, UsedAt: &used}, &machineID, nil, StateEnrolled},
		{"expired", tokenRecord{ExpiresAt: past}, nil, nil, StateExpired},
		{"pending", tokenRecord{ExpiresAt: future}, nil, nil, StatePending},
	}
	for _, testCase := range cases {
		got := deriveSessionState(testCase.record, testCase.machineID, testCase.revoked, now)
		if got != testCase.want {
			t.Fatalf("%s: state = %s, want %s", testCase.name, got, testCase.want)
		}
	}
}

func TestDeriveMachineStateUsesServerObservation(t *testing.T) {
	now := time.Date(2026, 11, 5, 10, 0, 0, 0, time.UTC)
	recent := now.Add(-30 * time.Second)
	stale := now.Add(-5 * time.Minute)
	revoked := now.Add(-time.Hour)
	unknown := "unknown"
	if got := deriveMachineState(&unknown, nil, nil, now, 90*time.Second); got != "unknown" {
		t.Fatalf("no heartbeat yet = %s, want unknown", got)
	}
	if got := deriveMachineState(&unknown, &recent, nil, now, 90*time.Second); got != "online" {
		t.Fatalf("recent heartbeat = %s, want online", got)
	}
	if got := deriveMachineState(&unknown, &stale, nil, now, 90*time.Second); got != "offline" {
		t.Fatalf("stale heartbeat = %s, want offline", got)
	}
	if got := deriveMachineState(&unknown, &recent, &revoked, now, 90*time.Second); got != "offline" {
		t.Fatalf("revoked machine = %s, want offline", got)
	}
}

func TestDirSourceServesManifestAndArtifact(t *testing.T) {
	dir := t.TempDir()
	manifest := testManifest()
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), mustJSON(t, manifest), 0o600); err != nil {
		t.Fatal(err)
	}
	body := []byte("tarball-bytes")
	if err := os.WriteFile(filepath.Join(dir, ArtifactName("0.1.3", "linux", "amd64")), body, 0o600); err != nil {
		t.Fatal(err)
	}
	source := &dirSource{dir: dir, version: "0.1.3"}
	got, err := source.Manifest(context.Background())
	if err != nil {
		t.Fatalf("manifest: %v", err)
	}
	if got.Version != "0.1.3" || len(got.Targets) != 3 {
		t.Fatalf("unexpected manifest: %+v", got)
	}
	reader, err := source.Open(context.Background(), ManifestTarget{OS: "linux", Arch: "amd64", Size: 13, SHA256: testDigest})
	if err != nil {
		t.Fatalf("open artifact: %v", err)
	}
	defer func() { _ = reader.Close() }()
	data, _ := io.ReadAll(reader)
	if string(data) != string(body) {
		t.Fatalf("artifact bytes = %q", data)
	}
	if _, err := source.Open(context.Background(), ManifestTarget{OS: "linux", Arch: "arm64"}); err == nil {
		t.Fatal("missing artifact must fail")
	} else {
		var apiErr v1.APIError
		if !errors.As(err, &apiErr) || apiErr.Code != v1.ErrNotFound {
			t.Fatalf("missing artifact error = %v, want not_found", err)
		}
	}
}

func TestDirSourceMissingManifestFailsClosed(t *testing.T) {
	source := &dirSource{dir: t.TempDir(), version: "0.1.3"}
	_, err := source.Manifest(context.Background())
	var apiErr v1.APIError
	if !errors.As(err, &apiErr) || apiErr.Code != v1.ErrNotFound {
		t.Fatalf("missing manifest error = %v, want not_found(artifact_unavailable)", err)
	}
}

func TestGithubSourceReadsPrivateRelease(t *testing.T) {
	manifestBody := mustJSON(t, testManifest())
	artifactBody := []byte("github-artifact-1234")
	var sawToken string
	var api *httptest.Server
	api = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if token := r.Header.Get("Authorization"); token != "" {
			sawToken = token
		}
		switch r.URL.Path {
		case "/repos/podgents/podgents/releases/tags/v0.1.3":
			_, _ = w.Write([]byte(`{"tag_name":"v0.1.3","assets":[` +
				`{"name":"manifest.json","size":` + itoa(len(manifestBody)) + `,"url":"` + api.URL + `/assets/1"},` +
				`{"name":"podgents-agent-0.1.3-linux-amd64.tar.gz","size":` + itoa(len(artifactBody)) + `,"url":"` + api.URL + `/assets/2"}` +
				`]}`))
		case "/assets/1":
			_, _ = w.Write(manifestBody)
		case "/assets/2":
			_, _ = w.Write(artifactBody)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer api.Close()

	source := &githubSource{
		repo: "podgents/podgents", token: "pat-secret", version: "0.1.3",
		client: api.Client(), apiBase: api.URL, ttl: time.Minute,
	}
	manifest, err := source.Manifest(context.Background())
	if err != nil {
		t.Fatalf("github manifest: %v", err)
	}
	if manifest.Version != "0.1.3" {
		t.Fatalf("manifest version = %s", manifest.Version)
	}
	target, ok := manifest.Target("linux", "amd64")
	if !ok {
		t.Fatal("linux/amd64 must be in the manifest")
	}
	reader, err := source.Open(context.Background(), target)
	if err != nil {
		t.Fatalf("github artifact: %v", err)
	}
	data, _ := io.ReadAll(reader)
	_ = reader.Close()
	if string(data) != string(artifactBody) {
		t.Fatalf("artifact bytes = %q", data)
	}
	if sawToken != "Bearer pat-secret" {
		t.Fatalf("repository credential must be sent to GitHub only, saw %q", sawToken)
	}
}

func TestGithubSourceWithoutReleaseIsUnavailable(t *testing.T) {
	api := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer api.Close()
	source := &githubSource{repo: "o/r", version: "0.1.3", client: api.Client(), apiBase: api.URL}
	_, err := source.Manifest(context.Background())
	var apiErr v1.APIError
	if !errors.As(err, &apiErr) || apiErr.Code != v1.ErrNotFound {
		t.Fatalf("missing release error = %v, want not_found", err)
	}
}

func TestUnsetComponentVersionsReportsManifestOnlyVersions(t *testing.T) {
	dir := t.TempDir()
	manifest := testManifest()
	manifest.ControlplaneVersion = "0.1.3.1"
	manifest.WebVersion = "0.1.3.1"
	manifest.DesktopVersion = "0.1.3-1"
	data, err := json.Marshal(manifest)
	if err != nil {
		t.Fatalf("marshal manifest: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), data, 0o600); err != nil {
		t.Fatalf("write manifest: %v", err)
	}

	// A component the config names is reported only when the manifest disagrees, which
	// verifyComponentVersions already fails closed on; the report covers the silent case.
	unset := unsetComponentVersions(Options{LocalDir: dir, WebVersion: "0.1.3.1"})
	want := []string{"controlplane", "desktop"}
	if len(unset) != len(want) {
		t.Fatalf("unset versions = %v, want %v", unset, want)
	}
	for index, component := range want {
		if unset[index] != component {
			t.Fatalf("unset versions = %v, want %v", unset, want)
		}
	}

	// Without a local artifact directory there is no manifest to compare against.
	if got := unsetComponentVersions(Options{}); len(got) != 0 {
		t.Fatalf("no local dir must report nothing: %v", got)
	}
	// A directory without a manifest stays quiet; the request path reports it when it matters.
	if got := unsetComponentVersions(Options{LocalDir: t.TempDir()}); len(got) != 0 {
		t.Fatalf("missing manifest must report nothing: %v", got)
	}
}

func TestVerifyComponentVersionsRejectsPartialRelease(t *testing.T) {
	manifest := testManifest()
	manifest.ControlplaneVersion = "0.1.2.0"
	manifest.WebVersion = "0.1.2.0"
	manifest.DesktopVersion = "0.1.2-0"
	opts := Options{
		Version:             manifest.Version,
		ControlplaneVersion: manifest.ControlplaneVersion,
		WebVersion:          manifest.WebVersion,
		DesktopVersion:      manifest.DesktopVersion,
	}
	if err := verifyComponentVersions(manifest, opts); err != nil {
		t.Fatalf("matching versions rejected: %v", err)
	}
	// An empty configured version skips the check for that artifact.
	if err := verifyComponentVersions(manifest, Options{}); err != nil {
		t.Fatalf("unconfigured checks must pass: %v", err)
	}

	stale := opts
	stale.WebVersion = "0.1.2.1"
	err := verifyComponentVersions(manifest, stale)
	var apiErr v1.APIError
	if !errors.As(err, &apiErr) || apiErr.Code != v1.ErrUnavailable {
		t.Fatalf("mismatch error = %v, want unavailable", err)
	}
	if apiErr.Details["reason"] != "artifact_manifest_component_mismatch" ||
		apiErr.Details["component"] != "web" {
		t.Fatalf("unexpected mismatch details: %+v", apiErr.Details)
	}
}

func TestManifestValidateAcceptsComponentVersionShapes(t *testing.T) {
	for name, version := range map[string]string{
		"daemon":       "0.1.2.4",
		"controlplane": "0.1.2.3",
		"web":          "0.1.2.5",
		"desktop":      "0.1.2-2",
	} {
		manifest := testManifest()
		switch name {
		case "daemon":
			manifest.Version = version
		case "controlplane":
			manifest.ControlplaneVersion = version
		case "web":
			manifest.WebVersion = version
		case "desktop":
			manifest.DesktopVersion = version
		}
		if err := manifest.Validate(DefaultTargets); err != nil {
			t.Fatalf("%s version %q rejected: %v", name, version, err)
		}
	}
	bad := testManifest()
	bad.ControlplaneVersion = "0.1.2.x"
	if err := bad.Validate(DefaultTargets); err == nil {
		t.Fatal("malformed component version must be rejected")
	}
}

func TestInstallScriptIsSelfContained(t *testing.T) {
	script, err := InstallScript()
	if err != nil {
		t.Fatalf("read installer: %v", err)
	}
	text := string(script)
	if !strings.HasPrefix(text, "#!/bin/sh") {
		t.Fatal("installer must be a POSIX sh script")
	}
	for _, want := range []string{"set -eu", "umask 077", "trap cleanup", "/api/v1/install/manifest", "/api/v1/install/progress"} {
		if !strings.Contains(text, want) {
			t.Fatalf("installer missing %q", want)
		}
	}
	// The script must not reference any repository credential variable; credentials live only in the server process environment.
	for _, forbidden := range []string{"GITHUB_TOKEN", "github_token", "PODGENTS_ARTIFACT_GITHUB_TOKEN"} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("installer must not reference repository credentials (%q)", forbidden)
		}
	}
}

func mustJSON(t *testing.T, value any) []byte {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func itoa(value int) string { return strconv.Itoa(value) }
