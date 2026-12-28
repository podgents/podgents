package httpapi_test

import (
	"net/http"
	"net/url"
	"testing"
)

func TestTopicMessageSearch(t *testing.T) {
	env := newT07Env(t)
	owner, _ := env.registerUser("search-owner@example.dev", "Owner")
	member, _ := env.registerUser("search-member@example.dev", "Member")
	ws := env.createWorkspace(owner, "Search")
	otherWS := env.createWorkspace(owner, "Other")
	env.invite(owner, ws, "search-member@example.dev", "member", member)
	agent := env.createAgent(owner, ws, env.seedT07Machine(ws), "Reader", "public", nil)
	create := func(title string) string {
		t.Helper()
		resp := env.createTopic(owner, ws, map[string]any{
			"title": title, "visibility": "private", "mode": "directed",
			"participants":  []map[string]any{{"kind": "agent", "id": agent}},
			"first_message": map[string]any{"body_format": "markdown", "body": "初版发布计划 Alpha Beta 50%_"},
		})
		expectStatus(t, resp, http.StatusCreated, "create topic")
		return str(resp.body, "id")
	}
	id := create("Release")
	create("Separate topic")
	path := "/api/v1/workspaces/" + ws + "/topics/" + id + "/messages"
	post := func(body string) string {
		t.Helper()
		resp := env.request(http.MethodPost, path, owner, map[string]any{"body_format": "markdown", "body": body, "mentions": []string{agent}})
		expectStatus(t, resp, http.StatusOK, "post message")
		return str(resp.body, "id")
	}
	post("上下文 50xyz")
	removed := post("发布计划 Alpha Beta")
	expectStatus(t, env.request(http.MethodPost, path+"/"+removed+"/withdraw", owner, nil), http.StatusOK, "withdraw")
	last := post("新版发布计划 ALPHA BETA")
	search := "?view=locations&query=" + url.QueryEscape("发布计划")
	for _, suffix := range []string{search, "?query=alpha+beta", "?after_sequence=1&to_sequence=4"} {
		expectStatus(t, env.request(http.MethodGet, path+suffix, member, nil), http.StatusNotFound, "private topic")
		expectStatus(t, env.request(http.MethodGet, "/api/v1/workspaces/"+otherWS+"/topics/"+id+"/messages"+suffix, owner, nil), http.StatusNotFound, "other workspace")
	}
	get := func(suffix string) response {
		t.Helper()
		resp := env.request(http.MethodGet, path+suffix, owner, nil)
		expectStatus(t, resp, http.StatusOK, "search messages")
		return resp
	}
	first := get(search + "&limit=1")
	if items := decodeItems(t, first); len(items) != 1 || len(items[0]) != 2 || number(items[0], "sequence") != 1 || first.body["has_more"] != true || number(first.body, "after_sequence") != 1 {
		t.Fatalf("unexpected location page: %s", first.raw)
	}
	if items := decodeItems(t, get(search+"&after_sequence=1&to_sequence=4")); len(items) != 1 || str(items[0], "id") != last {
		t.Fatalf("unexpected bounded matches: %v", items)
	}
	if items := decodeItems(t, get("?query=alpha+beta")); len(items) != 2 || str(items[1], "id") != last || str(items[1], "body") == "" {
		t.Fatalf("unexpected full matches: %v", items)
	}
	if items := decodeItems(t, get("?view=locations&query="+url.QueryEscape("50%_"))); len(items) != 1 {
		t.Fatalf("expected literal wildcard match: %v", items)
	}
	if items := decodeItems(t, get("?after_sequence=1&to_sequence=3")); len(items) != 1 || number(items[0], "sequence") != 2 {
		t.Fatalf("unexpected context: %v", items)
	}
}
