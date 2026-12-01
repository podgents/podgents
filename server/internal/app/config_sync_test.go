package app

import "testing"

func syncFixture() (ConfigView, ConfigView) {
	source := ConfigView{
		ServicePort: 9090,
		Components: []ComponentConfig{{
			Name: "postgres", ImageRef: "postgres:16", ServicePort: 5432,
			Secrets: []SecretRef{{Key: "POSTGRES_PASSWORD", SecretID: "src-secret", SecretVersion: 2}},
		}},
	}
	previous := ConfigView{
		ServicePort: 8080,
		Components: []ComponentConfig{{
			Name: "postgres", ImageRef: "postgres:15", ServicePort: 5432,
			Secrets: []SecretRef{{Key: "POSTGRES_PASSWORD", SecretID: "old-secret", SecretVersion: 1}},
		}},
	}
	return source, previous
}

func TestBuildSyncCandidateSecretsSectionCopiesComponentSecrets(t *testing.T) {
	source, previous := syncFixture()
	candidate, err := buildSyncCandidate(App{ID: "app"}, source, &previous, []string{"c1"}, map[string]bool{"secrets": true})
	if err != nil {
		t.Fatalf("buildSyncCandidate: %v", err)
	}
	if len(candidate.Components) != 1 {
		t.Fatalf("components = %+v", candidate.Components)
	}
	if candidate.Components[0].ImageRef != "postgres:15" {
		t.Fatalf("secrets-only sync must keep target runtime fields, got %+v", candidate.Components[0])
	}
	if got := candidate.Components[0].Secrets; len(got) != 1 || got[0].SecretID != "src-secret" || got[0].SecretVersion != 2 {
		t.Fatalf("component secrets = %+v, want source secret", got)
	}
	if got := previous.Components[0].Secrets[0].SecretID; got != "old-secret" {
		t.Fatalf("previous config was mutated: %s", got)
	}
}

func TestBuildSyncCandidateRuntimeSectionKeepsTargetComponentSecrets(t *testing.T) {
	source, previous := syncFixture()
	candidate, err := buildSyncCandidate(App{ID: "app"}, source, &previous, []string{"c1"}, map[string]bool{"runtime": true})
	if err != nil {
		t.Fatalf("buildSyncCandidate: %v", err)
	}
	if candidate.Components[0].ImageRef != "postgres:16" {
		t.Fatalf("runtime sync must follow source image, got %+v", candidate.Components[0])
	}
	if got := candidate.Components[0].Secrets; len(got) != 1 || got[0].SecretID != "old-secret" {
		t.Fatalf("component secrets = %+v, want target secret", got)
	}
}

func TestBuildSyncCandidateRuntimeAndSecretsFollowSource(t *testing.T) {
	source, previous := syncFixture()
	candidate, err := buildSyncCandidate(App{ID: "app"}, source, &previous, []string{"c1"},
		map[string]bool{"runtime": true, "secrets": true})
	if err != nil {
		t.Fatalf("buildSyncCandidate: %v", err)
	}
	if candidate.Components[0].ImageRef != "postgres:16" {
		t.Fatalf("runtime sync must follow source image, got %+v", candidate.Components[0])
	}
	if got := candidate.Components[0].Secrets; len(got) != 1 || got[0].SecretID != "src-secret" {
		t.Fatalf("component secrets = %+v, want source secret", got)
	}
}
