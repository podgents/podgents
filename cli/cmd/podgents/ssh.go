package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/gorilla/websocket"
	"golang.org/x/crypto/ssh"

	"github.com/podgents/podgents/cli/internal/cli"
)

// sshGatewayInfo is the control-plane answer for the transport and public host key.
type sshGatewayInfo struct {
	Enabled       bool   `json:"enabled"`
	Transport     string `json:"transport"`
	WebSocketPath string `json:"websocket_path"`
	HostKey       string `json:"host_key"`
	Fingerprint   string `json:"fingerprint"`
}

// runSSH opens an interactive terminal or runs one command on a machine or pod. The remote exit
// status is returned as the CLI exit status so scripts and Agents see the command's real result.
func runSSH(inv *invocation) int {
	if len(inv.args) == 0 {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "missing_argument",
			Message: "usage: podgents ssh <machine/<id|name>|pod/<cluster>/<namespace>/<pod>> [command...]",
			Details: map[string]any{"argument": "target"}})
	}
	rawTarget := strings.TrimSpace(inv.args[0])
	workspaceID := ""
	if !strings.HasPrefix(rawTarget, "workspace/") {
		var err error
		workspaceID, err = inv.ws()
		if err != nil {
			return inv.out.Error(err)
		}
	}
	target, err := sshTarget(workspaceID, rawTarget, strings.TrimSpace(inv.flags.String("container")))
	if err != nil {
		return inv.out.Error(err)
	}
	command := strings.TrimSpace(inv.flags.String("command"))
	if command == "" {
		command = strings.Join(inv.args[1:], " ")
	} else if len(inv.args) > 1 {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "mutually_exclusive",
			Message: "--command cannot be combined with a trailing command",
			Details: map[string]any{"flags": []string{"--command"}}})
	}
	if inv.flags.Bool("tty") && inv.flags.Bool("no-tty") {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "mutually_exclusive",
			Message: "--tty and --no-tty cannot be combined",
			Details: map[string]any{"flags": []string{"--tty", "--no-tty"}}})
	}

	gateway, err := sshGateway(inv)
	if err != nil {
		return inv.out.Error(err)
	}
	if !gateway.Enabled {
		return inv.out.Error(&cli.LocalError{Err: errors.New(
			"the SSH gateway is not available on this instance")})
	}
	publicKey, _, _, _, err := ssh.ParseAuthorizedKey([]byte(strings.TrimSpace(gateway.HostKey)))
	if err != nil {
		return inv.out.Error(&cli.LocalError{Err: fmt.Errorf("control plane returned an invalid SSH host key: %w", err)})
	}
	config := &ssh.ClientConfig{
		User:            target,
		Auth:            []ssh.AuthMethod{ssh.Password(inv.endpoint.Token)},
		HostKeyCallback: ssh.FixedHostKey(publicKey),
		Timeout:         inv.timeout(),
	}
	client, err := dialSSH(inv, gateway, config)
	if err != nil {
		return inv.out.Error(&cli.LocalError{Err: fmt.Errorf("connect to the SSH gateway: %w", err)})
	}
	defer func() { _ = client.Close() }()

	session, err := client.NewSession()
	if err != nil {
		return inv.out.Error(&cli.LocalError{Err: fmt.Errorf("open SSH session: %w", err)})
	}
	defer func() { _ = session.Close() }()

	stdinIsTerminal := isTerminal(os.Stdin)
	requestTTY := inv.flags.Bool("tty") || (command == "" && stdinIsTerminal && !inv.flags.Bool("no-tty"))
	var restore func()
	if requestTTY {
		cols, rows := terminalSize(os.Stdin)
		term := firstNonEmptyString(inv.flags.String("term"), "xterm-256color")
		if err := session.RequestPty(term, rows, cols, ssh.TerminalModes{
			ssh.ECHO:          1,
			ssh.TTY_OP_ISPEED: 14400,
			ssh.TTY_OP_OSPEED: 14400,
		}); err != nil {
			return inv.out.Error(&cli.LocalError{Err: fmt.Errorf("request terminal: %w", err)})
		}
		restore, err = enterRawMode(os.Stdin)
		if err != nil {
			return inv.out.Error(&cli.LocalError{Err: err})
		}
		defer restore()
	}
	session.Stdout = inv.stdout
	session.Stderr = inv.stderr
	if requestTTY {
		// Raw mode reads the local terminal directly; the injected reader is only used for pipes.
		session.Stdin = os.Stdin
	} else {
		session.Stdin = inv.stdin
	}
	stopResize := func() {}
	if requestTTY {
		stopResize = watchWindowResize(session, os.Stdin)
	}
	defer stopResize()

	if command != "" {
		err = session.Run(command)
	} else {
		err = session.Shell()
		if err == nil {
			err = session.Wait()
		}
	}
	return sshExitCode(inv, err)
}

// sshGateway fetches the gateway address and pinned host key.
func sshGateway(inv *invocation) (sshGatewayInfo, error) {
	ctx, cancel := context.WithTimeout(context.Background(), inv.timeout())
	defer cancel()
	request := cli.Request{Method: http.MethodGet, Path: "/api/v1/shell/gateway"}
	var raw json.RawMessage
	if _, err := inv.client().Do(ctx, request, &raw); err != nil {
		return sshGatewayInfo{}, err
	}
	var info sshGatewayInfo
	if err := json.Unmarshal(raw, &info); err != nil {
		return sshGatewayInfo{}, &cli.LocalError{Err: fmt.Errorf("decode gateway response: %w", err)}
	}
	return info, nil
}

