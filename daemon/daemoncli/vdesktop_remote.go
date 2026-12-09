package daemoncli

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/podgents/podgents/daemon/internal/vdesktop"
)

const maxRemoteStdinBytes = 1 << 20

type remoteVDesktopConfig struct {
	ServerURL   string
	Token       string
	WorkspaceID string
	AgentID     string
	HTTPClient  *http.Client
	Stdin       io.Reader
	Stdout      io.Writer
	Stderr      io.Writer
}

func runRemoteVDesktop(ctx context.Context, cfg remoteVDesktopConfig, sub string, rest []string) (int, error) {
	cfg.ServerURL = strings.TrimRight(strings.TrimSpace(cfg.ServerURL), "/")
	cfg.Token = strings.TrimSpace(cfg.Token)
	cfg.WorkspaceID = strings.TrimSpace(cfg.WorkspaceID)
	cfg.AgentID = strings.TrimSpace(cfg.AgentID)
	if cfg.ServerURL == "" || cfg.Token == "" || cfg.WorkspaceID == "" || cfg.AgentID == "" {
		return 1, errors.New("remote virtual desktop requires PODGENTS_SERVER, PODGENTS_TOKEN, PODGENTS_WORKSPACE, and PODGENTS_VIRTUAL_DESKTOP_AGENT_ID")
	}
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = &http.Client{Timeout: 10 * time.Minute}
	}
	if cfg.Stdout == nil {
		cfg.Stdout = os.Stdout
	}
	if cfg.Stderr == nil {
		cfg.Stderr = os.Stderr
	}

	base := fmt.Sprintf("%s/api/v1/workspaces/%s/agents/%s/bot/virtual-desktop",
		cfg.ServerURL, url.PathEscape(cfg.WorkspaceID), url.PathEscape(cfg.AgentID))

	doJSON := func(method, endpoint string, body any) ([]byte, error) {
		var reader io.Reader
		if body != nil {
			raw, err := json.Marshal(body)
			if err != nil {
				return nil, err
			}
			reader = bytes.NewReader(raw)
		}
		req, err := http.NewRequestWithContext(ctx, method, endpoint, reader)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+cfg.Token)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := cfg.HTTPClient.Do(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		raw, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
		if err != nil {
			return nil, err
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return nil, formatRemoteVDesktopError(resp.StatusCode, raw)
		}
		return raw, nil
	}

	writeRawJSON := func(raw []byte) {
		var pretty bytes.Buffer
		if json.Indent(&pretty, raw, "", "  ") == nil {
			_, _ = fmt.Fprintln(cfg.Stdout, pretty.String())
			return
		}
		_, _ = fmt.Fprintln(cfg.Stdout, strings.TrimSpace(string(raw)))
	}

	runExec := func(argv []string) (int, error) {
		var stdinB64 string
		if cfg.Stdin != nil {
			if f, isFile := cfg.Stdin.(*os.File); isFile {
				if info, err := f.Stat(); err == nil && info.Mode()&os.ModeCharDevice == 0 {
					rawIn, _ := io.ReadAll(io.LimitReader(f, maxRemoteStdinBytes))
					if len(rawIn) > 0 {
						stdinB64 = base64.StdEncoding.EncodeToString(rawIn)
					}
				}
			} else {
				rawIn, _ := io.ReadAll(io.LimitReader(cfg.Stdin, maxRemoteStdinBytes))
				if len(rawIn) > 0 {
					stdinB64 = base64.StdEncoding.EncodeToString(rawIn)
				}
			}
		}
		raw, err := doJSON(http.MethodPost, base+"/exec", map[string]any{
			"argv":         argv,
			"stdin_base64": stdinB64,
		})
		if err != nil {
			return 1, err
		}
		var out struct {
			OK           bool   `json:"ok"`
			ExitCode     int    `json:"exit_code"`
			StdoutBase64 string `json:"stdout_base64"`
			StderrBase64 string `json:"stderr_base64"`
			Truncated    bool   `json:"truncated"`
			ErrorCode    string `json:"error_code"`
			ErrorDetail  string `json:"error_detail"`
		}
		if err := json.Unmarshal(raw, &out); err != nil {
			return 1, fmt.Errorf("decode remote exec response: %w", err)
		}
		if out.StdoutBase64 != "" {
			if dec, err := base64.StdEncoding.DecodeString(out.StdoutBase64); err == nil {
				_, _ = cfg.Stdout.Write(dec)
			}
		}
		if out.StderrBase64 != "" {
			if dec, err := base64.StdEncoding.DecodeString(out.StderrBase64); err == nil {
				_, _ = cfg.Stderr.Write(dec)
			}
		}
		if out.Truncated {
			_, _ = fmt.Fprintln(cfg.Stderr, "vdesktop: output truncated at transport limit")
		}
		if !out.OK && out.ErrorDetail != "" && out.ExitCode == 0 {
			return 1, fmt.Errorf("%s: %s", out.ErrorCode, out.ErrorDetail)
		}
		if !out.OK && out.ErrorDetail != "" {
			return out.ExitCode, fmt.Errorf("%s: %s", out.ErrorCode, out.ErrorDetail)
		}
		return out.ExitCode, nil
	}

	switch sub {
	case "status":
		raw, err := doJSON(http.MethodGet, base, nil)
		if err != nil {
			return 1, err
		}
		writeRawJSON(raw)
		return 0, nil
	case "start":
		raw, err := doJSON(http.MethodPost, base+"/acquire", map[string]any{})
		if err != nil {
			return 1, err
		}
		writeRawJSON(raw)
		return 0, nil
	case "stop":
		raw, err := doJSON(http.MethodPost, base+"/stop", map[string]any{})
		if err != nil {
			return 1, err
		}
		writeRawJSON(raw)
		return 0, nil
	case "restart":
		if _, err := doJSON(http.MethodPost, base+"/stop", map[string]any{}); err != nil {
			return 1, err
		}
		raw, err := doJSON(http.MethodPost, base+"/acquire", map[string]any{})
		if err != nil {
			return 1, err
		}
		writeRawJSON(raw)
		return 0, nil
	case "reset":
		raw, err := doJSON(http.MethodPost, base+"/reset", map[string]any{})
		if err != nil {
			return 1, err
		}
		writeRawJSON(raw)
		return 0, nil
	case "release":
		raw, err := doJSON(http.MethodPost, base+"/release", map[string]any{})
		if err != nil {
			return 1, err
		}
		writeRawJSON(raw)
		return 0, nil
	case "desktop":
		if len(rest) == 0 {
			return 2, errors.New("usage: vdesktop desktop <agent-desktop args...>")
		}
		return runExec(append([]string{"agent-desktop"}, rest...))
	case "browser":
		if len(rest) == 0 {
			return 2, errors.New("usage: vdesktop browser <agent-browser args...>")
		}
		return runExec(append([]string{"agent-browser"}, rest...))
	case "run":
		if len(rest) > 0 && rest[0] == "--" {
			rest = rest[1:]
		}
		if len(rest) == 0 {
			return 2, errors.New("usage: vdesktop run -- <command...>")
		}
		return runExec(rest)
	case "copy-in":
		if len(rest) != 2 {
			return 2, errors.New("usage: vdesktop copy-in <host-path> <guest-path>")
		}
		info, err := os.Stat(rest[0])
		if err != nil {
			return 1, err
		}
		if info.IsDir() {
			return 1, errors.New("remote copy-in supports regular files only")
		}
		if info.Size() > vdesktop.DefaultMaxCopyBytes {
			return 1, fmt.Errorf("file exceeds remote transfer limit of %d bytes", vdesktop.DefaultMaxCopyBytes)
		}
		f, err := os.Open(rest[0])
		if err != nil {
			return 1, err
		}
		defer f.Close()
		endpoint := base + "/copy-in?guest_path=" + url.QueryEscape(rest[1])
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, io.LimitReader(f, vdesktop.DefaultMaxCopyBytes))
		if err != nil {
			return 1, err
		}
		req.ContentLength = info.Size()
		req.Header.Set("Authorization", "Bearer "+cfg.Token)
		req.Header.Set("Content-Type", "application/octet-stream")
		resp, err := cfg.HTTPClient.Do(req)
		if err != nil {
			return 1, err
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return 1, formatRemoteVDesktopError(resp.StatusCode, raw)
		}
		writeRawJSON(raw)
		return 0, nil
	case "copy-out":
		if len(rest) != 2 {
			return 2, errors.New("usage: vdesktop copy-out <guest-path> <host-path>")
		}
		endpoint := base + "/copy-out?guest_path=" + url.QueryEscape(rest[0])
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			return 1, err
		}
		req.Header.Set("Authorization", "Bearer "+cfg.Token)
		resp, err := cfg.HTTPClient.Do(req)
		if err != nil {
			return 1, err
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
			return 1, formatRemoteVDesktopError(resp.StatusCode, raw)
		}
		if err := os.MkdirAll(filepath.Dir(rest[1]), 0o755); err != nil {
			return 1, err
		}
		tmp, err := os.CreateTemp(filepath.Dir(rest[1]), ".vdesktop-out-*")
		if err != nil {
			return 1, err
		}
		tmpName := tmp.Name()
		cleanup := true
		defer func() {
			if cleanup {
				_ = os.Remove(tmpName)
			}
		}()
		written, copyErr := io.Copy(tmp, io.LimitReader(resp.Body, vdesktop.DefaultMaxCopyBytes+1))
		closeErr := tmp.Close()
		if copyErr != nil {
			return 1, copyErr
		}
		if closeErr != nil {
			return 1, closeErr
		}
		if written > vdesktop.DefaultMaxCopyBytes {
			return 1, fmt.Errorf("file exceeds remote transfer limit of %d bytes", vdesktop.DefaultMaxCopyBytes)
		}
		if err := os.Rename(tmpName, rest[1]); err != nil {
			return 1, err
		}
		cleanup = false
		enc, _ := json.Marshal(map[string]any{"ok": true, "size_bytes": written})
		writeRawJSON(enc)
		return 0, nil
	default:
		return 2, fmt.Errorf("unsupported remote vdesktop subcommand %q (expected status, start, stop, restart, reset, release, desktop, browser, run, copy-in, copy-out)", sub)
	}
}

func formatRemoteVDesktopError(status int, raw []byte) error {
	var env struct {
		Error struct {
			Code    string         `json:"code"`
			Details map[string]any `json:"details"`
		} `json:"error"`
	}
	if json.Unmarshal(raw, &env) == nil && env.Error.Code != "" {
		reason, _ := env.Error.Details["reason"].(string)
		detail, _ := env.Error.Details["detail"].(string)
		switch {
		case reason != "" && detail != "":
			return fmt.Errorf("%s (%s): %s", env.Error.Code, reason, detail)
		case reason != "":
			return fmt.Errorf("%s (%s)", env.Error.Code, reason)
		case detail != "":
			return fmt.Errorf("%s: %s", env.Error.Code, detail)
		default:
			return fmt.Errorf("%s (http %d)", env.Error.Code, status)
		}
	}
	msg := strings.TrimSpace(string(raw))
	if msg != "" {
		return fmt.Errorf("http %d: %s", status, msg)
	}
	return fmt.Errorf("http %d", status)
}
