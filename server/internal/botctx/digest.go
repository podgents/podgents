package botctx

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"time"
)

// TodoDigestItem is the canonical projection of an open todo used for change detection.
type TodoDigestItem struct {
	ID         string
	Title      string
	Note       string
	DueAt      *time.Time
	FollowUpAt *time.Time
}

// EstimateTokens returns a fast conservative rune-based token estimate.
func EstimateTokens(text string) int64 {
	runes := len([]rune(text))
	if runes == 0 {
		return 0
	}
	return int64((runes + 2) / 3)
}

// HashMemory computes a stable content digest for MEMORY.md.
func HashMemory(content string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(content)))
	return hex.EncodeToString(sum[:12])
}

// HashTodos computes a stable content digest for the current open todo snapshot.
func HashTodos(items []TodoDigestItem, totalOpen int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "total=%d\n", totalOpen)
	for _, item := range items {
		b.WriteString(item.ID)
		b.WriteByte('|')
		b.WriteString(strings.TrimSpace(item.Title))
		b.WriteByte('|')
		b.WriteString(strings.TrimSpace(item.Note))
		b.WriteByte('|')
		if item.DueAt != nil {
			b.WriteString(item.DueAt.UTC().Format(time.RFC3339))
		}
		b.WriteByte('|')
		if item.FollowUpAt != nil {
			b.WriteString(item.FollowUpAt.UTC().Format(time.RFC3339))
		}
		b.WriteByte('\n')
	}
	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:12])
}
