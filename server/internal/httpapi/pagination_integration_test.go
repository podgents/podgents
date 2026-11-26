package httpapi_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func jsonUnmarshal(raw []byte, target any) error { return json.Unmarshal(raw, target) }

// TestPaginationContract verifies collection pagination over real HTTP and PostgreSQL:
// explicit paging switches windows, headers return reusable cursors, invalid cursors fail closed,
// and unpaged requests return the full collection.
//
// Extension fields are used as the sample collection: they are member-readable, cheap to create,
// and share the pageSlice helper with other collections.
func TestPaginationContract(t *testing.T) {
	env := newT02Env(t)

	registered := env.request(http.MethodPost, "/api/v1/auth/register", "",
		authBody("page@example.dev", "correct horse battery", "分页"))
	expectStatus(t, registered, http.StatusCreated, "register")
	token := str(registered.body, "token")
	created := env.request(http.MethodPost, "/api/v1/workspaces", token, map[string]any{"name": "分页空间"})
	expectStatus(t, created, http.StatusCreated, "create workspace")
	workspaceID := str(created.body, "id")
	fieldsPath := "/api/v1/workspaces/" + workspaceID + "/fields"

	for index := 0; index < 5; index++ {
		resp := env.request(http.MethodPost, fieldsPath, token, map[string]any{
			"resource_kind": "topic", "key": fmt.Sprintf("k%d", index),
			"label": fmt.Sprintf("字段 %d", index), "field_type": "text",
		})
		expectStatus(t, resp, http.StatusCreated, fmt.Sprintf("create field %d", index))
	}

	// Without explicit paging, return the full collection and declare that no data is hidden.
	full := env.request(http.MethodGet, fieldsPath, token, nil)
	expectStatus(t, full, http.StatusOK, "list fields without paging")
	var items []map[string]any
	if err := jsonUnmarshal(full.raw, &items); err != nil {
		t.Fatalf("decode fields: %v (%s)", err, full.raw)
	}
	if len(items) != 5 {
		t.Fatalf("unpaged items = %d, want 5 (%s)", len(items), full.raw)
	}
	if got := full.headers.Get("X-PodGents-Has-More"); got != "false" {
		t.Fatalf("unpaged has-more = %q, want false", got)
	}

	// Explicit limit: return both response headers and a cursor that can continue.
	first := env.request(http.MethodGet, fieldsPath+"?limit=2", token, nil)
	expectStatus(t, first, http.StatusOK, "first page")
	if first.headers.Get("X-PodGents-Has-More") != "true" {
		t.Fatalf("first page has-more = %q", first.headers.Get("X-PodGents-Has-More"))
	}
	cursor := first.headers.Get("X-PodGents-Next-Cursor")
	if cursor == "" {
		t.Fatal("first page must carry X-PodGents-Next-Cursor")
	}
	var firstItems []map[string]any
	if err := jsonUnmarshal(first.raw, &firstItems); err != nil || len(firstItems) != 2 {
		t.Fatalf("first page items = %d err=%v", len(firstItems), err)
	}
	if firstItems[0]["key"] == firstItems[1]["key"] {
		t.Fatalf("page must not repeat items: %s", first.raw)
	}

	// Continue with the returned cursor: the second page does not repeat the first, and the last page has no next cursor.
	second := env.request(http.MethodGet, fieldsPath+"?limit=2&cursor="+cursor, token, nil)
	expectStatus(t, second, http.StatusOK, "second page")
	var secondItems []map[string]any
	if err := jsonUnmarshal(second.raw, &secondItems); err != nil || len(secondItems) != 2 {
		t.Fatalf("second page items = %d err=%v", len(secondItems), err)
	}
	if secondItems[0]["id"] == firstItems[0]["id"] || secondItems[1]["id"] == firstItems[0]["id"] {
		t.Fatalf("second page must continue after the cursor: %s", second.raw)
	}
	if second.headers.Get("X-PodGents-Has-More") != "true" {
		t.Fatalf("second page has-more = %q", second.headers.Get("X-PodGents-Has-More"))
	}

	last := env.request(http.MethodGet,
		fieldsPath+"?limit=2&cursor="+second.headers.Get("X-PodGents-Next-Cursor"), token, nil)
	expectStatus(t, last, http.StatusOK, "last page")
	if last.headers.Get("X-PodGents-Has-More") != "false" {
		t.Fatalf("last page has-more = %q", last.headers.Get("X-PodGents-Has-More"))
	}
	if last.headers.Get("X-PodGents-Next-Cursor") != "" {
		t.Fatal("last page must not carry a next cursor")
	}
	var lastItems []map[string]any
	if err := jsonUnmarshal(last.raw, &lastItems); err != nil || len(lastItems) != 1 {
		t.Fatalf("last page items = %d err=%v", len(lastItems), err)
	}

	// Invalid cursors fail closed rather than restarting from the beginning.
	bad := env.request(http.MethodGet, fieldsPath+"?cursor=not-a-cursor", token, nil)
	expectStatus(t, bad, http.StatusBadRequest, "invalid cursor")
	expectCode(t, bad, "invalid_argument", "invalid cursor")
	details, _ := bad.body["error"].(map[string]any)["details"].(map[string]any)
	if reason, _ := details["reason"].(string); reason != "invalid_cursor" {
		t.Fatalf("invalid cursor reason = %v", details)
	}

	// Out-of-range limit also returns 400 and exposes the server maximum so clients can adjust page size.
	tooBig := env.request(http.MethodGet, fieldsPath+"?limit=500", token, nil)
	expectStatus(t, tooBig, http.StatusBadRequest, "limit out of range")
	if !strings.Contains(string(tooBig.raw), "out_of_range") {
		t.Fatalf("limit error = %s", tooBig.raw)
	}
}
