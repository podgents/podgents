package buildexec

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"runtime"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestConsumeStreamHandlesCRProgressAndBoundsSingleLineBuffer(t *testing.T) {
	// Progress updates delimited only by \r and mixed \r\n (including split across reads) must emit cleanly.
	var raw bytes.Buffer
	var lines []string
	input := "10%\r20%\r30%\r\nline-two\r\nfinal"
	consumeStream(&chunkedReader{data: []byte(input), chunkSize: 5}, &raw, nil, maxCapturedOutputBytes, 64, nil, func(line string) {
		lines = append(lines, line)
	})
	want := []string{"10%", "20%", "30%", "line-two", "final"}
	if len(lines) != len(want) {
		t.Fatalf("lines = %q, want %q", lines, want)
	}
	for i := range want {
		if lines[i] != want[i] {
			t.Fatalf("line[%d] = %q, want %q", i, lines[i], want[i])
		}
	}
	if raw.String() != input {
		t.Fatalf("raw captured output = %q, want %q", raw.String(), input)
	}
}

func TestConsumeStreamPreservesUTF8JSONAndRedactsSecretsAcross64KiBBoundary(t *testing.T) {
	const limit = maxLineBufferBytes

	// 1. Secret straddling the exact 64 KiB boundary must be redacted with zero fragments leaked.
	secret := "ghp_SuperSecretTokenAcrossBoundary_987654321"
	prefix := strings.Repeat("a", limit-10)
	suffix := strings.Repeat("b", 2048)
	secretInput := prefix + secret + suffix
	var rawSecret bytes.Buffer
	var secretChunks []string
	consumeStream(&chunkedReader{data: []byte(secretInput), chunkSize: 1024}, &rawSecret, nil, maxCapturedOutputBytes, limit, []string{secret}, func(line string) {
		secretChunks = append(secretChunks, line)
	})
	combined := strings.Join(secretChunks, "")
	if strings.Contains(combined, "SuperSecret") || strings.Contains(combined, "AcrossBoundary") || strings.Contains(combined, secret) {
		t.Fatalf("secret fragment leaked across 64 KiB chunk boundary")
	}
	if !strings.Contains(combined, "***") {
		t.Fatalf("expected redacted marker *** in streamed log chunks")
	}

	// 2. Multibyte Chinese text split right at the 64 KiB read/flush boundary must keep valid UTF-8.
	// Place one ASCII byte first so 3-byte runes straddle exact 1024-byte and 65536-byte boundaries.
	chinese := "x" + strings.Repeat("中文日志边界测试", 3000) // > 72 KiB
	var rawChinese bytes.Buffer
	var chineseChunks []string
	consumeStream(&chunkedReader{data: []byte(chinese), chunkSize: 1024}, &rawChinese, nil, maxCapturedOutputBytes, limit, nil, func(line string) {
		chineseChunks = append(chineseChunks, line)
	})
	if len(chineseChunks) < 2 {
		t.Fatalf("expected multiple chunks for >64 KiB line, got %d", len(chineseChunks))
	}
	var rebuilt strings.Builder
	for i, chunk := range chineseChunks {
		if len(chunk) > limit {
			t.Fatalf("chunk[%d] exceeded cap: len=%d", i, len(chunk))
		}
		if !utf8.ValidString(chunk) {
			t.Fatalf("chunk[%d] split a multibyte UTF-8 rune", i)
		}
		rebuilt.WriteString(chunk)
	}
	if rebuilt.String() != chinese {
		t.Fatalf("rebuilt chinese length=%d, want %d", rebuilt.Len(), len(chinese))
	}
	if rawChinese.String() != chinese {
		t.Fatalf("raw captured chinese differed from original")
	}

	// 3. Single-line JSON > 64 KiB must stay valid single-line JSON in captured raw output (no synthetic \n).
	longJSON := `{"payload":"` + strings.Repeat("j", limit+4096) + `"}`
	var rawJSON bytes.Buffer
	consumeStream(&chunkedReader{data: []byte(longJSON), chunkSize: 1024}, &rawJSON, nil, maxCapturedOutputBytes, limit, nil, func(string) {})
	if rawJSON.String() != longJSON {
		t.Fatalf("raw JSON was altered (len=%d, want %d, hasNewline=%v)", rawJSON.Len(), len(longJSON), strings.Contains(rawJSON.String(), "\n"))
	}
	var decoded map[string]string
	if err := json.Unmarshal(rawJSON.Bytes(), &decoded); err != nil {
		t.Fatalf("raw single-line JSON corrupted across 64 KiB boundary: %v", err)
	}
}

func TestExecRunnerTerminatesGrandchildProcessGroupOnTimeout(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell grandchild test requires Unix")
	}
	runner := execRunner{}
	start := time.Now()
	_, err := runner.Run(context.Background(), Command{
		Name:    "sh",
		Args:    []string{"-c", "sleep 30 & echo spawned; wait"},
		Timeout: 250 * time.Millisecond,
	}, nil)
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("expected timeout error")
	}
	if elapsed > 3*time.Second {
		t.Fatalf("execRunner hung waiting on grandchild pipe: elapsed=%s", elapsed)
	}
}

func TestBuilderRunRedactsSecretStraddlingOneMiBCapOnNonZeroExit(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell test requires Unix")
	}
	secret := "reg_secret_token_crossing_1mib_cap_XYZ9"
	// Place the secret so its final byte lands right past the 1 MiB raw capture boundary.
	padLen := maxCapturedOutputBytes - len(secret) + 1
	payloadFile := t.TempDir() + "/stderr.bin"
	payload := append([]byte(strings.Repeat("a", padLen)), []byte(secret+"\n")...)
	if err := (osFS{}).WriteFile(payloadFile, payload, 0o600); err != nil {
		t.Fatalf("write payload: %v", err)
	}

	b := newTestBuilder(t, execRunner{}, osFS{})
	client := &fakeClient{}
	report := &reporter{client: client, buildID: "b-1mib", stage: "building", secrets: []string{secret}}
	_, failure := b.run(context.Background(), "building", report, Command{
		Name: "sh",
		Args: []string{"-c", `cat "` + payloadFile + `" >&2; exit 1`},
	}, report.redact)
	if failure == nil {
		t.Fatal("expected non-zero command failure")
	}
	if strings.Contains(failure.Message, "reg_secret_token") || strings.Contains(failure.Message, "crossing_1mib") || strings.Contains(failure.Message, secret) {
		t.Fatalf("secret spanning 1 MiB cap leaked into failure message: %q", failure.Message)
	}
	if !strings.Contains(failure.Message, "***") {
		t.Fatalf("expected redacted marker *** in failure message, got %q", failure.Message)
	}
}

type chunkedReader struct {
	data      []byte
	offset    int
	chunkSize int
}

func (r *chunkedReader) Read(p []byte) (int, error) {
	if r.offset >= len(r.data) {
		return 0, io.EOF
	}
	n := r.chunkSize
	if n > len(p) {
		n = len(p)
	}
	if remaining := len(r.data) - r.offset; n > remaining {
		n = remaining
	}
	copy(p, r.data[r.offset:r.offset+n])
	r.offset += n
	return n, nil
}
