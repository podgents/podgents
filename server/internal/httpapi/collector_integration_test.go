package httpapi_test

import (
	"net/http"
	"testing"
)

func TestMachineCollectorPublication(t *testing.T) {
	e := newT04Env(t)
	account := e.request(http.MethodPost, "/api/v1/auth/register", "", authBody("collector-owner@example.test", "correct horse battery", "Collector Owner"))
	expectStatus(t, account, http.StatusCreated, "register")
	token := str(account.body, "token")
	space := e.request(http.MethodPost, "/api/v1/workspaces", token, map[string]any{"name": "Collector lab"})
	expectStatus(t, space, http.StatusCreated, "workspace")
	base := "/api/v1/workspaces/" + str(space.body, "id") + "/machines"
	connect := e.request(http.MethodPost, base+"/connect-tokens", token, nil)
	expectStatus(t, connect, http.StatusCreated, "connect token")
	enrolled := e.request(http.MethodPost, "/api/v1/machines/enroll", "", map[string]any{"token": str(connect.body, "token"), "name": "lab", "os": "linux", "arch": "amd64"})
	expectStatus(t, enrolled, http.StatusCreated, "enroll")
	machineToken := str(enrolled.body, "machine_token")
	path := base + "/" + str(enrolled.body, "machine_id") + "/collector"
	initial := e.request(http.MethodGet, path, token, nil)
	expectStatus(t, initial, http.StatusOK, "initial settings")
	if initial.body["connected"] != false {
		t.Fatalf("unexpected initial state: %s", initial.raw)
	}
	body := map[string]any{"enabled": true, "engine": "categraf", "interval_seconds": 20, "revision": 0}
	published := e.request(http.MethodPut, path, token, body)
	expectStatus(t, published, http.StatusOK, "publish")
	expectStatus(t, e.request(http.MethodPut, path, token, body), http.StatusConflict, "stale editor")
	other := e.request(http.MethodPost, "/api/v1/workspaces", token, map[string]any{"name": "Other lab"})
	expectStatus(t, other, http.StatusCreated, "other workspace")
	otherPath := "/api/v1/workspaces/" + str(other.body, "id") + "/machines/" + str(enrolled.body, "machine_id") + "/collector"
	expectStatus(t, e.request(http.MethodGet, otherPath, token, nil), http.StatusNotFound, "cross-workspace read")
	expectStatus(t, e.request(http.MethodPut, otherPath, token, body), http.StatusNotFound, "cross-workspace write")
	beat := map[string]any{"daemon_state": "online", "collector_status": map[string]any{"revision": 0, "state": "idle"}}
	received := e.request(http.MethodPost, "/api/v1/machines/heartbeat", machineToken, beat)
	expectStatus(t, received, http.StatusOK, "collector heartbeat")
	got, _ := received.body["collector"].(map[string]any)
	if got["engine"] != "categraf" || got["enabled"] != true {
		t.Fatalf("missing desired settings: %s", received.raw)
	}
	beat["collector_status"] = map[string]any{"revision": 1, "state": "applied"}
	expectStatus(t, e.request(http.MethodPost, "/api/v1/machines/heartbeat", machineToken, beat), http.StatusOK, "acknowledge")
	status := e.request(http.MethodGet, path, token, nil)
	expectStatus(t, status, http.StatusOK, "view acknowledgement")
	observed, _ := status.body["observed"].(map[string]any)
	if status.body["connected"] != true || observed["state"] != "applied" {
		t.Fatalf("missing acknowledgement: %s", status.raw)
	}
}
