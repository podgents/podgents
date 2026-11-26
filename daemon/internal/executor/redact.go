package executor

import "regexp"

// Runtime log redaction.
//
// Logs are written to the control plane and shown to topic members who can see them;
// credentials embedded in tool input/output must not be persisted verbatim.
// Obvious credential fragments are replaced with placeholders at transcription time:
// better to lose some readable text than leave secrets in the logs.
// Rules stay in sync with the frontend render-layer fallback (web/src/lib/redact.ts);
// both must change together.
var redactRules = []struct {
	pattern     *regexp.Regexp
	replacement string
}{
	// AWS access key id
	{regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`), "[REDACTED AWS KEY]"},
	// AWS secret access key
	{regexp.MustCompile(`(?i)(?:aws_secret_access_key|secret_?access_?key)\s*[=:]\s*[A-Za-z0-9/+=]{40}`), "[REDACTED AWS SECRET]"},
	// PEM private key
	{regexp.MustCompile(`-----BEGIN[A-Z\s]*PRIVATE KEY-----[\s\S]*?-----END[A-Z\s]*PRIVATE KEY-----`), "[REDACTED PRIVATE KEY]"},
	// GitHub token (ghp_/gho_/…)
	{regexp.MustCompile(`\b(?:ghp|gho|ghu|ghs|ghr)_[A-Za-z0-9_]{36,255}\b`), "[REDACTED GITHUB TOKEN]"},
	// GitHub fine-grained PAT
	{regexp.MustCompile(`\bgithub_pat_[A-Za-z0-9_]{20,255}\b`), "[REDACTED GITHUB TOKEN]"},
	// Google API key
	{regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{35}\b`), "[REDACTED GOOGLE API KEY]"},
	// GitLab personal access token
	{regexp.MustCompile(`\bglpat-[A-Za-z0-9_-]{20,}\b`), "[REDACTED GITLAB TOKEN]"},
	// OpenAI / Anthropic style key
	{regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{20,}\b`), "[REDACTED API KEY]"},
	// Slack token
	{regexp.MustCompile(`\bxox[bporas]-[A-Za-z0-9-]{10,}\b`), "[REDACTED SLACK TOKEN]"},
	// JWT
	{regexp.MustCompile(`\bey[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\b`), "[REDACTED JWT]"},
	// Bearer token
	{regexp.MustCompile(`(?i)\bBearer\s+[A-Za-z0-9\-._~+/]+=*`), "Bearer [REDACTED]"},
	// Password in connection string
	{regexp.MustCompile(`(?i)(?:postgres|mysql|mongodb|redis|amqp)(?:ql)?://[^:\s]+:[^@\s]+@`), "[REDACTED CONNECTION STRING]@"},
	// Common secret-style environment variables
	{regexp.MustCompile(`(?i)(?:API_KEY|API_SECRET|SECRET_KEY|SECRET|ACCESS_TOKEN|AUTH_TOKEN|PRIVATE_KEY|DATABASE_URL|DB_PASSWORD|DB_URL|REDIS_URL|PASSWORD|TOKEN)\s*[=:]\s*\S+`), "[REDACTED CREDENTIAL]"},
}

// redactSecrets replaces obvious credential fragments in log text with placeholders. Returns text unchanged when nothing matches.
func redactSecrets(text string) string {
	out := text
	for _, rule := range redactRules {
		out = rule.pattern.ReplaceAllString(out, rule.replacement)
	}
	return out
}
