package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/podgents/podgents/cli/internal/cli"
	"github.com/podgents/podgents/daemon/desktopgate"
)

// Local desktop foreground lease commands: let agents request a single approval for a multi-step
// foreground workflow and automatically switch focus back to the user's previous app on release.

func runDesktopForegroundRequest(inv *invocation) int {
	client, err := desktopgate.ClientFromEnv(inv.env)
	if err != nil {
		return inv.out.Error(&cli.LocalError{Err: err})
	}
	if client == nil {
		return inv.out.Error(&cli.LocalError{
			Err: errors.New("desktop foreground approval bridge is not active in this environment"),
		})
	}

	appName := strings.TrimSpace(inv.flags.String("app"))
	windowID := strings.TrimSpace(inv.flags.String("window-id"))
	windowTitle := strings.TrimSpace(inv.flags.String("title"))
	reason := strings.TrimSpace(inv.flags.String("reason"))
	if appName == "" && windowID == "" && windowTitle == "" {
		return inv.out.Error(&cli.UsageError{
			Code:    "cli.usage",
			Reason:  "missing_target",
			Message: "at least one of --app, --window-id, or --title is required",
		})
	}

	waitTimeout := inv.flags.Duration("wait-timeout")
	if waitTimeout <= 0 {
		waitTimeout = 120 * time.Second
	}
	ttl := inv.flags.Duration("ttl")
	if ttl <= 0 {
		ttl = 90 * time.Second
	}

	sigCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(sigCtx, waitTimeout+10*time.Second)
	defer cancel()

	firstEnvValue := func(keys ...string) string {
		for _, k := range keys {
			if v := strings.TrimSpace(inv.env(k)); v != "" {
				return v
			}
		}
		return ""
	}

	resp, err := client.Acquire(ctx, desktopgate.AcquireRequest{
		App:         appName,
		WindowID:    windowID,
		WindowTitle: windowTitle,
		Reason:      reason,
		Command:     "focus-window",
		OwnerID:     strings.TrimSpace(inv.env(desktopgate.EnvOwner)),
		AgentID:     firstEnvValue(desktopgate.EnvAgentID, "PODGENTS_AGENT_ID"),
		AgentName:   firstEnvValue(desktopgate.EnvAgentName, "PODGENTS_AGENT_NAME"),
		TopicID:     firstEnvValue(desktopgate.EnvTopicID, "PODGENTS_TOPIC_ID"),
		TopicTitle:  firstEnvValue(desktopgate.EnvTopicTitle, "PODGENTS_TOPIC_TITLE"),
		TimeoutMs:   waitTimeout.Milliseconds(),
		TTLMs:       ttl.Milliseconds(),
	})
	if err != nil {
		return inv.out.Error(&cli.LocalError{Err: err})
	}
	if !resp.OK {
		if inv.out.Format == "json" {
			inv.out.JSON(resp)
		} else {
			inv.out.TextLine("status: %s (%s)", resp.Status, resp.Message)
		}
		if resp.Status == "denied" {
			return cli.ExitRejected
		}
		return cli.ExitLocal
	}
	if inv.out.Format == "json" {
		inv.out.JSON(resp)
		return cli.ExitOK
	}
	inv.out.TextLine("lease_id: %s", resp.LeaseID)
	inv.out.TextLine("target_app: %s", resp.TargetApp)
	if resp.PreviousApp != "" {
		inv.out.TextLine("previous_app: %s", resp.PreviousApp)
	}
	return cli.ExitOK
}

func runDesktopForegroundRelease(inv *invocation) int {
	client, err := desktopgate.ClientFromEnv(inv.env)
	if err != nil {
		return inv.out.Error(&cli.LocalError{Err: err})
	}
	if client == nil {
		return inv.out.Error(&cli.LocalError{
			Err: errors.New("desktop foreground approval bridge is not active in this environment"),
		})
	}

	leaseID := strings.TrimSpace(inv.flags.String("lease"))
	if leaseID == "" {
		leaseID = strings.TrimSpace(inv.env(desktopgate.EnvLease))
	}
	ownerID := strings.TrimSpace(inv.env(desktopgate.EnvOwner))
	restore := !inv.flags.Bool("no-restore")

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	resp, err := client.Release(ctx, desktopgate.ReleaseRequest{
		LeaseID: leaseID,
		OwnerID: ownerID,
		Restore: &restore,
	})
	if err != nil {
		return inv.out.Error(&cli.LocalError{Err: err})
	}
	if inv.out.Format == "json" {
		inv.out.JSON(resp)
		return cli.ExitOK
	}
	if resp.Restored && resp.PreviousApp != "" {
		inv.out.TextLine("status: %s (returned to %s)", resp.Status, resp.PreviousApp)
	} else {
		inv.out.TextLine("status: %s", resp.Status)
	}
	return cli.ExitOK
}

func runDesktopForegroundStatus(inv *invocation) int {
	client, err := desktopgate.ClientFromEnv(inv.env)
	if err != nil {
		return inv.out.Error(&cli.LocalError{Err: err})
	}
	if client == nil {
		return inv.out.Error(&cli.LocalError{
			Err: errors.New("desktop foreground approval bridge is not active in this environment"),
		})
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	resp, err := client.Status(ctx)
	if err != nil {
		return inv.out.Error(&cli.LocalError{Err: err})
	}
	if inv.out.Format == "json" {
		inv.out.JSON(resp)
		return cli.ExitOK
	}
	inv.out.TextLine("require_approval: %t", resp.RequireApproval)
	if len(resp.State) == 0 {
		inv.out.TextLine("state: idle")
		return cli.ExitOK
	}
	inv.out.TextLine("state: %s", fmt.Sprint(resp.State["kind"]))
	if app, ok := resp.State["appName"].(string); ok && app != "" {
		inv.out.TextLine("app: %s", app)
	}
	return cli.ExitOK
}
