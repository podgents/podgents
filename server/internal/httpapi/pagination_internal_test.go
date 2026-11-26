package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// Internal unit tests for the shared pagination helpers in package httpapi.
// They cover cursor encoding/decoding, window bounds, and response header contracts.
// Collection-level behavior with real headers and data is covered by integration tests.

func TestPageCursorRoundTrip(t *testing.T) {
	for _, offset := range []int{0, 1, 50, 199, 100000} {
		decoded, err := decodePageCursor(encodePageCursor(offset))
		if err != nil || decoded != offset {
			t.Fatalf("offset %d: decoded=%d err=%v", offset, decoded, err)
		}
	}
	// Invalid cursors must fail closed rather than silently restart from the beginning.
	for _, raw := range []string{"bogus", "", "djE6", "djI6MQ", "djE6LTE"} {
		if _, err := decodePageCursor(raw); err == nil {
			t.Fatalf("cursor %q must be rejected", raw)
		}
	}
}

func TestPageWindowBounds(t *testing.T) {
	cases := []struct {
		name          string
		window        pageWindow
		total         int
		start, end    int
		expectHasMore bool
	}{
		{"first page", pageWindow{limit: 2, paged: true}, 5, 0, 2, true},
		{"middle page", pageWindow{limit: 2, offset: 2, paged: true}, 5, 2, 4, true},
		{"last page", pageWindow{limit: 2, offset: 4, paged: true}, 5, 4, 5, false},
		{"exact fit", pageWindow{limit: 5, offset: 0, paged: true}, 5, 0, 5, false},
		{"beyond end", pageWindow{limit: 2, offset: 9, paged: true}, 5, 5, 5, false},
		{"empty set", pageWindow{limit: 50, offset: 0, paged: true}, 0, 0, 0, false},
	}
	for _, testCase := range cases {
		start, end, hasMore := testCase.window.bounds(testCase.total)
		if start != testCase.start || end != testCase.end || hasMore != testCase.expectHasMore {
			t.Fatalf("%s: got (%d,%d,%v) want (%d,%d,%v)", testCase.name,
				start, end, hasMore, testCase.start, testCase.end, testCase.expectHasMore)
		}
	}
}

func TestPageSliceHeadersAndErrors(t *testing.T) {
	server := &Server{}

	// Unpaged request: return the full collection and explicitly declare there is no more data.
	request := httptest.NewRequest(http.MethodGet, "/api/v1/workspaces/x/members", nil)
	recorder := httptest.NewRecorder()
	start, end, ok := server.pageSlice(recorder, request, 7)
	if !ok || start != 0 || end != 7 {
		t.Fatalf("unpaged slice = (%d,%d,%v)", start, end, ok)
	}
	if recorder.Header().Get(headerPageHasMore) != "false" {
		t.Fatalf("unpaged has-more = %q", recorder.Header().Get(headerPageHasMore))
	}
	if recorder.Header().Get(headerPageNextCursor) != "" {
		t.Fatal("unpaged response must not carry a next cursor")
	}

	// Explicit limit: set has-more and return a cursor for the next page.
	request = httptest.NewRequest(http.MethodGet, "/api/v1/workspaces/x/members?limit=2", nil)
	recorder = httptest.NewRecorder()
	start, end, ok = server.pageSlice(recorder, request, 5)
	if !ok || start != 0 || end != 2 {
		t.Fatalf("paged slice = (%d,%d,%v)", start, end, ok)
	}
	if recorder.Header().Get(headerPageHasMore) != "true" {
		t.Fatalf("has-more = %q", recorder.Header().Get(headerPageHasMore))
	}
	cursor := recorder.Header().Get(headerPageNextCursor)
	if offset, err := decodePageCursor(cursor); err != nil || offset != 2 {
		t.Fatalf("next cursor %q decodes to %d err=%v", cursor, offset, err)
	}

	// Continue with the returned cursor: the last page has no next cursor.
	request = httptest.NewRequest(http.MethodGet,
		"/api/v1/workspaces/x/members?limit=2&cursor="+cursor, nil)
	recorder = httptest.NewRecorder()
	start, end, ok = server.pageSlice(recorder, request, 3)
	if !ok || start != 2 || end != 3 {
		t.Fatalf("second page = (%d,%d,%v)", start, end, ok)
	}
	if recorder.Header().Get(headerPageHasMore) != "false" ||
		recorder.Header().Get(headerPageNextCursor) != "" {
		t.Fatalf("last page headers = %v", recorder.Header())
	}

	// Invalid cursor or out-of-range limit returns 400 invalid_argument with a stable reason.
	for _, query := range []string{"cursor=bogus", "limit=500", "limit=0", "limit=abc"} {
		request = httptest.NewRequest(http.MethodGet, "/api/v1/workspaces/x/members?"+query, nil)
		recorder = httptest.NewRecorder()
		if _, _, ok := server.pageSlice(recorder, request, 3); ok {
			t.Fatalf("%s must fail closed", query)
		}
		if recorder.Code != http.StatusBadRequest {
			t.Fatalf("%s status = %d", query, recorder.Code)
		}
		var envelope struct {
			Error struct {
				Code    string         `json:"code"`
				Details map[string]any `json:"details"`
			} `json:"error"`
		}
		if err := json.Unmarshal(recorder.Body.Bytes(), &envelope); err != nil {
			t.Fatalf("%s decode: %v", query, err)
		}
		if envelope.Error.Code != "invalid_argument" {
			t.Fatalf("%s code = %q", query, envelope.Error.Code)
		}
		if envelope.Error.Details["reason"] == nil {
			t.Fatalf("%s must carry a stable reason: %v", query, envelope.Error.Details)
		}
	}
}

func TestCountHeaders(t *testing.T) {
	recorder := httptest.NewRecorder()
	setCountHeaders(recorder, map[string]int{"all": 7, "mine": 3})
	if got := recorder.Header().Get(headerCountPrefix + "all"); got != "7" {
		t.Fatalf("all count = %q", got)
	}
	if got := recorder.Header().Get(headerCountPrefix + "mine"); got != "3" {
		t.Fatalf("mine count = %q", got)
	}
}
