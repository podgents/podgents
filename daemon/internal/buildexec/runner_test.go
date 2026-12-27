package buildexec

import (
	"context"
	"io"
	"runtime"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestConsumeStreamHandlesCRProgressAndBoundsSingleLineBuffer(t *testing.T) {
	// Progress updates delimited only by \r and mixed \r\n (including split across reads) must emit cleanly.
	var lines []string
	input := "10%\r20%\r30%\r\nline-two\r\nfinal"
	consumeStream(&chunkedReader{data: []byte(input), chunkSize: 5}, 64, func(line string) {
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

	// An unterminated stream exceeding maxLineBytes must flush bounded UTF-8 chunks without unbounded growth.
	huge := strings.Repeat("构建进度", 80) // 960 bytes, 3-byte UTF-8 runes
	var chunks []string
	consumeStream(strings.NewReader(huge), 64, func(line string) {
		chunks = append(chunks, line)
	})
	if len(chunks) < 10 {
		t.Fatalf("expected multiple bounded flushes, got %d", len(chunks))
	}
	var rebuilt strings.Builder
	for _, chunk := range chunks {
		if len(chunk) > 64 {
			t.Fatalf("chunk exceeded cap: len=%d", len(chunk))
		}
		if !utf8.ValidString(chunk) {
			t.Fatalf("chunk split a multibyte UTF-8 rune: %q", chunk)
		}
		rebuilt.WriteString(chunk)
	}
	if rebuilt.String() != huge {
		t.Fatalf("rebuilt content length=%d, want %d", rebuilt.Len(), len(huge))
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
