package daemoncli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/podgents/podgents/daemon/internal/config"
	"github.com/podgents/podgents/daemon/internal/controlplane"
	"github.com/podgents/podgents/daemon/internal/ledger"
	"github.com/podgents/podgents/daemon/internal/lifecycle"
	"github.com/podgents/podgents/daemon/internal/registration"
	"github.com/podgents/podgents/daemon/internal/selfcheck"
	"github.com/podgents/podgents/daemon/internal/tools"
)

func runStatus(args []string) error {
	flags := flag.NewFlagSet("status", flag.ContinueOnError)
	configPath := flags.String("config", config.DefaultConfigPath(), "path to daemon config YAML")
	dataDir := flags.String("data-dir", "", "daemon data dir (overrides config)")
	if err := flags.Parse(args); err != nil {
		return err
	}
	cfg, _, err := loadConfig(*configPath, *dataDir)
	if err != nil {
		return err
	}
	metadata, err := lifecycle.ReadMetadata(cfg.DataDir)
	if err != nil {
		return err
	}
	store := registration.New(cfg.DataDir)
	items, err := store.Load()
	if err != nil {
		return err
	}
	entries, err := ledger.New(cfg.DataDir).Read(200)
	if err != nil {
		return err
	}
	recent := make([]map[string]any, 0, 5)
	recentRegistrations := make([]map[string]any, 0, 3)
	for index := len(entries) - 1; index >= 0; index-- {
		entry := entries[index]
		if strings.HasPrefix(entry.Kind, "tool.run.") && len(recent) < 5 {
			item := map[string]any{
				"at": entry.At, "kind": entry.Kind, "run_id": entry.RunID,
				"workspace_id": entry.WorkspaceID, "tool": entry.Tool, "state": entry.State,
			}
			if entry.Usage != nil {
				item["usage"] = entry.Usage
			}
			recent = append(recent, item)
		}
		if strings.HasPrefix(entry.Kind, "registration.") && len(recentRegistrations) < 3 {
			item := map[string]any{
				"at": entry.At, "kind": entry.Kind, "workspace_id": entry.WorkspaceID,
				"state": entry.State, "detail": entry.Detail,
			}
			recentRegistrations = append(recentRegistrations, item)
		}
		if len(recent) >= 5 && len(recentRegistrations) >= 3 {
			break
		}
	}

	registrations := registration.Redacted(items)
	running := lifecycle.Running(cfg.DataDir)
	response := map[string]any{
		"running":              running,
		"device_id":            config.DeviceID(),
		"data_dir":             cfg.DataDir,
		"registrations":        registrations,
		"recent_runs":          recent,
		"recent_registrations": recentRegistrations,
		"ledger_path":          filepath.Join(cfg.DataDir, "runs.jsonl"),
		"host_lock":            lifecycle.InspectHost(cfg.DataDir),
	}
	if metadata != nil {
		response["instance"] = metadata
	}
	if !running {
		response["reason"] = "not_running"
	}
	if len(registrations) == 0 {
		response["note"] = "no workspace registrations; run podgents daemon enroll with a connect token"
	}
	writeJSON(response)
	return nil
}

func runTools(args []string) error {
	flags := flag.NewFlagSet("tools", flag.ContinueOnError)
	configPath := flags.String("config", config.DefaultConfigPath(), "path to daemon config YAML")
	dataDir := flags.String("data-dir", "", "daemon data dir (overrides config)")
	verify := flags.Bool("verify", false, "run one real start/append/resume per installed tool (incurs model usage)")
	timeout := flags.Duration("timeout", 5*time.Minute, "per-tool verification timeout")
	model := flags.String("model", "", "model override for verification")
	onlyTool := flags.String("tool", "", "verify only one tool: claude-code, codex, pi, qoder or cursor")
	if err := flags.Parse(args); err != nil {
		return err
	}
	cfg, _, err := loadConfig(*configPath, *dataDir)
	if err != nil {
		return err
	}
	tools.DefaultPathResolver().InheritProcessPath()
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()
	detector := newDetector(cfg)
	detections := detector.DetectAll(ctx)
	response := map[string]any{
		"tools":  detections,
		"matrix": tools.Summary(detections),
	}
	if *verify {
		registry := newRegistry(cfg)
		verification := make([]selfcheck.Evidence, 0, len(detections))
		for _, detection := range detections {
			if *onlyTool != "" && string(detection.Tool) != *onlyTool {
				continue
			}
			if !detection.Installed {
				continue
			}
			if detection.Authenticated != nil && !*detection.Authenticated {
				verification = append(verification, selfcheck.Evidence{
					Tool: string(detection.Tool), Version: detection.Version,
					Authenticated: detection.Authenticated,
					Error:         "tool_not_authenticated",
					Note:          "工具未登录：不执行真实调用；请先在该机器上完成登录",
				})
				continue
			}
			verification = append(verification, selfcheck.Verify(ctx, registry, detection, *model,
				filepath.Join(cfg.DataDir, "verify"), filepath.Join(cfg.DataDir, "logs"), *timeout))
		}
		response["verification"] = verification
		response["verification_note"] = "真实执行会产生模型调用费用；结果只保留事件计数、用量与摘要"
	}
	writeJSON(response)
	return nil
}

