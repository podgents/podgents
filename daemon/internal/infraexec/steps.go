package infraexec

import (
	"context"
	"strings"

	"github.com/podgents/podgents/daemon/internal/controlplane"
)

// progressFunc reports stage progress and renews the lease.
type progressFunc func(stage, message string, attributes map[string]any)

// orNoop returns a no-op progress callback when progress is nil.
func orNoop(progress progressFunc) progressFunc {
	if progress == nil {
		return func(string, string, map[string]any) {}
	}
	return progress
}

// stepExecutor runs a single step. All steps are idempotent and reentrant: retries re-check current state.
type stepExecutor struct {
	opts Options
}

// run dispatches by step name. Unknown steps fail rather than defaulting to success.
func (e *stepExecutor) run(ctx context.Context, step *controlplane.InfraStep,
	progress progressFunc) (StepOutcome, *Failure) {
	if progress == nil {
		progress = func(string, string, map[string]any) {}
	}
	switch step.Name {
	case "precheck":
		return e.precheck(ctx, step, progress)
	case "install_control_plane":
		return e.installControlPlane(ctx, step, progress)
	case "init_cluster":
		return e.initCluster(ctx, step, progress)
	case "join_node":
		return e.joinNode(ctx, step, progress)
	case "install_ingress":
		return e.installIngress(ctx, step, progress)
	case "verify_cluster":
		return e.verifyCluster(ctx, step, progress)
	case "apply_control_plane_rbac":
		return e.applyControlPlaneRBAC(ctx, step, progress)
	case "destroy_cluster":
		return e.destroyCluster(ctx, step, progress)
	case "uninstall_node":
		return e.uninstallNode(ctx, step, progress)
	default:
		return StepOutcome{}, &Failure{
			Stage: step.Name, Code: "unsupported_step",
			Message: "本机执行器不支持步骤 " + step.Name + "；支持的步骤：precheck、install_control_plane、init_cluster、join_node、install_ingress、verify_cluster、apply_control_plane_rbac、destroy_cluster、uninstall_node",
		}
	}
}

// stringParam reads a string parameter.
func stringParam(params map[string]any, key string) string {
	if params == nil {
		return ""
	}
	value, _ := params[key].(string)
	return strings.TrimSpace(value)
}

// boolParam reads a boolean parameter.
func boolParam(params map[string]any, key string) bool {
	value, _ := params[key].(bool)
	return value
}

// intParam reads an integer parameter; JSON decodes numbers as float64.
func intParam(params map[string]any, key string) (int, bool) {
	raw, ok := params[key]
	if !ok {
		return 0, false
	}
	switch typed := raw.(type) {
	case float64:
		return int(typed), true
	case int:
		return typed, true
	case int64:
		return int(typed), true
	default:
		return 0, false
	}
}

// stringList reads a string array parameter.
func stringList(params map[string]any, key string) []string {
	raw, ok := params[key]
	if !ok {
		return nil
	}
	items, ok := raw.([]any)
	if !ok {
		if values, ok := raw.([]string); ok {
			return values
		}
		return nil
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		if value, ok := item.(string); ok && value != "" {
			out = append(out, value)
		}
	}
	return out
}

// intList reads an integer array parameter.
func intList(params map[string]any, key string) []int {
	raw, ok := params[key]
	if !ok {
		return nil
	}
	items, ok := raw.([]any)
	if !ok {
		return nil
	}
	out := make([]int, 0, len(items))
	for _, item := range items {
		switch typed := item.(type) {
		case float64:
			out = append(out, int(typed))
		case int:
			out = append(out, typed)
		}
	}
	return out
}

// mapParam reads an object parameter.
func mapParam(params map[string]any, key string) map[string]any {
	if params == nil {
		return map[string]any{}
	}
	value, _ := params[key].(map[string]any)
	if value == nil {
		return map[string]any{}
	}
	return value
}
