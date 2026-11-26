package monitoring

import (
	"strings"
	"testing"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

func TestRenderAndValidateFormConfigs(t *testing.T) {
	tomlText, err := ValidateConfig("prometheus", "form", 15, map[string]string{"env": "prod"}, map[string]any{
		"urls":          []string{"http://127.0.0.1:9090/metrics"},
		"url_label_key": "instance",
	}, "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(tomlText, "[[instances]]") || !strings.Contains(tomlText, "http://127.0.0.1:9090/metrics") || !strings.Contains(tomlText, `"env" = "prod"`) {
		t.Fatalf("unexpected rendered TOML:\n%s", tomlText)
	}

	if _, err := ValidateConfig("prometheus", "form", 15, nil, map[string]any{}, ""); err == nil {
		t.Fatal("expected error for missing required urls field")
	}

	raw, err := ValidateConfig("http_response", "raw", 20, nil, nil, "interval = 20\n[[instances]]\ntargets = [\"https://example.com\"]\n")
	if err != nil || !strings.Contains(raw, "https://example.com") {
		t.Fatalf("raw TOML failed: %v %s", err, raw)
	}

	if _, err := ValidateConfig("http_response", "raw", 20, nil, nil, "relabel_configs = []\n"); err == nil {
		t.Fatal("expected forbidden directive rejection")
	}
}

func TestSecretMaskingAndRedaction(t *testing.T) {
	form := map[string]any{
		"address":  "127.0.0.1:6379",
		"password": "s3cr3t-value",
	}
	if !FormContainsSecrets("redis", form) {
		t.Fatal("expected FormContainsSecrets to detect redis password")
	}
	masked := MaskFormValues("redis", form)
	if masked["password"] != SecretMask {
		t.Fatalf("masked password = %v, want %q", masked["password"], SecretMask)
	}
	if masked["address"] != "127.0.0.1:6379" {
		t.Fatalf("non-secret field altered: %v", masked["address"])
	}

	rawTOML := "interval = 15\n[[instances]]\naddress = \"127.0.0.1:6379\"\npassword = \"s3cr3t-value\"\n"
	if !TOMLContainsSecrets("redis", rawTOML) {
		t.Fatal("expected TOMLContainsSecrets to detect password assignment")
	}
	redacted := RedactTOML("redis", rawTOML)
	if strings.Contains(redacted, "s3cr3t-value") || !strings.Contains(redacted, SecretMask) {
		t.Fatalf("unexpected redacted TOML:\n%s", redacted)
	}

	// Modifying non-secret lines while keeping masked password restores the original secret.
	edited := strings.Replace(redacted, "interval = 15", "interval = 45", 1)
	restored, err := RestoreMaskedTOMLSecrets("redis", edited, rawTOML)
	if err != nil {
		t.Fatalf("RestoreMaskedTOMLSecrets failed: %v", err)
	}
	if !strings.Contains(restored, "interval = 45") || !strings.Contains(restored, `password = "s3cr3t-value"`) || strings.Contains(restored, SecretMask) {
		t.Fatalf("unexpected restored TOML:\n%s", restored)
	}

	// Unmatched mask placeholder must be rejected rather than stored as a real secret.
	if _, err := RestoreMaskedTOMLSecrets("redis", edited+"\ntoken = \""+SecretMask+"\"\n", rawTOML); err == nil {
		t.Fatal("expected error for unresolved secret mask placeholder")
	}
}

func TestShouldDispatchToMachineScopes(t *testing.T) {
	online := []string{"m-1", "m-2"}

	// Cluster host plugin must not dispatch to machines outside the cluster (including empty cluster membership).
	clusterHost := v1.CollectorPluginConfig{ID: "cfg-cluster-host", ScopeKind: "cluster", ScopeID: "c-1", Plugin: "processes"}
	if shouldDispatchToMachine(clusterHost, "m-2", online, map[string]bool{}, map[string]bool{"c-1": true}, map[string]map[string]bool{"c-1": {"m-1": true}}) {
		t.Fatal("cluster host plugin must not dispatch to machine outside cluster")
	}
	if !shouldDispatchToMachine(clusterHost, "m-1", online, map[string]bool{"c-1": true}, map[string]bool{"c-1": true}, map[string]map[string]bool{"c-1": {"m-1": true}}) {
		t.Fatal("cluster host plugin must dispatch to cluster member machine")
	}

	// Cluster remote probe with registered nodes picks only cluster online machines.
	clusterProbe := v1.CollectorPluginConfig{ID: "cfg-cluster-probe", ScopeKind: "cluster", ScopeID: "c-1", Plugin: "http_response"}
	if shouldDispatchToMachine(clusterProbe, "m-2", online, map[string]bool{}, map[string]bool{"c-1": true}, map[string]map[string]bool{"c-1": {"m-1": true}}) {
		t.Fatal("cluster probe must not dispatch to non-cluster machine when cluster has registered nodes")
	}
	if !shouldDispatchToMachine(clusterProbe, "m-1", online, map[string]bool{"c-1": true}, map[string]bool{"c-1": true}, map[string]map[string]bool{"c-1": {"m-1": true}}) {
		t.Fatal("cluster probe must dispatch to online cluster node")
	}

	// Adopted cluster without registered daemon nodes falls back to exactly one workspace machine.
	adoptedCount := 0
	for _, mid := range online {
		if shouldDispatchToMachine(clusterProbe, mid, online, map[string]bool{}, map[string]bool{}, map[string]map[string]bool{}) {
			adoptedCount++
		}
	}
	if adoptedCount != 1 {
		t.Fatalf("adopted cluster probe dispatched to %d machines, want 1", adoptedCount)
	}

	// Workspace host plugin dispatches to all online machines; workspace remote probe dispatches to exactly 1.
	wsHost := v1.CollectorPluginConfig{ID: "cfg-ws-host", ScopeKind: "workspace", Plugin: "processes"}
	for _, mid := range online {
		if !shouldDispatchToMachine(wsHost, mid, online, nil, nil, nil) {
			t.Fatalf("workspace host plugin missed machine %s", mid)
		}
	}
	wsProbe := v1.CollectorPluginConfig{ID: "cfg-ws-probe", ScopeKind: "workspace", Plugin: "prometheus"}
	probeCount := 0
	for _, mid := range online {
		if shouldDispatchToMachine(wsProbe, mid, online, nil, nil, nil) {
			probeCount++
		}
	}
	if probeCount != 1 {
		t.Fatalf("workspace remote probe dispatched to %d machines, want 1", probeCount)
	}
}

func TestParseKubeQuantities(t *testing.T) {
	if got := parseKubeCPUMillicores("250m"); got != 250 {
		t.Fatalf("250m = %v", got)
	}
	if got := parseKubeCPUMillicores("500000000n"); got != 500 {
		t.Fatalf("500000000n = %v", got)
	}
	if got := parseKubeMemoryBytes("128Mi"); got != 128*1024*1024 {
		t.Fatalf("128Mi = %v", got)
	}
}

func TestCollectorRecordAppRestarts15m(t *testing.T) {
	c := &Collector{}
	base := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	targetKey := "ws1/c1/ns/app1"
	prefix := targetKey + "/"

	// Initial observation of pods with existing restarts must not produce a spike.
	if got := c.recordAppRestarts15m(targetKey, prefix, map[string]int{
		prefix + "pod-a/web": 4,
		prefix + "pod-b/web": 1,
	}, base); got != 0 {
		t.Fatalf("initial restarts15m = %d, want 0", got)
	}

	// Replacing pod-a with a fresh pod-c lowers total restarts without counting as a reset spike.
	if got := c.recordAppRestarts15m(targetKey, prefix, map[string]int{
		prefix + "pod-b/web": 1,
		prefix + "pod-c/web": 0,
	}, base.Add(time.Minute)); got != 0 {
		t.Fatalf("pod replacement restarts15m = %d, want 0", got)
	}

	// Actual container restarts increment the 15m counter.
	if got := c.recordAppRestarts15m(targetKey, prefix, map[string]int{
		prefix + "pod-b/web": 1,
		prefix + "pod-c/web": 3,
	}, base.Add(2*time.Minute)); got != 3 {
		t.Fatalf("restarts15m after crash = %d, want 3", got)
	}

	// Window expires after 15 minutes without new restarts.
	if got := c.recordAppRestarts15m(targetKey, prefix, map[string]int{
		prefix + "pod-b/web": 1,
		prefix + "pod-c/web": 3,
	}, base.Add(18*time.Minute)); got != 0 {
		t.Fatalf("restarts15m after window expiry = %d, want 0", got)
	}
}

func TestCollectorPruneRestartState(t *testing.T) {
	c := &Collector{}
	base := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	keptKey := "ws1/c1/ns/app1"
	deletedKey := "ws1/c1/ns/app2"
	otherWorkspaceKey := "ws2/c1/ns/app3"
	for _, key := range []string{keptKey, deletedKey, otherWorkspaceKey} {
		c.recordAppRestarts15m(key, key+"/", map[string]int{key + "/pod-a/web": 1}, base)
		c.recordAppRestarts15m(key, key+"/", map[string]int{key + "/pod-a/web": 2}, base.Add(time.Minute))
	}

	// A pass that no longer sees app2 must drop its restart bookkeeping.
	c.pruneRestartState(map[string]bool{keptKey: true})

	if _, ok := c.appRestartEvents[deletedKey]; ok {
		t.Fatalf("deleted app restart window must be dropped, got %+v", c.appRestartEvents)
	}
	for containerKey := range c.containerRestarts {
		if strings.HasPrefix(containerKey, deletedKey+"/") {
			t.Fatalf("deleted app container state must be dropped, got %q", containerKey)
		}
	}
	if _, ok := c.appRestartEvents[keptKey]; !ok {
		t.Fatal("observed app restart window must be kept")
	}
	if _, ok := c.appRestartEvents[otherWorkspaceKey]; !ok {
		t.Fatal("workspaces not collected in this pass must be kept")
	}
}