func runEnroll(args []string) error {
	flags := flag.NewFlagSet("enroll", flag.ContinueOnError)
	configPath := flags.String("config", config.DefaultConfigPath(), "path to daemon config YAML")
	dataDir := flags.String("data-dir", "", "daemon data dir (overrides config)")
	server := flags.String("server", "", "control plane base URL")
	connectToken := flags.String("token", "", "one-time connect token from the control plane")
	name := flags.String("name", "", "machine display name (default: hostname)")
	if err := flags.Parse(args); err != nil {
		return err
	}
	// The desktop app passes the one-time token through the environment so it never appears in
	// the process list; a manual enrollment can keep using the flag.
	if strings.TrimSpace(*connectToken) == "" {
		*connectToken = strings.TrimSpace(os.Getenv("PODGENTS_DAEMON_CONNECT_TOKEN"))
	}
	if strings.TrimSpace(*server) == "" || strings.TrimSpace(*connectToken) == "" {
		return errors.New("usage: podgents daemon enroll --server <url> --token <connect-token> [--name <machine>]")
	}
	cfg, _, err := loadConfig(*configPath, *dataDir)
	if err != nil {
		return err
	}
	hostname, _ := os.Hostname()
	if strings.TrimSpace(*name) == "" {
		*name = hostname
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	client := controlplane.New(*server, "", cfg.ToolTimeout)
	hostID, err := config.EnsureHostID(cfg.DataDir)
	if err != nil {
		hostID = ""
	}
	response, err := client.Enroll(ctx, controlplane.EnrollRequest{
		Token:         strings.TrimSpace(*connectToken),
		Name:          *name,
		Hostname:      hostname,
		OS:            runtime.GOOS,
		Arch:          runtime.GOARCH,
		DaemonVersion: version,
		Capacity:      cfg.Capacity,
		HostID:        hostID,
		DeviceID:      config.DeviceID(),
	})
	if err != nil {
		return describeEnrollError(err)
	}
	store := registration.New(cfg.DataDir)
	item := registration.Registration{
		WorkspaceID:              response.WorkspaceID,
		MachineID:                response.MachineID,
		ControlPlaneURL:          strings.TrimRight(*server, "/"),
		MachineToken:             response.MachineToken,
		EnrolledAt:               time.Now().UTC(),
		HeartbeatIntervalSeconds: response.HeartbeatIntervalSeconds,
		State:                    "active",
	}
	if err := store.Upsert(item); err != nil {
		return err
	}
	_ = ledger.New(cfg.DataDir).Append(ledger.Entry{
		Kind: ledger.KindRegistrationEnrolled, WorkspaceID: item.WorkspaceID,
		MachineID: item.MachineID, State: "active",
		Detail: map[string]any{"control_plane_url": item.ControlPlaneURL, "name": *name},
	})
	writeJSON(map[string]any{
		"enrolled":                   true,
		"workspace_id":               item.WorkspaceID,
		"machine_id":                 item.MachineID,
		"control_plane_url":          item.ControlPlaneURL,
		"heartbeat_interval_seconds": item.HeartbeatIntervalSeconds,
		"data_dir":                   cfg.DataDir,
		"token_configured":           item.MachineToken != "",
		"note":                       "机器凭据只保存在本机 0600 文件；运行 podgents daemon run 开始心跳",
	})
	return nil
}

// describeEnrollError turns enrollment failures into actionable reasons without echoing the token.
func describeEnrollError(err error) error {
	var contractErr *controlplane.Error
	if errors.As(err, &contractErr) {
		reason, _ := contractErr.Details["reason"].(string)
		switch reason {
		case "connect_token_used":
			return errors.New("接入指令已使用：请让管理员重新生成，不能在同一指令上重试")
		case "connect_token_expired":
			return errors.New("接入指令已过期：请让管理员重新生成")
		case "connect_token_invalid":
			return errors.New("接入指令无效：请确认令牌完整且属于目标空间")
		default:
			return fmt.Errorf("接入失败（%s http %d）：%s", contractErr.Code, contractErr.Status, reason)
		}
	}
	return fmt.Errorf("接入失败：%w", err)
}

func runUnenroll(args []string) error {
	flags := flag.NewFlagSet("unenroll", flag.ContinueOnError)
	configPath := flags.String("config", config.DefaultConfigPath(), "path to daemon config YAML")
	dataDir := flags.String("data-dir", "", "daemon data dir (overrides config)")
	workspaceID := flags.String("workspace", "", "workspace id to remove from this machine")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(*workspaceID) == "" {
		return errors.New("usage: podgents daemon unenroll --workspace <workspace-id>")
	}
	cfg, _, err := loadConfig(*configPath, *dataDir)
	if err != nil {
		return err
	}
	store := registration.New(cfg.DataDir)
	items, err := store.Load()
	if err != nil {
		return err
	}
	found := false
	for _, item := range items {
		if item.WorkspaceID == *workspaceID {
			found = true
		}
	}
	if err := store.Remove(*workspaceID); err != nil {
		return err
	}
	if found {
		_ = ledger.New(cfg.DataDir).Append(ledger.Entry{
			Kind: ledger.KindRegistrationUnenrolled, WorkspaceID: *workspaceID, State: "removed",
			Detail: map[string]any{"note": "本机不再心跳；服务端登记仍由管理员解绑"},
		})
	}
	writeJSON(map[string]any{
		"workspace_id": *workspaceID,
		"removed":      found,
		"data_dir":     cfg.DataDir,
		"note":         "其他空间登记不受影响；服务端机器记录需管理员 revoke 才会标记解绑",
	})
	return nil
}
