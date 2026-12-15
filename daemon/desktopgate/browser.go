package desktopgate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
)

// browserValueFlags consume the next argument token in agent-browser CLI invocations.
var browserValueFlags = map[string]bool{
	"--session": true, "--session-name": true, "--profile": true, "--cdp": true,
	"--cdp-headers": true, "--headers": true, "--engine": true, "--executable-path": true,
	"--proxy": true, "--proxy-bypass": true, "--user-agent": true, "--color-scheme": true,
	"--viewport": true, "--device": true, "--provider": true, "-p": true,
	"--allowed-domains": true, "--action-policy": true, "--confirm-actions": true,
	"--model": true, "--config": true, "--args": true, "--extension": true,
}

// browserBackgroundCommands never launch or surface a headed browser window.
var browserBackgroundCommands = map[string]bool{
	"help":     true,
	"version":  true,
	"skills":   true,
	"profiles": true,
	"install":  true,
	"close":    true,
	"session":  true,
	"state":    true,
	"stream":   true,
}

// BrowserCommandAnalysis describes whether an agent-browser invocation requests a headed window.
type BrowserCommandAnalysis struct {
	Command            string
	AppName            string
	Reason             string
	JSONOutput         bool
	Headed             bool
	RequiresForeground bool
}

// IsBrowserShimInvocation reports whether argv0 addresses the agent-browser shim.
func IsBrowserShimInvocation(argv0 string) bool {
	base := strings.ToLower(filepath.Base(strings.TrimSpace(argv0)))
	return base == "agent-browser" || base == "agent-browser.exe"
}