// sshTarget normalizes a user target into the workspace-qualified SSH username the gateway parses.
func sshTarget(workspaceID, raw, container string) (string, error) {
	target := strings.Trim(strings.TrimSpace(raw), "/")
	if target == "" {
		return "", &cli.UsageError{Code: "cli.usage", Reason: "missing_argument",
			Message: "target is required", Details: map[string]any{"argument": "target"}}
	}
	if container != "" && !isPodTarget(target) {
		return "", &cli.UsageError{Code: "cli.usage", Reason: "invalid_flag",
			Message: "--container only applies to pod targets", Details: map[string]any{"flag": "--container"}}
	}
	if container != "" {
		if dimension := lastSegment(target); strings.Contains(dimension, ":") {
			existing := dimension[strings.LastIndex(dimension, ":")+1:]
			if existing != container {
				return "", &cli.UsageError{Code: "cli.usage", Reason: "mutually_exclusive",
					Message: "target container and --container disagree", Details: map[string]any{"flag": "--container"}}
			}
		} else {
			target += ":" + container
		}
	}
	if strings.HasPrefix(target, "workspace/") {
		return target, nil
	}
	prefix := "workspace/" + workspaceID + "/"
	switch {
	case strings.HasPrefix(target, "machine/"), strings.HasPrefix(target, "pod/"):
		return prefix + target, nil
	default:
		return prefix + "machine/" + target, nil
	}
}

// isPodTarget accepts both the short pod/<...> form and the workspace-qualified form.
func isPodTarget(target string) bool {
	return strings.HasPrefix(target, "pod/") || strings.Contains("/"+target, "/pod/")
}

func lastSegment(value string) string {
	if index := strings.LastIndex(value, "/"); index >= 0 {
		return value[index+1:]
	}
	return value
}

// sshExitCode maps the session result to the CLI exit status. A remote non-zero code is
// returned unchanged; transport failures use the local failure code.
func sshExitCode(inv *invocation, err error) int {
	if err == nil {
		return cli.ExitOK
	}
	var exitErr *ssh.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitStatus()
	}
	return inv.out.Error(&cli.LocalError{Err: err})
}

// dialSSH opens the SSH transport over the platform's WebSocket endpoint, so the existing
// HTTPS port is the only network requirement.
func dialSSH(inv *invocation, gateway sshGatewayInfo, config *ssh.ClientConfig) (*ssh.Client, error) {
	if gateway.WebSocketPath == "" {
		return nil, errors.New("the control plane did not report a terminal transport")
	}
	stream, err := dialShellWebSocket(inv, gateway.WebSocketPath)
	if err != nil {
		return nil, err
	}
	_ = stream.SetDeadline(time.Now().Add(inv.timeout()))
	connection, channels, requests, err := ssh.NewClientConn(stream, gateway.WebSocketPath, config)
	_ = stream.SetDeadline(time.Time{})
	if err != nil {
		_ = stream.Close()
		return nil, sshDialFailure(err)
	}
	return ssh.NewClient(connection, channels, requests), nil
}

// dialShellWebSocket opens the SSH byte-stream tunnel on the platform's HTTPS endpoint.
func dialShellWebSocket(inv *invocation, path string) (net.Conn, error) {
	target, err := shellWebSocketURL(inv.endpoint.URL, path)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), inv.timeout())
	defer cancel()
	header := http.Header{}
	header.Set("Authorization", "Bearer "+inv.endpoint.Token)
	dialer := websocket.Dialer{
		Proxy:            http.ProxyFromEnvironment,
		HandshakeTimeout: inv.timeout(),
		ReadBufferSize:   32 << 10,
		WriteBufferSize:  32 << 10,
	}
	connection, response, err := dialer.DialContext(ctx, target, header)
	if err != nil {
		if response != nil {
			body, _ := io.ReadAll(io.LimitReader(response.Body, 512))
			_ = response.Body.Close()
			detail := strings.TrimSpace(string(body))
			if detail == "" {
				detail = err.Error()
			}
			if server := response.Header.Get("Server"); server != "" {
				detail += " (server: " + server + ")"
			}
			if version := response.Header.Get("Sec-Websocket-Version"); version != "" {
				detail += " (ws-version: " + version + ")"
			}
			return nil, fmt.Errorf("websocket handshake HTTP %d: %s", response.StatusCode, detail)
		}
		return nil, err
	}
	return newWebSocketConn(connection), nil
}

func shellWebSocketURL(serverURL, endpointPath string) (string, error) {
	base, err := url.Parse(strings.TrimSpace(serverURL))
	if err != nil || base.Host == "" {
		return "", errors.New("invalid control-plane URL")
	}
	scheme := "ws"
	switch base.Scheme {
	case "https", "wss":
		scheme = "wss"
	case "http", "ws":
		scheme = "ws"
	default:
		return "", fmt.Errorf("control-plane URL scheme %q does not support WebSocket", base.Scheme)
	}
	return scheme + "://" + base.Host + strings.TrimRight(base.Path, "/") + endpointPath, nil
}

func sshDialFailure(err error) error {
	// A short timeout on the dial only; an established terminal is never cut by it.
	if strings.Contains(strings.ToLower(err.Error()), "handshake failed") {
		return fmt.Errorf("%w (host key mismatch? the gateway was restarted with a new instance secret)", err)
	}
	return err
}

func firstNonEmptyString(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}
