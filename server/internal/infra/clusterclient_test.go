package infra

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

// kubeAPIServerStub mirrors the real kube-apiserver media type negotiation for the Pod log subresource:
// it accepts only application/json, application/yaml, application/vnd.kubernetes.protobuf, and */*,
// and returns 406 for all other Accept values (including text/plain alone). The response body remains raw text/plain log lines.
type kubeAPIServerStub struct {
	lastAccept string
	body       string
}

func (s *kubeAPIServerStub) Do(req *http.Request) (*http.Response, error) {
	s.lastAccept = req.Header.Get("Accept")
	accept := s.lastAccept
	accepted := strings.Contains(accept, "*/*") ||
		strings.Contains(accept, "application/json") ||
		strings.Contains(accept, "application/yaml") ||
		strings.Contains(accept, "application/vnd.kubernetes.protobuf")
	if !accepted {
		payload := `{"kind":"Status","apiVersion":"v1","status":"Failure","message":"only the following media types are accepted: application/json, application/yaml, application/vnd.kubernetes.protobuf","reason":"NotAcceptable","code":406}`
		return &http.Response{
			StatusCode: http.StatusNotAcceptable,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(payload)),
			Request:    req,
		}, nil
	}
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/plain"}},
		Body:       io.NopCloser(strings.NewReader(s.body)),
		Request:    req,
	}, nil
}

func newStubClient(stub *kubeAPIServerStub) *ClusterClient {
	return &ClusterClient{endpoint: kubeEndpoint{client: stub, base: "https://cluster.test", token: "token"}}
}

// TestStreamAcceptsPodLogNegotiation verifies that log snapshots and follow requests
// return the log body even though the API server rejects text/plain with 406.
func TestStreamAcceptsPodLogNegotiation(t *testing.T) {
	stub := &kubeAPIServerStub{body: "2026-11-04T10:00:00Z first\n2026-11-04T10:00:01Z second\n"}
	client := newStubClient(stub)

	body, status, err := client.Stream(context.Background(),
		"/api/v1/namespaces/ns/pods/app/log?container=app&timestamps=true&tailLines=5")
	if err != nil {
		t.Fatalf("stream failed: %v", err)
	}
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200 (Accept sent was %q)", status, stub.lastAccept)
	}
	payload, err := io.ReadAll(body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	_ = body.Close()
	if !strings.Contains(string(payload), "first") || !strings.Contains(string(payload), "second") {
		t.Fatalf("log body not returned: %q", string(payload))
	}
	if stub.lastAccept == "text/plain" {
		t.Fatal("Accept must not be text/plain only: kube-apiserver answers 406")
	}

	// Follow uses the same path and negotiation; it must not use a separate Accept value.
	stub2 := &kubeAPIServerStub{body: "2026-11-04T10:00:02Z streamed\n"}
	client = newStubClient(stub2)
	body, status, err = client.Stream(context.Background(),
		"/api/v1/namespaces/ns/pods/app/log?container=app&timestamps=true&follow=true&tailLines=200")
	if err != nil {
		t.Fatalf("follow stream failed: %v", err)
	}
	if status != http.StatusOK {
		t.Fatalf("follow status = %d, want 200 (Accept sent was %q)", status, stub2.lastAccept)
	}
	payload, _ = io.ReadAll(body)
	_ = body.Close()
	if !strings.Contains(string(payload), "streamed") {
		t.Fatalf("followed log body not returned: %q", string(payload))
	}
}

// TestStreamSurfacesForbiddenAndMissing verifies that permission and missing errors are not treated as successful empty logs.
func TestStreamSurfacesForbiddenAndMissing(t *testing.T) {
	cases := []struct {
		name   string
		status int
		want   int
	}{
		{"forbidden", http.StatusForbidden, http.StatusForbidden},
		{"not_found", http.StatusNotFound, http.StatusNotFound},
		{"upstream_timeout", http.StatusGatewayTimeout, http.StatusGatewayTimeout},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := newStubClient(&kubeAPIServerStub{})
			client.endpoint.client = httpDoerFunc(func(req *http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader("")), Header: http.Header{}}, nil
			})
			body, status, err := client.Stream(context.Background(), "/api/v1/namespaces/ns/pods/app/log")
			if err != nil {
				t.Fatalf("transport error must not be reported as status: %v", err)
			}
			if body != nil {
				_ = body.Close()
				t.Fatal("non-2xx must not return a readable body")
			}
			if status != tc.want {
				t.Fatalf("status = %d, want %d", status, tc.want)
			}
		})
	}
}

type httpDoerFunc func(req *http.Request) (*http.Response, error)

func (f httpDoerFunc) Do(req *http.Request) (*http.Response, error) { return f(req) }
