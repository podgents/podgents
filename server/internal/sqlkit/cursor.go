package sqlkit

import (
	"encoding/base64"
	"errors"
	"strings"
	"time"
)

// ErrInvalidCursor indicates that an opaque pagination cursor failed decoding or validation.
var ErrInvalidCursor = errors.New("invalid cursor")

// ClampLimit normalizes a page limit into [1, maxLimit], falling back to defaultLimit when limit <= 0.
func ClampLimit(limit, defaultLimit, maxLimit int) int {
	if limit <= 0 {
		limit = defaultLimit
	}
	if maxLimit > 0 && limit > maxLimit {
		limit = maxLimit
	}
	return limit
}

// TrimPage trims a limit+1 lookahead query result to at most limit items and reports whether more rows exist.
func TrimPage[T any](items []T, limit int) ([]T, bool) {
	if limit > 0 && len(items) > limit {
		return items[:limit], true
	}
	return items, false
}

// EncodeTimeIDCursor encodes a (timestamp, id) keyset pagination cursor as base64url("RFC3339Nano|id").
func EncodeTimeIDCursor(ts time.Time, id string) string {
	var buf [96]byte
	b := ts.UTC().AppendFormat(buf[:0], time.RFC3339Nano)
	b = append(b, '|')
	b = append(b, id...)
	return base64.RawURLEncoding.EncodeToString(b)
}

// DecodeTimeIDCursor decodes a (timestamp, id) keyset cursor encoded by EncodeTimeIDCursor.
func DecodeTimeIDCursor(cursor string) (time.Time, string, error) {
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return time.Time{}, "", ErrInvalidCursor
	}
	s := string(raw)
	sep := strings.IndexByte(s, '|')
	if sep <= 0 || sep == len(s)-1 {
		return time.Time{}, "", ErrInvalidCursor
	}
	ts, err := time.Parse(time.RFC3339Nano, s[:sep])
	if err != nil {
		return time.Time{}, "", ErrInvalidCursor
	}
	return ts, s[sep+1:], nil
}

// EncodePinnedTimeIDCursor encodes a (pinned, timestamp, id) keyset cursor as base64url("p|RFC3339Nano|id" or "u|RFC3339Nano|id").
func EncodePinnedTimeIDCursor(pinned bool, ts time.Time, id string) string {
	var buf [98]byte
	flag := byte('u')
	if pinned {
		flag = 'p'
	}
	b := append(buf[:0], flag, '|')
	b = ts.UTC().AppendFormat(b, time.RFC3339Nano)
	b = append(b, '|')
	b = append(b, id...)
	return base64.RawURLEncoding.EncodeToString(b)
}

// DecodePinnedTimeIDCursor decodes a pinned keyset cursor and also accepts legacy 2-part "RFC3339Nano|id" cursors as unpinned.
func DecodePinnedTimeIDCursor(cursor string) (bool, time.Time, string, error) {
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return false, time.Time{}, "", ErrInvalidCursor
	}
	s := string(raw)
	first := strings.IndexByte(s, '|')
	if first <= 0 {
		return false, time.Time{}, "", ErrInvalidCursor
	}
	rest := s[first+1:]
	second := strings.IndexByte(rest, '|')
	if second < 0 {
		ts, err := time.Parse(time.RFC3339Nano, s[:first])
		if err != nil || rest == "" {
			return false, time.Time{}, "", ErrInvalidCursor
		}
		return false, ts, rest, nil
	}
	var pinned bool
	switch s[:first] {
	case "p":
		pinned = true
	case "u":
		pinned = false
	default:
		return false, time.Time{}, "", ErrInvalidCursor
	}
	tsStr := rest[:second]
	id := rest[second+1:]
	if id == "" {
		return false, time.Time{}, "", ErrInvalidCursor
	}
	ts, err := time.Parse(time.RFC3339Nano, tsStr)
	if err != nil {
		return false, time.Time{}, "", ErrInvalidCursor
	}
	return pinned, ts, id, nil
}
