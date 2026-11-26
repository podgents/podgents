package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/podgents/podgents/server/internal/config"
	"github.com/podgents/podgents/server/internal/sshgw"
)

func TestShellGatewayInfoDisabled(t *testing.T) {
	server := New(config.Config{}, nil, nil, nil, nil)
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/api/v1/shell/gateway", nil)
	request.Host = "ctrl.example.test:8080"
	server.handleShellGateway(recorder, request)
	var response map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if response["enabled"] != false {
		t.Fatalf("enabled = %v", response["enabled"])
	}
	if _, ok := response["websocket_path"]; ok {
		t.Fatal("disabled gateway must not advertise a transport")
	}
}

func TestShellGatewayInfoWebSocket(t *testing.T) {
	server := New(config.Default(), nil, nil, nil, nil)
	server.SSHHostKey = "ssh-ed25519 AAAA test"
	server.SSHFingerprint = "SHA256:test"
	server.SSHGateway = sshgw.New(nil, nil, nil, sshgw.Options{})
	recorder := httptest.NewRecorder()
	server.handleShellGateway(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/shell/gateway", nil))
	var response map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if response["enabled"] != true || response["transport"] != "websocket" ||
		response["websocket_path"] != "/api/v1/shell/ssh" {
		t.Fatalf("response = %v", response)
	}
	if _, ok := response["tcp_address"]; ok {
		t.Fatalf("the WebSocket gateway must not report a TCP address: %v", response)
	}
	if response["host_key"] != "ssh-ed25519 AAAA test" || response["fingerprint"] != "SHA256:test" {
		t.Fatalf("host identity = %v", response)
	}
}

func TestShellSSHRequiresBearerToken(t *testing.T) {
	server := New(config.Default(), nil, nil, nil, nil)
	server.SSHGateway = sshgw.New(nil, nil, nil, sshgw.Options{})
	recorder := httptest.NewRecorder()
	server.handleShellSSH(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/shell/ssh", nil))
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, body=%s", recorder.Code, recorder.Body.String())
	}
}
