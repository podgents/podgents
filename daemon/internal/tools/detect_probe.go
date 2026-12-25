package tools

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const maxProbeOutput = 8 << 20

// runProbeCommand bounds the pipe drain even if a launcher exits before it can
// be assigned to a Windows job and its descendants inherit the output handles.
func runProbeCommand(ctx context.Context, command *exec.Cmd) error {
	command.WaitDelay = time.Second
	if err := command.Start(); err != nil {
		return err
	}
	if release, _ := TrackProcessTree(command); release != nil {
		stop := context.AfterFunc(ctx, release)
		defer release()
		defer stop()
	}
	return command.Wait()
}

// cappedBuffer drains the entire pipe but retains at most limit bytes.
type cappedBuffer struct {
	buf      strings.Builder
	limit    int
	overflow bool
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	n := min(len(p), b.limit-b.buf.Len())
	if n < len(p) {
		b.overflow = true
	}
	_, _ = b.buf.Write(p[:n])
	return len(p), nil
}

// runRPCProbe is the default interactive protocol probe: keeps stdin open and asks line by line,
// then ends the process as soon as waitFor is complete so the probe does not hang until timeout.
func runRPCProbe(ctx context.Context, binary string, args, requests, waitFor []string, env []string) (string, error) {
	probeCtx, cancel := context.WithCancel(ctx)
	command := exec.CommandContext(probeCtx, binary, args...)
	command.Env = env
	if err := PrepareLaunch(command, append([]string{binary}, args...)); err != nil {
		cancel()
		return "", err
	}
	stdin, err := command.StdinPipe()
	if err != nil {
		cancel()
		return "", err
	}
	stdout, err := command.StdoutPipe()
	if err != nil {
		cancel()
		return "", err
	}
	if err := command.Start(); err != nil {
		cancel()
		return "", err
	}
	// On Windows pi.exe and .cmd are launchers. Killing only the launcher can leave
	// Electron/Node running with stdout open, blocking Scan even past the deadline.
	release, _ := TrackProcessTree(command)
	stop := context.AfterFunc(ctx, func() {
		if release != nil {
			release()
		}
		_ = stdout.Close()
	})
	defer func() {
		stop()
		cancel()
		if release != nil {
			release()
		}
		_ = command.Wait()
	}()
	writer := bufio.NewWriter(stdin)
	sendRequest := func(request string) error {
		if _, err := writer.WriteString(request + "\n"); err != nil {
			return err
		}
		return writer.Flush()
	}
	sequential := len(requests) > 1 && len(requests) == len(waitFor)
	if sequential {
		if err := sendRequest(requests[0]); err != nil {
			return "", err
		}
	} else {
		go func() {
			for _, request := range requests {
				if err := sendRequest(request); err != nil {
					return
				}
			}
			// Do not close stdin: the tool exits immediately on EOF and may not have time to answer.
		}()
	}

	pending := make(map[string]bool, len(waitFor))
	for _, id := range waitFor {
		pending[id] = true
	}
	step := 0
	var captured strings.Builder
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 0, 64*1024), maxProbeOutput)
	for scanner.Scan() {
		if captured.Len()+len(scanner.Bytes())+1 > maxProbeOutput {
			return "", fmt.Errorf("interactive probe exceeded %d bytes", maxProbeOutput)
		}
		line := scanner.Bytes()
		captured.Write(line)
		captured.WriteByte('\n')
		var frame struct {
			ID    json.RawMessage `json:"id"`
			Error json.RawMessage `json:"error"`
		}
		if err := json.Unmarshal(line, &frame); err == nil {
			if id := normalizeRPCID(frame.ID); id != "" && pending[id] {
				delete(pending, id)
				if sequential && step < len(waitFor) && id == waitFor[step] {
					if len(frame.Error) > 0 && strings.TrimSpace(string(frame.Error)) != "null" {
						break
					}
					step++
					if step < len(requests) {
						if err := sendRequest(requests[step]); err != nil {
							break
						}
					}
				}
			}
		}
		if len(pending) == 0 {
			break
		}
	}
	if len(pending) > 0 {
		return captured.String(), fmt.Errorf("interactive probe answered %d/%d requests", len(waitFor)-len(pending), len(waitFor))
	}
	return captured.String(), nil
}

