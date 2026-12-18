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

type sshGatewayInfo struct {
	Enabled       bool   `json:"enabled"`
	Transport     string `json:"transport"`
	WebSocketPath string `json:"websocket_path"`
	HostKey       string `json:"host_key"`
	Fingerprint   string `json:"fingerprint"`
}

// runSSH opens an interactive terminal or runs one command on a machine or pod.
func runSSH(inv *invocation) int {
	if len(inv.args) == 0 {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "missing_argument",
			Message: "usage: podgents ssh <machine/<id|name>|pod/<cluster>/<namespace>/<pod>> [command...]", Details: map[string]any{"argument": "target"}})
	}
	rawTarget, workspaceID := strings.TrimSpace(inv.args[0]), ""
	if !strings.HasPrefix(rawTarget, "workspace/") {
		var err error
		if workspaceID, err = inv.ws(); err != nil {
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
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "mutually_exclusive", Message: "--command cannot be combined with a trailing command", Details: map[string]any{"flags": []string{"--command"}}})
	}
	if inv.flags.Bool("tty") && inv.flags.Bool("no-tty") {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "mutually_exclusive", Message: "--tty and --no-tty cannot be combined", Details: map[string]any{"flags": []string{"--tty", "--no-tty"}}})
	}
	gateway, err := sshGateway(inv)
	if err != nil {
		return inv.out.Error(err)
	}
	if !gateway.Enabled {
		return inv.out.Error(&cli.LocalError{Err: errors.New("the SSH gateway is not available on this instance")})
	}
	publicKey, _, _, _, err := ssh.ParseAuthorizedKey([]byte(strings.TrimSpace(gateway.HostKey)))
	if err != nil {
		return inv.out.Error(&cli.LocalError{Err: fmt.Errorf("control plane returned an invalid SSH host key: %w", err)})
	}
	client, err := dialSSH(inv, gateway, &ssh.ClientConfig{
		User: target, Auth: []ssh.AuthMethod{ssh.Password(inv.endpoint.Token)},
		HostKeyCallback: ssh.FixedHostKey(publicKey), Timeout: inv.timeout(),
	})
	if err != nil {
		return inv.out.Error(&cli.LocalError{Err: fmt.Errorf("connect to the SSH gateway: %w", err)})
	}
	defer func() { _ = client.Close() }()
	session, err := client.NewSession()
	if err != nil {
		return inv.out.Error(&cli.LocalError{Err: fmt.Errorf("open SSH session: %w", err)})
	}
	defer func() { _ = session.Close() }()
	requestTTY := inv.flags.Bool("tty") || (command == "" && isTerminal(os.Stdin) && !inv.flags.Bool("no-tty"))
	if requestTTY {
		cols, rows := terminalSize(os.Stdin)
		term := nonEmpty(strings.TrimSpace(inv.flags.String("term")), "xterm-256color")
		if err := session.RequestPty(term, rows, cols, ssh.TerminalModes{ssh.ECHO: 1, ssh.TTY_OP_ISPEED: 14400, ssh.TTY_OP_OSPEED: 14400}); err != nil {
			return inv.out.Error(&cli.LocalError{Err: fmt.Errorf("request terminal: %w", err)})
		}
		restore, err := enterRawMode(os.Stdin)
		if err != nil {
			return inv.out.Error(&cli.LocalError{Err: err})
		}
		defer restore()
		session.Stdin = os.Stdin
		defer watchWindowResize(session, os.Stdin)()
	} else {
		session.Stdin = inv.stdin
	}
	session.Stdout, session.Stderr = inv.stdout, inv.stderr
	if command != "" {
		err = session.Run(command)
	} else if err = session.Shell(); err == nil {
		err = session.Wait()
	}
	if err == nil {
		return cli.ExitOK
	}
	var exitErr *ssh.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitStatus()
	}
	return inv.out.Error(&cli.LocalError{Err: err})
}

func sshGateway(inv *invocation) (sshGatewayInfo, error) {
	raw, _, err := inv.call(http.MethodGet, "/api/v1/shell/gateway", nil, nil)
	if err != nil {
		return sshGatewayInfo{}, err
	}
	var info sshGatewayInfo
	if err := json.Unmarshal(raw, &info); err != nil {
		return sshGatewayInfo{}, &cli.LocalError{Err: fmt.Errorf("decode gateway response: %w", err)}
	}
	return info, nil
}

func sshTarget(workspaceID, raw, container string) (string, error) {
	target := strings.Trim(strings.TrimSpace(raw), "/")
	if target == "" {
		return "", &cli.UsageError{Code: "cli.usage", Reason: "missing_argument", Message: "target is required", Details: map[string]any{"argument": "target"}}
	}
	isPod := strings.HasPrefix(target, "pod/") || strings.Contains("/"+target, "/pod/")
	if container != "" && !isPod {
		return "", &cli.UsageError{Code: "cli.usage", Reason: "invalid_flag", Message: "--container only applies to pod targets", Details: map[string]any{"flag": "--container"}}
	}
	if container != "" {
		seg := target[strings.LastIndex(target, "/")+1:]
		if strings.Contains(seg, ":") {
			if existing := seg[strings.LastIndex(seg, ":")+1:]; existing != container {
				return "", &cli.UsageError{Code: "cli.usage", Reason: "mutually_exclusive", Message: "target container and --container disagree", Details: map[string]any{"flag": "--container"}}
			}
		} else {
			target += ":" + container
		}
	}
	if strings.HasPrefix(target, "workspace/") {
		return target, nil
	}
	if strings.HasPrefix(target, "machine/") || strings.HasPrefix(target, "pod/") {
		return "workspace/" + workspaceID + "/" + target, nil
	}
	return "workspace/" + workspaceID + "/machine/" + target, nil
}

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
		if strings.Contains(strings.ToLower(err.Error()), "handshake failed") {
			return nil, fmt.Errorf("%w (host key mismatch? the gateway was restarted with a new instance secret)", err)
		}
		return nil, err
	}
	return ssh.NewClient(connection, channels, requests), nil
}

func dialShellWebSocket(inv *invocation, path string) (net.Conn, error) {
	target, err := shellWebSocketURL(inv.endpoint.URL, path)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), inv.timeout())
	defer cancel()
	dialer := websocket.Dialer{Proxy: http.ProxyFromEnvironment, HandshakeTimeout: inv.timeout(), ReadBufferSize: 32 << 10, WriteBufferSize: 32 << 10}
	connection, response, err := dialer.DialContext(ctx, target, http.Header{"Authorization": {"Bearer " + inv.endpoint.Token}})
	if err != nil {
		if response != nil {
			body, _ := io.ReadAll(io.LimitReader(response.Body, 512))
			_ = response.Body.Close()
			detail := nonEmpty(strings.TrimSpace(string(body)), err.Error())
			if server := response.Header.Get("Server"); server != "" {
				detail += " (server: " + server + ")"
			}
			if ver := response.Header.Get("Sec-Websocket-Version"); ver != "" {
				detail += " (ws-version: " + ver + ")"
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
	switch base.Scheme {
	case "https", "wss":
		return "wss://" + base.Host + strings.TrimRight(base.Path, "/") + endpointPath, nil
	case "http", "ws":
		return "ws://" + base.Host + strings.TrimRight(base.Path, "/") + endpointPath, nil
	default:
		return "", fmt.Errorf("control-plane URL scheme %q does not support WebSocket", base.Scheme)
	}
}