// EnsureBrowserShim places an agent-browser link in dir pointing at the current podgents executable.
func EnsureBrowserShim(dir, executable string) (string, error) {
	if strings.TrimSpace(dir) == "" || strings.TrimSpace(executable) == "" {
		return "", errors.New("shim directory and executable are required")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	name := "agent-browser"
	if runtime.GOOS == "windows" {
		name = "agent-browser.exe"
	}
	target := filepath.Join(dir, name)
	if executableInfo, err := os.Stat(executable); err == nil {
		if targetInfo, targetErr := os.Stat(target); targetErr == nil && os.SameFile(executableInfo, targetInfo) {
			return dir, nil
		}
	}
	_ = os.Remove(target)
	if runtime.GOOS == "windows" {
		if err := os.Link(executable, target); err == nil {
			return dir, nil
		}
		return dir, copyExecutable(executable, target)
	}
	if err := os.Symlink(executable, target); err != nil {
		return "", err
	}
	return dir, nil
}

// ResolveRealBrowserBinary finds the real agent-browser binary while refusing to recurse into the shim itself.
func ResolveRealBrowserBinary(explicit, pathEnv string) (string, error) {
	return resolveRealNamedBinary("agent-browser", EnvRealBrowserBin, explicit, pathEnv)
}

func resolveRealNamedBinary(baseName, envVarName, explicit, pathEnv string) (string, error) {
	selfPath, _ := os.Executable()
	selfInfo, _ := os.Stat(selfPath)
	isSelf := func(candidate string) bool {
		if candidate == "" {
			return true
		}
		info, err := os.Stat(candidate)
		if err != nil {
			return false
		}
		if info.IsDir() {
			return true
		}
		if selfInfo != nil && os.SameFile(selfInfo, info) {
			return true
		}
		return false
	}

	if trimmed := strings.TrimSpace(explicit); trimmed != "" {
		if !filepath.IsAbs(trimmed) {
			return "", fmt.Errorf("%s must be an absolute path", envVarName)
		}
		if isSelf(trimmed) {
			return "", fmt.Errorf("%s resolves to the shim itself", envVarName)
		}
		if _, err := os.Stat(trimmed); err != nil {
			return "", fmt.Errorf("%s binary missing at %s", baseName, trimmed)
		}
		return trimmed, nil
	}

	names := []string{baseName}
	if runtime.GOOS == "windows" {
		names = []string{baseName + ".exe", baseName}
	}
	for _, dir := range filepath.SplitList(pathEnv) {
		if strings.TrimSpace(dir) == "" {
			continue
		}
		for _, name := range names {
			candidate := filepath.Join(dir, name)
			info, err := os.Stat(candidate)
			if err != nil || info.IsDir() || isSelf(candidate) {
				continue
			}
			if runtime.GOOS != "windows" && info.Mode()&0o111 == 0 {
				continue
			}
			return candidate, nil
		}
	}
	return "", fmt.Errorf("real %s binary not found on PATH", baseName)
}

// AnalyzeBrowserArgs inspects agent-browser arguments and environment variables to determine
// whether a visible headed browser window will be opened or brought to the foreground.
func AnalyzeBrowserArgs(args []string, getenv func(string) string) BrowserCommandAnalysis {
	out := BrowserCommandAnalysis{AppName: "Browser"}
	var positionals []string
	headedExplicit := false
	afterDoubleDash := false

	for i := 0; i < len(args); i++ {
		arg := args[i]
		if afterDoubleDash {
			positionals = append(positionals, arg)
			continue
		}
		if arg == "--" {
			afterDoubleDash = true
			continue
		}
		if arg == "-h" || arg == "--help" || arg == "-V" || arg == "--version" {
			return BrowserCommandAnalysis{Command: out.Command, AppName: out.AppName}
		}
		if !strings.HasPrefix(arg, "-") || arg == "-" {
			if out.Command == "" {
				out.Command = strings.TrimSpace(arg)
			} else {
				positionals = append(positionals, arg)
			}
			continue
		}

		name, value, inline := strings.Cut(arg, "=")
		switch name {
		case "--headed":
			headedExplicit = true
			if inline {
				out.Headed = parseTruthyFlag(value)
			} else if i+1 < len(args) && isBoolLiteral(args[i+1]) {
				i++
				out.Headed = parseTruthyFlag(args[i])
			} else {
				out.Headed = true
			}
			continue
		case "--json":
			out.JSONOutput = !inline || parseTruthyFlag(value)
			continue
		case "--engine":
			var engine string
			if inline {
				engine = strings.TrimSpace(value)
			} else if i+1 < len(args) {
				i++
				engine = strings.TrimSpace(args[i])
			}
			if label := browserEngineLabel(engine); label != "" {
				out.AppName = label
			}
			continue
		}
		if browserValueFlags[name] && !inline && i+1 < len(args) {
			i++
		}
	}

	if getenv != nil && !headedExplicit {
		if parseTruthyFlag(getenv("AGENT_BROWSER_HEADED")) {
			out.Headed = true
		}
		if out.AppName == "Browser" {
			if label := browserEngineLabel(getenv("AGENT_BROWSER_ENGINE")); label != "" {
				out.AppName = label
			}
		}
	}

	if !out.Headed || out.Command == "" || browserBackgroundCommands[out.Command] {
		return out
	}

	out.RequiresForeground = true
	if (out.Command == "open" || out.Command == "goto" || out.Command == "navigate") && len(positionals) > 0 {
		out.Reason = formatBrowserTargetReason(out.Command, positionals[0])
	}
	return out
}

func isBoolLiteral(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "true", "false", "1", "0", "yes", "no", "on", "off":
		return true
	default:
		return false
	}
}

func browserEngineLabel(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "firefox":
		return "Firefox"
	case "chrome", "chromium":
		return "Chrome"
	case "safari":
		return "Safari"
	default:
		return ""
	}
}

func formatBrowserTargetReason(command, rawURL string) string {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return command
	}
	candidate := trimmed
	if !strings.Contains(candidate, "://") {
		candidate = "https://" + candidate
	}
	if parsed, err := url.Parse(candidate); err == nil && parsed.Hostname() != "" {
		return parsed.Hostname()
	}
	return trimmed
}