// normalizeRPCID turns either a JSON string ("podgents-models") or integer (1) JSON-RPC id into a string key.
func normalizeRPCID(raw json.RawMessage) string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return ""
	}
	var str string
	if err := json.Unmarshal(raw, &str); err == nil {
		return str
	}
	return trimmed
}

var versionPattern = regexp.MustCompile(`(\d+)\.(\d+)\.(\d+)(?:[-+][0-9A-Za-z.\-]+)?`)

// probeTimeout returns the per-command timeout for probing a tool.
func (d *Detector) probeTimeout() time.Duration {
	if d.Timeout > 0 {
		return d.Timeout
	}
	return 30 * time.Second
}

// toolTimeout returns the isolated end-to-end budget for probing a single tool.
func (d *Detector) toolTimeout() time.Duration {
	return 2 * d.probeTimeout()
}

// runWithTimeout runs one probe command under its own bounded timeout derived from ctx.
func (d *Detector) runWithTimeout(ctx context.Context, binary string, args ...string) (string, error) {
	probeCtx, cancel := context.WithTimeout(ctx, d.probeTimeout())
	defer cancel()
	return d.Run(probeCtx, binary, args...)
}

// codexSkillProbe is the verification result for Codex's native skills mechanism.
type codexSkillProbe struct {
	installed bool
	supported bool
	note      string
}

// probeCodexSkills checks the skills mechanism through Codex's own app-server protocol schema.
//
// Rationale: Codex exposes skills as app-server protocol capabilities (skills/list, skills/config/write),
// and the schema is generated by the tool itself (`codex app-server generate-json-schema --out <dir>`),
// so "skills/list appears in the schema" means that version truly exposes the native skills mechanism
// rather than a keyword guessed from --help. If generation fails or the schema is unreadable, treat it
// as unsupported instead of claiming support.
func (d *Detector) probeCodexSkills(ctx context.Context, tool Tool, path string) codexSkillProbe {
	if tool != Codex {
		return codexSkillProbe{}
	}
	outDir, err := os.MkdirTemp("", "podgents-codex-schema-")
	if err != nil {
		return codexSkillProbe{installed: true, note: "无法创建临时目录，无法确认技能机制"}
	}
	defer func() { _ = os.RemoveAll(outDir) }()
	if _, err := d.runWithTimeout(ctx, path, "app-server", "generate-json-schema", "--out", outDir); err != nil {
		return codexSkillProbe{installed: true, note: "无法生成 app-server 协议 schema，视为不支持原生技能"}
	}
	data, err := os.ReadFile(filepath.Join(outDir, "ClientRequest.json"))
	if err != nil {
		return codexSkillProbe{installed: true, note: "协议 schema 缺少客户端请求定义，视为不支持原生技能"}
	}
	if !strings.Contains(string(data), `"skills/list"`) {
		return codexSkillProbe{installed: true, note: "app-server 协议未暴露 skills/list，视为不支持原生技能"}
	}
	return codexSkillProbe{
		installed: true,
		supported: true,
		note:      "工程目录 .codex/skills 自动发现；app-server 暴露 skills/list 与 skills/config/write",
	}
}

// Summary returns a summary for logging and CLI display (no tokens).
func Summary(detections []Detection) []map[string]any {
	out := make([]map[string]any, 0, len(detections))
	for _, detection := range detections {
		supported := "unknown"
		if detection.VersionSupported != nil {
			if *detection.VersionSupported {
				supported = "yes"
			} else {
				supported = "no"
			}
		}
		authenticated := "unknown"
		if detection.Authenticated != nil {
			if *detection.Authenticated {
				authenticated = "yes"
			} else {
				authenticated = "no"
			}
		}
		out = append(out, map[string]any{
			"tool":              detection.Tool,
			"binary":            detection.Binary,
			"installed":         detection.Installed,
			"version":           detection.Version,
			"version_supported": supported,
			"authenticated":     authenticated,
			"auth_note":         detection.AuthNote,
			"reason":            detection.Reason,
		})
	}
	return out
}
