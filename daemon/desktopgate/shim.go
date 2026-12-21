package desktopgate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
)

// RunShim executes the intercepted `agent-desktop` invocation and returns its exit code.
func RunShim(args []string) int {
	realBin, err := ResolveRealBinary(os.Getenv(EnvRealBin), os.Getenv("PATH"))
	if err != nil {
		writeEnvelopeError(os.Stdout, "", "BINARY_NOT_FOUND", err.Error())
		return 1
	}

	client, err := ClientFromEnv(os.Getenv)
	if err != nil || client == nil {
		return execReal(realBin, args)
	}

	analysis := AnalyzeArgsWithEnv(args, os.Getenv)
	if !analysis.RequiresForeground {
		return execReal(realBin, args)
	}
	ResolveRefTarget(&analysis, os.Getenv)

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
			LeaseID:     leaseID,
			OwnerID:     ownerID,
			App:         analysis.AppName,
			WindowID:    analysis.WindowID,
			WindowTitle: analysis.WindowTitle,
			Command:     analysis.Command,
			Reason:      analysis.Reason,
			Heartbeat:   true,
		})
		cancel()
		if checkErr == nil {
			if checked.Revoked {
				writeEnvelopeError(os.Stdout, analysis.Command, "FOREGROUND_REVOKED",
					"Foreground control was reclaimed by the user. Pause and ask before requesting foreground access again.")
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
		App:         analysis.AppName,
		WindowID:    analysis.WindowID,
		WindowTitle: analysis.WindowTitle,
		Reason:      analysis.Reason,
		Command:     analysis.Command,
		OwnerID:     ownerID,
		AgentID:     agentID,
		AgentName:   agentName,
		TopicID:     topicID,
		TopicTitle:  topicTitle,
		TimeoutMs:   defaultAcquireTimeout.Milliseconds(),
		TTLMs:       defaultLeaseTTL.Milliseconds(),
	})
	if acqErr != nil {
		// If the bridge became unreachable because the desktop shell restarted, refuse foreground theft.
		writeEnvelopeError(os.Stdout, analysis.Command, "FOREGROUND_UNAVAILABLE",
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
		writeEnvelopeError(os.Stdout, analysis.Command, code, msg)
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

func firstEnv(getenv func(string) string, keys ...string) string {
	for _, key := range keys {
		if val := strings.TrimSpace(getenv(key)); val != "" {
			return val
		}
	}
	return ""
}

func runWithHeartbeat(ctx context.Context, client *Client, leaseID, ownerID, realBin string, args []string) int {
	if leaseID == "" {
		return execReal(realBin, args)
	}
	done := make(chan struct{})
	defer close(done)
	go func() {
		ticker := time.NewTicker(heartbeatInterval)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ctx.Done():
				return
			case <-ticker.C:
				hbCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
				_, _ = client.Check(hbCtx, leaseID, ownerID, "", true)
				cancel()
			}
		}
	}()
	return execReal(realBin, args)
}

// ResolveRealBinary finds the real agent-desktop binary while refusing to recurse into the shim itself.
func ResolveRealBinary(explicit, pathEnv string) (string, error) {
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
			return "", errors.New("PODGENTS_REAL_AGENT_DESKTOP must be an absolute path")
		}
		if isSelf(trimmed) {
			return "", errors.New("PODGENTS_REAL_AGENT_DESKTOP resolves to the shim itself")
		}
		if _, err := os.Stat(trimmed); err != nil {
			return "", fmt.Errorf("agent-desktop binary missing at %s", trimmed)
		}
		return trimmed, nil
	}

	names := []string{"agent-desktop"}
	if runtime.GOOS == "windows" {
		names = []string{"agent-desktop.exe", "agent-desktop"}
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
	return "", errors.New("real agent-desktop binary not found on PATH")
}

func execReal(realBin string, args []string) int {
	cmd := exec.Command(realBin, args...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return exitErr.ExitCode()
		}
		fmt.Fprintf(os.Stderr, "agent-desktop shim: %v\n", err)
		return 1
	}
	return 0
}

func writeEnvelopeError(w io.Writer, command, code, message string) {
	envelope := map[string]any{
		"ok":      false,
		"command": command,
		"error": map[string]any{
			"code":    code,
			"message": message,
		},
	}
	encoded, _ := json.Marshal(envelope)
	_, _ = fmt.Fprintln(w, string(encoded))
}
