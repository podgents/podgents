package httpapi

import (
	"encoding/base64"
	"net/http"
	"strconv"
	"strings"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// Unified pagination increment.
//
// Contract:
//   - Requests accept `limit` (1–200) and an opaque `cursor`; invalid values return
//     `400 invalid_argument(reason=invalid_cursor|out_of_range)` instead of silently
//     restarting from the beginning.
//   - Responses keep their existing JSON shape (arrays stay arrays, `{items}` stays
//     an object) and only add the `X-PodGents-Has-More` and `X-PodGents-Next-Cursor`
//     headers (the latter only when more items remain). Collections that label
//     filters may also add `X-PodGents-Count-<name>` totals for the whole collection.
//   - Ordering and cursor semantics are server-defined; this is a window slice over
//     the server's stable internal order, and clients must not derive the next
//     position themselves.
//
// Explicit pagination: the window is only applied when the caller supplies `limit`
// or `cursor`; otherwise the existing "return the full set" behavior is kept and
// `X-PodGents-Has-More: false` is set explicitly. Truncating by default would
// disguise unseen data as missing data.
//
// This file covers identity/space/collaboration collections only; other collections
// add their own pagination on top of the same helper without changing the protocol.
const (
	pageDefaultLimit = 50
	pageMaxLimit     = 200

	// headerPageHasMore reports whether more items remain; always present (true/false).
	headerPageHasMore = "X-PodGents-Has-More"
	// headerPageNextCursor appears only when more items remain; pass it back as the next request's cursor.
	headerPageNextCursor = "X-PodGents-Next-Cursor"
	// headerCountPrefix prefixes per-collection totals (for example X-PodGents-Count-all),
	// measured before the requested filter and window are applied.
	headerCountPrefix = "X-PodGents-Count-"

	pageCursorPrefix = "v1:"

	// pageWindowMax matches each service layer's listWindowMax: at most 10000 items
	// per collection. One extra item is fetched to detect has-more, so the end of the
	// last page must stay below this limit; exceeding it returns 400 rather than
	// capping the window and silently dropping later items.
	pageWindowMax = 10000
)

// pageWindow is the pagination window for one list request. paged=false means the caller did not paginate explicitly.
type pageWindow struct {
	limit  int
	offset int
	paged  bool
}

// setCountHeaders publishes collection totals that stay stable across pages, so a list
// can label its filters without fetching every page.
func setCountHeaders(w http.ResponseWriter, counts map[string]int) {
	for name, total := range counts {
		w.Header().Set(headerCountPrefix+name, strconv.Itoa(total))
	}
}

// pageSlice computes the index range for this request from limit/cursor and sets the
// pagination headers. A false third return means an error response was already written,
// so the handler should return.
func (s *Server) pageSlice(w http.ResponseWriter, r *http.Request, total int) (start, end int, ok bool) {
	window, ok := s.pageWindow(w, r)
	if !ok {
		return 0, 0, false
	}
	if !window.paged {
		// Not explicitly paginated: return the full set and state that nothing is hidden.
		w.Header().Set(headerPageHasMore, "false")
		return 0, total, true
	}
	start, end, hasMore := window.bounds(total)
	if hasMore {
		w.Header().Set(headerPageHasMore, "true")
		w.Header().Set(headerPageNextCursor, encodePageCursor(end))
	} else {
		w.Header().Set(headerPageHasMore, "false")
	}
	return start, end, true
}

// pageCapped handles collections that already have a server-side item cap (builds,
// releases, changes, app versions, config versions, infrastructure operations). When
// not explicitly paginated, their default size is the existing cap (50), so has-more
// cannot be declared false as for fully returned collections: one extra item must be
// fetched to detect more and to produce a continuation cursor.
//
// fetch receives the count through one item past the window end; the service layer
// fetches that many (it only enforces technical limits and no longer clamps the
// caller's window back to the default 50).
func pageCapped[T any](s *Server, w http.ResponseWriter, r *http.Request, fetch func(limit int) ([]T, error)) ([]T, bool) {
	window, ok := s.pageWindow(w, r)
	if !ok {
		return nil, false
	}
	need := window.offset + window.limit + 1
	if need > pageWindowMax {
		s.fail(w, r, codeInvalidArgument, map[string]any{
			"field": "cursor", "reason": "window_exceeded", "max": pageWindowMax,
		})
		return nil, false
	}
	items, err := fetch(need)
	if err != nil {
		s.failErr(w, r, err)
		return nil, false
	}
	if window.offset >= len(items) {
		w.Header().Set(headerPageHasMore, "false")
		return []T{}, true
	}
	end := window.offset + window.limit
	if end > len(items) {
		end = len(items)
	}
	page := items[window.offset:end]
	if len(items) > end {
		w.Header().Set(headerPageHasMore, "true")
		w.Header().Set(headerPageNextCursor, encodePageCursor(end))
	} else {
		w.Header().Set(headerPageHasMore, "false")
	}
	return page, true
}

// pageWindow parses limit/cursor from the current request. A false second return means
// an error response was already written.
func (s *Server) pageWindow(w http.ResponseWriter, r *http.Request) (pageWindow, bool) {
	window := pageWindow{limit: pageDefaultLimit}
	query := r.URL.Query()
	rawLimit := strings.TrimSpace(query.Get("limit"))
	rawCursor := strings.TrimSpace(query.Get("cursor"))
	if rawLimit != "" {
		value, err := strconv.Atoi(rawLimit)
		if err != nil || value <= 0 || value > pageMaxLimit {
			s.fail(w, r, codeInvalidArgument, map[string]any{
				"field": "limit", "reason": "out_of_range", "max": pageMaxLimit,
			})
			return pageWindow{}, false
		}
		window.limit = value
		window.paged = true
	}
	if rawCursor != "" {
		offset, err := decodePageCursor(rawCursor)
		if err != nil {
			// No server internals: the caller should only echo back the previous cursor.
			s.fail(w, r, codeInvalidArgument, map[string]any{
				"field": "cursor", "reason": "invalid_cursor",
			})
			return pageWindow{}, false
		}
		window.offset = offset
		window.paged = true
	}
	return window, true
}

// bounds converts the window to [start,end) indexes; hasMore reports whether data
// follows. If offset exceeds the collection length it returns an empty page with
// hasMore=false so the caller stops.
func (p pageWindow) bounds(total int) (start, end int, hasMore bool) {
	if p.offset >= total {
		return total, total, false
	}
	start = p.offset
	end = start + p.limit
	if end > total {
		end = total
	}
	return start, end, end < total
}

// encodePageCursor encodes a server offset as an opaque cursor. Clients must not parse
// or construct it; the format is an implementation detail.
func encodePageCursor(offset int) string {
	if offset < 0 {
		offset = 0
	}
	return base64.RawURLEncoding.EncodeToString([]byte(pageCursorPrefix + strconv.Itoa(offset)))
}

// decodePageCursor parses a cursor; invalid input yields invalid_argument(reason=invalid_cursor).
func decodePageCursor(raw string) (int, error) {
	decoded, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return 0, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "invalid_cursor"})
	}
	text := string(decoded)
	if !strings.HasPrefix(text, pageCursorPrefix) {
		return 0, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "invalid_cursor"})
	}
	offset, err := strconv.Atoi(strings.TrimPrefix(text, pageCursorPrefix))
	if err != nil || offset < 0 {
		return 0, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "invalid_cursor"})
	}
	return offset, nil
}
