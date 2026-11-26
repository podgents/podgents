package app

import (
	"testing"
)

func TestDiffConfigsInitialAndChanged(t *testing.T) {
	initial := &ConfigView{
		AppVersionID: "v1", ImageDigest: "sha256:one",
		ServicePort: 8080, Replicas: 1,
		Env:        map[string]string{"LOG_LEVEL": "debug", "SHARED": "dev"},
		Secrets:    []SecretRef{{Key: "TOKEN", SecretID: "s1", SecretVersion: 1}},
		ClusterIDs: []string{"c1"},
	}
	change, diff := DiffConfigs(nil, initial)
	if !change.Initial || !diff.Initial {
		t.Fatal("first version must be marked initial")
	}
	if len(change.Env.Added) != 2 || len(diff.Env.Added) != 2 {
		t.Fatalf("initial env diff = %+v / %+v", change.Env, diff.Env)
	}
	if len(change.Secrets.Added) != 1 || len(diff.Secrets.Added) != 1 {
		t.Fatalf("initial secret diff = %+v / %+v", change.Secrets, diff.Secrets)
	}
	if len(change.Scope.Added) != 1 {
		t.Fatalf("initial scope diff = %+v", change.Scope)
	}

	next := &ConfigView{
		AppVersionID: "v2", ImageDigest: "sha256:two",
		ServicePort: 9090, Replicas: 2,
		Env:        map[string]string{"LOG_LEVEL": "info", "NEW_FLAG": "1"},
		Secrets:    []SecretRef{{Key: "TOKEN", SecretID: "s2", SecretVersion: 1}},
		ClusterIDs: []string{"c2"},
	}
	change, diff = DiffConfigs(initial, next)
	if change.Initial || diff.Initial {
		t.Fatal("a changed version is not initial")
	}
	if !change.Image || diff.Image == nil {
		t.Fatal("image change must be reported")
	}
	if len(change.Runtime) != 2 {
		t.Fatalf("runtime changes = %v, want service_port and replicas", change.Runtime)
	}
	if len(change.Env.Added) != 1 || change.Env.Added[0] != "NEW_FLAG" {
		t.Fatalf("env additions = %v", change.Env.Added)
	}
	if len(change.Env.Changed) != 1 || change.Env.Changed[0] != "LOG_LEVEL" {
		t.Fatalf("env changes = %v", change.Env.Changed)
	}
	if len(change.Env.Removed) != 1 || change.Env.Removed[0] != "SHARED" {
		t.Fatalf("env removals = %v", change.Env.Removed)
	}
	if len(change.Secrets.Changed) != 1 || diff.Secrets.Changed[0].FromVersion != 1 || diff.Secrets.Changed[0].ToVersion != 1 {
		t.Fatalf("secret rotation = %+v / %+v", change.Secrets, diff.Secrets)
	}
	if len(change.Scope.Added) != 1 || len(change.Scope.Removed) != 1 {
		t.Fatalf("scope changes = %+v", change.Scope)
	}
	if configChangeEmpty(change) {
		t.Fatal("changed config must not be empty")
	}
}

func TestDiffConfigsEmpty(t *testing.T) {
	config := &ConfigView{AppVersionID: "v1", ServicePort: 8080, Replicas: 1,
		Env: map[string]string{"A": "1"}, ClusterIDs: []string{"c1"}}
	change, _ := DiffConfigs(config, config)
	if !configChangeEmpty(change) {
		t.Fatalf("identical configs must produce an empty change, got %+v", change)
	}
}

func TestNormalizeSyncSections(t *testing.T) {
	sections, err := normalizeSyncSections(nil)
	if err != nil {
		t.Fatal(err)
	}
	if !sections["runtime"] || !sections["env"] || sections["secrets"] || sections["image"] {
		t.Fatalf("default sections = %v", sections)
	}
	if _, err := normalizeSyncSections([]string{"unknown"}); err == nil {
		t.Fatal("unknown section must be rejected")
	}
}
