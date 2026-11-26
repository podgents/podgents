package infra

import (
	"crypto/x509"
	"errors"
	"net/url"
	"strings"
	"testing"
)

// TestClassifyConnectError covers certificate diagnostics: TLS SAN/CA issues are separated from network unreachability.
func TestClassifyConnectError(t *testing.T) {
	sanMismatch := &url.Error{Op: "Get", URL: "https://192.168.5.15:6443/version",
		Err: x509.HostnameError{Certificate: &x509.Certificate{}, Host: "192.168.5.15"}}
	code, message := classifyConnectError(sanMismatch, "https://192.168.5.15:6443")
	if code != "tls_san_mismatch" || !strings.Contains(message, "SAN") {
		t.Fatalf("hostname error = %s, %s", code, message)
	}

	caMismatch := &url.Error{Op: "Get", URL: "https://kube.test/version", Err: x509.UnknownAuthorityError{}}
	if code, _ := classifyConnectError(caMismatch, "https://kube.test"); code != "tls_ca_mismatch" {
		t.Fatalf("unknown authority = %s", code)
	}

	networkDown := &url.Error{Op: "Get", URL: "https://127.0.0.1:1/version",
		Err: errors.New("dial tcp 127.0.0.1:1: connect: connection refused")}
	code, message = classifyConnectError(networkDown, "https://127.0.0.1:1")
	if code != "connect_failed" || !strings.Contains(message, "connection refused") {
		t.Fatalf("network error = %s, %s", code, message)
	}
}
