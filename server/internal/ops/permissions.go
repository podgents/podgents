package ops

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/podgents/podgents/server/internal/sqlkit"
)

// Ops actions cover infrastructure and application operations, plus management of a guarded
// project. Both the Go predicate and the SQL filter read these slices so they stay in sync.
var (
	opsPermissionPrefixes = []string{"infra.", "app."}
	opsPermissionPoints   = []string{"collab.project.manage"}
)

// IsOpsPermissionPoint reports whether a permission point operates a guarded object.
func IsOpsPermissionPoint(point string) bool {
	for _, prefix := range opsPermissionPrefixes {
		if strings.HasPrefix(point, prefix) {
			return true
		}
	}
	return slices.Contains(opsPermissionPoints, point)
}

// opsPointSQL narrows a query to the ops permission points declared above.
func opsPointSQL(alias string) string {
	conds := make([]string, 0, len(opsPermissionPrefixes)+len(opsPermissionPoints))
	for _, prefix := range opsPermissionPrefixes {
		conds = append(conds, fmt.Sprintf("%s.permission_point LIKE '%s%%'", alias, prefix))
	}
	for _, point := range opsPermissionPoints {
		conds = append(conds, fmt.Sprintf("%s.permission_point = '%s'", alias, point))
	}
	return "(" + strings.Join(conds, " OR ") + ")"
}

// IsValidObjectKind reports whether kind is a supported assignable object kind.
func IsValidObjectKind(kind string) bool {
	switch kind {
	case ObjectMachine, ObjectCluster, ObjectEnvironment, ObjectApp, ObjectProject:
		return true
	default:
		return false
	}
}

// RelevantPermissionsForKind returns the curated permission points that govern
// autonomous maintenance on a given object kind.
func RelevantPermissionsForKind(kind string) []string {
	switch kind {
	case ObjectMachine:
		return []string{
			"infra.read",
			"infra.alert.respond",
			"infra.machine.collector.configure",
			"infra.machine.update",
			"infra.machine.shell",
			"infra.machine.rename",
		}
	case ObjectCluster:
		return []string{
			"infra.read",
			"infra.alert.respond",
			"infra.node.manage",
			"infra.cluster.pod_exec",
			"infra.cluster.adopt",
			"infra.cluster.create",
		}
	case ObjectEnvironment:
		return []string{
			"infra.read",
			"infra.alert.respond",
			"infra.environment.manage",
			"infra.ingress.manage",
			"infra.cert.manage",
		}
	case ObjectApp:
		return []string{
			"app.read",
			"app.logs.read",
			"app.metrics.read",
			"infra.alert.respond",
			"app.instance.restart",
			"app.instance.scale",
			"app.config.save",
			"app.release.deploy",
			"app.release.rollback",
			"app.release.retry_failed",
		}
	case ObjectProject:
		return []string{
			"collab.project.read",
			"collab.project.manage",
			"infra.alert.respond",
			"app.read",
			"app.logs.read",
			"app.instance.restart",
			"app.instance.scale",
			"app.release.rollback",
		}
	default:
		return nil
	}
}

func readScopeExpr(alias string, scope *ReadScope, w *sqlkit.WhereBuilder) string {
	if scope == nil || (scope.AllowInfra && scope.AllowProject && scope.AllowAllApps) {
		return ""
	}
	var branches []string
	if scope.AllowInfra {
		branches = append(branches, fmt.Sprintf("%s.object_kind NOT IN ('app', 'project')", alias))
	}
	if scope.AllowProject {
		branches = append(branches, fmt.Sprintf("%s.object_kind = 'project'", alias))
	}
	if scope.AllowAllApps {
		branches = append(branches, fmt.Sprintf("%s.object_kind = 'app'", alias))
	} else if len(scope.AllowedAppIDs) > 0 {
		placeholder := w.AddArg(scope.AllowedAppIDs)
		branches = append(branches, fmt.Sprintf("(%s.object_kind = 'app' AND %s.object_id::text = ANY(%s::text[]))", alias, alias, placeholder))
	}
	if len(branches) == 0 {
		return "false"
	}
	return "(" + strings.Join(branches, " OR ") + ")"
}

func addReadScopeCond(alias string, scope *ReadScope, w *sqlkit.WhereBuilder) {
	if expr := readScopeExpr(alias, scope, w); expr != "" {
		w.And(expr)
	}
}

func normalizeSeverities(in []string) []string {
	if len(in) == 0 {
		return []string{"critical", "warning"}
	}
	allowed := map[string]bool{"critical": true, "warning": true, "info": true}
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, s := range in {
		s = strings.ToLower(strings.TrimSpace(s))
		if allowed[s] && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	if len(out) == 0 {
		return []string{"critical", "warning"}
	}
	return out
}

func filterRelevantPermissions(relevant, granted []string) []string {
	if len(relevant) == 0 || len(granted) == 0 {
		return []string{}
	}
	set := make(map[string]bool, len(granted))
	for _, p := range granted {
		set[p] = true
	}
	out := make([]string, 0, len(relevant))
	for _, p := range relevant {
		if set[p] {
			out = append(out, p)
		}
	}
	return out
}

func nullableUUID(raw string) any {
	if _, err := uuid.Parse(raw); err == nil {
		return raw
	}
	return nil
}

func alertSeverityRank(severity string) int {
	switch strings.ToLower(strings.TrimSpace(severity)) {
	case "critical":
		return 3
	case "warning":
		return 2
	case "info":
		return 1
	default:
		return 0
	}
}

func formatFloat(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}

func nonEmpty(values ...string) string {
	for _, v := range values {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func nonNilMap(m map[string]any) map[string]any {
	if m == nil {
		return map[string]any{}
	}
	return m
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return s
	}
	count := 0
	for i := range s {
		if count == maxRunes {
			return s[:i]
		}
		count++
	}
	return s
}

func firstLine(text string) string {
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(strings.TrimLeft(line, "#*- "))
		if trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func truncateSummary(text string, maxRunes int) string {
	trimmed := strings.TrimSpace(text)
	if cut := truncateRunes(trimmed, maxRunes); len(cut) < len(trimmed) {
		return strings.TrimSpace(cut) + "…"
	}
	return trimmed
}
