package executor

import (
	"strings"
	"testing"
)

// TestRedactSecretsRemovesCredentials verifies credentials are not stored verbatim in transcript logs:
// the most common key types in tool input/output must be replaced; plain text is unaffected.
func TestRedactSecretsRemovesCredentials(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"bearer", "curl -H 'Authorization: Bearer sk-abc1234567890abcdefghij' x", "[REDACTED API KEY]"},
		{"openai", "OPENAI_API_KEY=sk-proj-abcdefghijklmnopqrstuvwx", "REDACTED CREDENTIAL"},
		{"github", "token ghp_0123456789abcdefghijklmnopqrstuvwxyzAB", "[REDACTED GITHUB TOKEN]"},
		{"aws", "AKIAIOSFODNN7EXAMPLE", "[REDACTED AWS KEY]"},
		{"slack", "xoxb-1234567890-abcdefghij", "[REDACTED SLACK TOKEN]"},
		{"gitlab", "glpat-abcdefghij0123456789", "[REDACTED GITLAB TOKEN]"},
		{"connection", "postgres://user:hunter2@db.internal:5432/app", "[REDACTED CONNECTION STRING]@"},
		{"env", "DB_PASSWORD=s3cretvalue", "[REDACTED CREDENTIAL]"},
		{"jwt", "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.dozjgNryP4J3jVmNHl0w5N_XgL0n3I9PlFUP0THsR8U", "[REDACTED JWT]"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := redactSecrets(tc.in)
			if !strings.Contains(got, tc.want) {
				t.Fatalf("redactSecrets(%q) = %q, want it to contain %q", tc.in, got, tc.want)
			}
			if strings.Contains(got, "hunter2") || strings.Contains(got, "ghp_0123456789") ||
				strings.Contains(got, "AKIAIOSFODNN7") || strings.Contains(got, "s3cretvalue") {
				t.Fatalf("credential survived redaction: %q", got)
			}
		})
	}
}

// TestRedactSecretsKeepsPlainText verifies ordinary logs are not damaged: redaction must not remove readable content.
func TestRedactSecretsKeepsPlainText(t *testing.T) {
	plain := "→ Bash: go test ./...\n  ok  github.com/podgents/podgents/server 0.42s"
	if got := redactSecrets(plain); got != plain {
		t.Fatalf("plain text changed: %q", got)
	}
}