// RunBrowserShim executes the intercepted `agent-browser` invocation and enforces foreground
// approval whenever headed mode is requested.
func RunBrowserShim(args []string) int {
	realBin, err := ResolveRealBrowserBinary(os.Getenv(EnvRealBrowserBin), os.Getenv("PATH"))
	if err != nil {
		fmt.Fprintf(os.Stderr, "agent-browser shim: %v\n", err)
		return 1
	}

	client, err := ClientFromEnv(os.Getenv)
	if err != nil || client == nil {
		return execReal(realBin, args)
	}

	analysis := AnalyzeBrowserArgs(args, os.Getenv)
	if !analysis.RequiresForeground {
		return execReal(realBin, args)
	}

	ownerID := strings.TrimSpace(os.Getenv(EnvOwner))
	leaseID := strings.TrimSpace(os.Getenv(EnvLease))
	agentID := firstEnv(os.Getenv, EnvAgentID, "PODGENTS_AGENT_ID")
	agentName := firstEnv(os.Getenv, EnvAgentName, "PODGENTS_AGENT_NAME")
	topicID := firstEnv(os.Getenv, EnvTopicID, "PODGENTS_TOPIC_ID")
	topicTitle := firstEnv(os.Getenv, EnvTopicTitle, "PODGENTS_TOPIC_TITLE")

	sigCtx, stopSignals := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSignals()

	if leaseID != "" || ownerID != "" {
		checkCtx, cancel := context.WithTimeout(sigCtx, 4*time.Second)
		checked, checkErr := client.CheckTarget(checkCtx, CheckRequest{
			LeaseID:   leaseID,
			OwnerID:   ownerID,
			App:       analysis.AppName,
			Command:   analysis.Command,
			Reason:    analysis.Reason,
			Heartbeat: true,
		})
		cancel()
		if checkErr == nil {
			if checked.Revoked {
				writeBrowserError(analysis, "FOREGROUND_REVOKED",
					"Foreground control was reclaimed by the user. Pause and ask before opening a headed browser window again.")
				return 1
			}
			if checked.Active {
				return runWithHeartbeat(sigCtx, client, checked.LeaseID, ownerID, realBin, args)
			}
		}
	}

	acqCtx, cancelAcq := context.WithTimeout(sigCtx, defaultAcquireTimeout+10*time.Second)
	defer cancelAcq()
	acq, acqErr := client.Acquire(acqCtx, AcquireRequest{
		App:        analysis.AppName,
		Reason:     analysis.Reason,
		Command:    analysis.Command,
		OwnerID:    ownerID,
		AgentID:    agentID,
		AgentName:  agentName,
		TopicID:    topicID,
		TopicTitle: topicTitle,
		TimeoutMs:  defaultAcquireTimeout.Milliseconds(),
		TTLMs:      defaultLeaseTTL.Milliseconds(),
	})
	if acqErr != nil {
		writeBrowserError(analysis, "FOREGROUND_UNAVAILABLE",
			fmt.Sprintf("Unable to request foreground approval: %v", acqErr))
		return 1
	}
	if !acq.OK {
		code := acq.Code
		if code == "" {
			code = "FOREGROUND_DENIED"
		}
		msg := acq.Message
		if msg == "" {
			msg = "Foreground request was not approved."
		}
		writeBrowserError(analysis, code, msg)
		return 1
	}

	if !acq.Reused && acq.LeaseID != "" {
		defer func() {
			relCtx, cancelRel := context.WithTimeout(context.Background(), releaseTimeout)
			defer cancelRel()
			restore := true
			_, _ = client.Release(relCtx, ReleaseRequest{LeaseID: acq.LeaseID, Restore: &restore})
		}()
	}

	return runWithHeartbeat(sigCtx, client, acq.LeaseID, ownerID, realBin, args)
}

func writeBrowserError(analysis BrowserCommandAnalysis, code, message string) {
	if analysis.JSONOutput {
		encoded, _ := json.Marshal(map[string]any{
			"success": false,
			"error":   fmt.Sprintf("%s: %s", code, message),
			"code":    code,
		})
		_, _ = fmt.Fprintln(os.Stdout, string(encoded))
		return
	}
	_, _ = fmt.Fprintf(os.Stderr, "%s: %s\n", code, message)
}
