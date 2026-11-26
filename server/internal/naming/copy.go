// Package naming derives display names for copied records.
package naming

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// Copy returns the first free "<base> (n)" name, truncating the base so the result fits max runes.
// exists reports whether a candidate is already taken; comparison is the caller's responsibility.
func Copy(base string, max int, exists func(string) bool) (string, bool) {
	for index := 1; index <= 999; index++ {
		suffix := fmt.Sprintf(" (%d)", index)
		limit := max - utf8.RuneCountInString(suffix)
		if limit < 1 {
			return "", false
		}
		runes := []rune(strings.TrimSpace(base))
		if len(runes) > limit {
			runes = runes[:limit]
		}
		candidate := strings.TrimSpace(string(runes)) + suffix
		if !exists(candidate) {
			return candidate, true
		}
	}
	return "", false
}
