package shell

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/gorilla/websocket"
)

const (
	kubeChannelStdin  byte = 0
	kubeChannelStdout byte = 1
	kubeChannelStderr byte = 2
	kubeChannelError  byte = 3
	kubeChannelResize byte = 4
	kubeChannelClose  byte = 255

	kubeProtoV5 = "v5.channel.k8s.io"
	kubeProtoV4 = "v4.channel.k8s.io"
)

type kubeResizeMessage struct {
	Width  int `json:"Width"`
	Height int `json:"Height"`
}

func marshalKubeResize(cols, rows int) []byte {
	payload, _ := json.Marshal(kubeResizeMessage{Width: cols, Height: rows})
	return payload
}

func dialKubeExec(session Session, cred ExecCredential) (*websocket.Conn, error) {
	wsURL, err := buildKubeExecURL(cred.APIServer, session)
	if err != nil {
		return nil, err
	}
	var tlsConfig *tls.Config
	if strings.TrimSpace(cred.CAPEM) != "" {
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM([]byte(cred.CAPEM)) {
			return nil, errors.New("invalid cluster CA certificate")
		}
		tlsConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	}
	dialer := websocket.Dialer{
		TLSClientConfig:  tlsConfig,
		HandshakeTimeout: 15 * time.Second,
		Subprotocols:     []string{kubeProtoV5, kubeProtoV4},
	}
	headers := http.Header{}
	if token := strings.TrimSpace(cred.Token); token != "" {
		headers.Set("Authorization", "Bearer "+token)
	}
	dialCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	conn, resp, err := dialer.DialContext(dialCtx, wsURL, headers)
	if err != nil {
		return nil, formatKubeDialError(err, resp)
	}
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	return conn, nil
}

func buildKubeExecURL(apiServer string, session Session) (string, error) {
	parsed, err := url.Parse(strings.TrimRight(strings.TrimSpace(apiServer), "/"))
	if err != nil || parsed.Host == "" {
		return "", errors.New("invalid cluster API server address")
	}
	switch parsed.Scheme {
	case "https":
		parsed.Scheme = "wss"
	case "http":
		parsed.Scheme = "ws"
	case "wss", "ws":
	default:
		return "", fmt.Errorf("unsupported cluster API server scheme %q", parsed.Scheme)
	}
	basePath := strings.TrimRight(parsed.Path, "/")
	parsed.Path = fmt.Sprintf("%s/api/v1/namespaces/%s/pods/%s/exec",
		basePath, url.PathEscape(session.Target.Namespace), url.PathEscape(session.Target.Pod))

	query := url.Values{}
	query.Set("stdin", "1")
	query.Set("stdout", "1")
	if session.TTY {
		query.Set("tty", "1")
	} else {
		query.Set("stderr", "1")
	}
	if session.Target.Container != "" {
		query.Set("container", session.Target.Container)
	}
	script := session.Command
	if strings.TrimSpace(script) == "" {
		script = "if command -v bash >/dev/null 2>&1; then exec bash; else exec sh; fi"
	}
	query.Add("command", "sh")
	query.Add("command", "-lc")
	query.Add("command", script)
	parsed.RawQuery = query.Encode()
	return parsed.String(), nil
}

func formatKubeDialError(dialErr error, resp *http.Response) error {
	if resp == nil {
		return dialErr
	}
	defer func() {
		if resp.Body != nil {
			_ = resp.Body.Close()
		}
	}()
	if resp.Body != nil {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		var status struct {
			Message string `json:"message"`
			Reason  string `json:"reason"`
		}
		if json.Unmarshal(body, &status) == nil {
			if msg := strings.TrimSpace(status.Message); msg != "" {
				return fmt.Errorf("cluster API %d: %s", resp.StatusCode, friendlyPodExecError(msg))
			}
			if reason := strings.TrimSpace(status.Reason); reason != "" {
				return fmt.Errorf("cluster API %d: %s", resp.StatusCode, friendlyPodExecError(reason))
			}
		}
	}
	return fmt.Errorf("cluster API %d: %v", resp.StatusCode, dialErr)
}

func readKubeExecOutput(conn *websocket.Conn, outputs chan<- InputFrame) (int, string, string, error) {
	exitCode := 0
	errCode := ""
	errDetail := ""
	gotStatus := false
	for {
		msgType, payload, err := conn.ReadMessage()
		if err != nil {
			if gotStatus || websocket.IsCloseError(err, websocket.CloseNormalClosure, websocket.CloseGoingAway) {
				return exitCode, errCode, errDetail, nil
			}
			return exitCode, errCode, errDetail, err
		}
		if (msgType != websocket.BinaryMessage && msgType != websocket.TextMessage) || len(payload) == 0 {
			continue
		}
		switch payload[0] {
		case kubeChannelStdout:
			emitChunkedFrames(streamStdout, payload[1:], outputs)
		case kubeChannelStderr:
			emitChunkedFrames(streamStderr, payload[1:], outputs)
		case kubeChannelError:
			gotStatus = true
			exitCode, errCode, errDetail = parseKubeExecStatus(payload[1:])
		}
	}
}

func emitChunkedFrames(stream string, body []byte, outputs chan<- InputFrame) {
	for len(body) > 0 {
		size := min(len(body), maxFramePayload)
		chunk := make([]byte, size)
		copy(chunk, body[:size])
		outputs <- InputFrame{Stream: stream, Payload: chunk}
		body = body[size:]
	}
}

func parseKubeExecStatus(payload []byte) (int, string, string) {
	var status struct {
		Status  string `json:"status"`
		Message string `json:"message"`
		Reason  string `json:"reason"`
		Details *struct {
			Causes []struct {
				Reason  string `json:"reason"`
				Message string `json:"message"`
			} `json:"causes"`
		} `json:"details"`
	}
	if err := json.Unmarshal(payload, &status); err != nil {
		return 1, "pod_exec_failed", strings.TrimSpace(string(payload))
	}
	if strings.EqualFold(status.Status, "Success") {
		return 0, "", ""
	}
	if status.Reason == "NonZeroExitCode" && status.Details != nil {
		for _, cause := range status.Details.Causes {
			if cause.Reason == "ExitCode" {
				if code, err := strconv.Atoi(strings.TrimSpace(cause.Message)); err == nil {
					return code, "", ""
				}
			}
		}
	}
	detail := strings.TrimSpace(status.Message)
	if detail == "" {
		detail = strings.TrimSpace(status.Reason)
	}
	return 1, "pod_exec_failed", friendlyPodExecError(detail)
}

// friendlyPodExecError adds actionable guidance for missing-shell container errors while preserving the original detail.
func friendlyPodExecError(detail string) string {
	trimmed := strings.TrimSpace(detail)
	if trimmed == "" {
		return ""
	}
	lower := strings.ToLower(trimmed)
	missingShell := strings.Contains(lower, "executable file not found") ||
		((strings.Contains(lower, "no such file or directory") || strings.Contains(lower, "not found")) &&
			(strings.Contains(lower, `exec: "sh"`) || strings.Contains(lower, "/bin/sh") || strings.Contains(lower, "oci runtime exec failed")))
	if missingShell {
		return fmt.Sprintf("container image does not contain a POSIX shell (sh/bash); distroless or minimal containers do not support interactive shell sessions (%s)", trimmed)
	}
	return trimmed
}
