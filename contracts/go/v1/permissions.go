package v1

import (
	"fmt"
	"strings"
)

// This file freezes the permission points and the built-in role presets. There are only two axes, never mixed:
//
//  1. Direct user actions: the assigned role's permission set plus app grants. Custom roles store
//     their own points; built-in roles derive a preset from MinUserRole.
//  2. Agent use: first decide whether the user may use the agent (public/private), then enforce
//     the **user's own** grants on that agent; a grant may not exceed that user's own permissions and app
//     grants. A public agent shares only the eligibility to use it, not the
//     creator's or other users' grants.
//
// A one-off elevation grants only the single point needed for that action and is not persisted as
// a long-term permission.

// PermissionCategory is a permission category, matching the groups on the agent config page.
type PermissionCategory string

const (
	CategoryCollab         PermissionCategory = "collab"
	CategoryAppDelivery    PermissionCategory = "app_delivery"
	CategoryAppOps         PermissionCategory = "app_ops"
	CategoryInfrastructure PermissionCategory = "infrastructure"
	CategoryWorkspaceAdmin PermissionCategory = "workspace_admin"
)

// PermissionCategories is the display order of categories.
var PermissionCategories = []PermissionCategory{
	CategoryCollab, CategoryAppDelivery, CategoryAppOps, CategoryInfrastructure, CategoryWorkspaceAdmin,
}

// PermissionPoint is a single grantable operation.
type PermissionPoint string

const (
	// Collaboration
	PermTopicCreate    PermissionPoint = "collab.topic.create"
	PermTopicMessage   PermissionPoint = "collab.topic.message"
	PermTopicManage    PermissionPoint = "collab.topic.manage"
	PermSubtopicCreate PermissionPoint = "collab.subtopic.create"
	PermFileUpload     PermissionPoint = "collab.file.upload"
	PermFileDownload   PermissionPoint = "collab.file.download"
	// Projects, work groups, events, and stats.
	PermProjectRead      PermissionPoint = "collab.project.read"
	PermProjectManage    PermissionPoint = "collab.project.manage"
	PermWorkGroupManage  PermissionPoint = "collab.work_group.manage"
	PermAutomationManage PermissionPoint = "collab.automation.manage"
	PermEventRead        PermissionPoint = "collab.event.read"
	PermStatsRead        PermissionPoint = "collab.stats.read"

	// App delivery
	PermAppRead        PermissionPoint = "app.read"
	PermAppCreate      PermissionPoint = "app.create"
	PermAppBuild       PermissionPoint = "app.build"
	PermAppConfigSave  PermissionPoint = "app.config.save"
	PermAppRelease     PermissionPoint = "app.release.deploy"
	PermAppRollback    PermissionPoint = "app.release.rollback"
	PermAppRetryFailed PermissionPoint = "app.release.retry_failed"

	// App operations
	PermAppRestart PermissionPoint = "app.instance.restart"
	PermAppScale   PermissionPoint = "app.instance.scale"
	PermAppLogs    PermissionPoint = "app.logs.read"
	PermAppMetrics PermissionPoint = "app.metrics.read"

	// Infrastructure
	PermMachineConnect PermissionPoint = "infra.machine.connect"
	// PermLocalRuntime lets a member turn on the runtime bundled with the desktop app on their own computer.
	PermLocalRuntime          PermissionPoint = "infra.runtime.local"
	PermMachineRename         PermissionPoint = "infra.machine.rename"
	PermMachineCollector      PermissionPoint = "infra.machine.collector.configure"
	PermMachineVirtualDesktop PermissionPoint = "infra.machine.vdesktop.configure"
	PermMachineRevoke         PermissionPoint = "infra.machine.revoke"
	// PermMachineUpdate pushes the daemon version (including batch) and restarts the daemon on machines, an admin action.
	PermMachineUpdate PermissionPoint = "infra.machine.update"
	// PermMachineShell opens an interactive shell on a machine; the session is authorized at connect time and cannot be elevated.
	PermMachineShell PermissionPoint = "infra.machine.shell"
	// PermPodExec opens an interactive shell inside a cluster pod; same connect-time rule as machine shells.
	PermPodExec        PermissionPoint = "infra.cluster.pod_exec"
	PermClusterAdopt   PermissionPoint = "infra.cluster.adopt"
	PermClusterCreate  PermissionPoint = "infra.cluster.create"
	PermClusterDetach  PermissionPoint = "infra.cluster.detach"
	PermClusterDestroy PermissionPoint = "infra.cluster.destroy"
	PermNodeManage     PermissionPoint = "infra.node.manage"
	PermEnvManage      PermissionPoint = "infra.environment.manage"
	PermIngressManage  PermissionPoint = "infra.ingress.manage"
	PermCertManage     PermissionPoint = "infra.cert.manage"
	// PermAlertManage creates, updates, toggles, resets, and deletes alert rules, silences, and notification channels.
	PermAlertManage PermissionPoint = "infra.alert.manage"
	// PermAlertRespond acknowledges, unacknowledges, resolves, closes, and comments on alert events.
	PermAlertRespond PermissionPoint = "infra.alert.respond"
	// InfraRead grants read-only access to clusters, nodes, and environments.
	PermInfraRead PermissionPoint = "infra.read"

	// Workspace administration
	PermWorkspaceSettings PermissionPoint = "workspace.settings.update"
	// PermRepoRead is read-only access to the workspace repo catalog: members can see which repos agents have cloned.
	PermRepoRead       PermissionPoint = "workspace.repo.read"
	PermMemberInvite   PermissionPoint = "workspace.member.invite"
	PermMemberRemove   PermissionPoint = "workspace.member.remove"
	PermMemberGrantApp PermissionPoint = "workspace.member.grant_app"
	// PermMemberRole assigns a workspace role to a member within the assigner's own permission set.
	PermMemberRole PermissionPoint = "workspace.member.role"
	// PermRoleManage creates, edits and deletes custom roles without exceeding the caller's permissions.
	PermRoleManage       PermissionPoint = "workspace.role.manage"
	PermRoleTransfer     PermissionPoint = "workspace.role.transfer"
	PermWorkspaceDelete  PermissionPoint = "workspace.delete"
	PermConnectionManage PermissionPoint = "workspace.connection.manage"
	PermAgentManageAny   PermissionPoint = "workspace.agent.manage_any"
	PermSkillManage      PermissionPoint = "workspace.skill.manage"
	PermFieldDefine      PermissionPoint = "workspace.field.define"
	PermAuditRead        PermissionPoint = "workspace.audit.read"
)

// UserRole is a user's role within a workspace; it is not inherited across workspaces.
type UserRole string

const (
	RoleSuperAdmin UserRole = "superadmin"
	RoleAdmin      UserRole = "admin"
	RoleMember     UserRole = "member"
)

// PermissionSpec is the contract definition of a permission point.
type PermissionSpec struct {
	Point    PermissionPoint    `json:"point"`
	Category PermissionCategory `json:"category"`
	LabelKey string             `json:"label_key"`
	// AppScoped means a member acting directly must hold an app grant for that app.
	AppScoped bool `json:"app_scoped"`
	// MinUserRole is the minimum role for direct user action; members still pass the AppScoped check.
	MinUserRole UserRole `json:"min_user_role"`
	// Elevatable means an agent missing this point may request a one-off elevation.
	Elevatable bool `json:"elevatable"`
}

var permissionSpecs = []PermissionSpec{
	{PermTopicCreate, CategoryCollab, "perm.collab.topic_create", false, RoleMember, true},
	{PermTopicMessage, CategoryCollab, "perm.collab.topic_message", false, RoleMember, false},
	{PermTopicManage, CategoryCollab, "perm.collab.topic_manage", false, RoleMember, true},
	{PermSubtopicCreate, CategoryCollab, "perm.collab.subtopic_create", false, RoleMember, true},
	{PermFileUpload, CategoryCollab, "perm.collab.file_upload", false, RoleMember, false},
	{PermFileDownload, CategoryCollab, "perm.collab.file_download", false, RoleMember, false},
	{PermProjectRead, CategoryCollab, "perm.collab.project_read", false, RoleMember, false},
	{PermProjectManage, CategoryCollab, "perm.collab.project_manage", false, RoleMember, true},
	{PermWorkGroupManage, CategoryCollab, "perm.collab.work_group_manage", false, RoleMember, true},
	{PermAutomationManage, CategoryCollab, "perm.collab.automation_manage", false, RoleMember, true},
	{PermEventRead, CategoryCollab, "perm.collab.event_read", false, RoleMember, false},
	{PermStatsRead, CategoryCollab, "perm.collab.stats_read", false, RoleMember, false},

	{PermAppRead, CategoryAppDelivery, "perm.app.read", true, RoleMember, false},
	{PermAppCreate, CategoryAppDelivery, "perm.app.create", false, RoleMember, true},
	{PermAppBuild, CategoryAppDelivery, "perm.app.build", true, RoleMember, true},
	{PermAppConfigSave, CategoryAppDelivery, "perm.app.config_save", true, RoleMember, true},
	{PermAppRelease, CategoryAppDelivery, "perm.app.release", true, RoleMember, true},
	{PermAppRollback, CategoryAppDelivery, "perm.app.rollback", true, RoleMember, true},
	{PermAppRetryFailed, CategoryAppDelivery, "perm.app.retry_failed", true, RoleMember, true},

	{PermAppRestart, CategoryAppOps, "perm.app.restart", true, RoleMember, true},
	{PermAppScale, CategoryAppOps, "perm.app.scale", true, RoleMember, true},
	{PermAppLogs, CategoryAppOps, "perm.app.logs", true, RoleMember, false},
	{PermAppMetrics, CategoryAppOps, "perm.app.metrics", true, RoleMember, false},

	{PermLocalRuntime, CategoryInfrastructure, "perm.infra.runtime_local", false, RoleMember, false},
	{PermMachineConnect, CategoryInfrastructure, "perm.infra.machine_connect", false, RoleAdmin, true},
	{PermMachineRename, CategoryInfrastructure, "perm.infra.machine_rename", false, RoleAdmin, true},
	{PermMachineCollector, CategoryInfrastructure, "perm.infra.machine_collector", false, RoleAdmin, true},
	{PermMachineVirtualDesktop, CategoryInfrastructure, "perm.infra.machine_vdesktop", false, RoleAdmin, true},
	{PermMachineRevoke, CategoryInfrastructure, "perm.infra.machine_revoke", false, RoleAdmin, true},
	{PermMachineUpdate, CategoryInfrastructure, "perm.infra.machine_update", false, RoleAdmin, true},
	{PermMachineShell, CategoryInfrastructure, "perm.infra.machine_shell", false, RoleAdmin, false},
	{PermPodExec, CategoryInfrastructure, "perm.infra.cluster.pod_exec", false, RoleAdmin, false},
	{PermClusterAdopt, CategoryInfrastructure, "perm.infra.cluster_adopt", false, RoleAdmin, true},
	{PermClusterCreate, CategoryInfrastructure, "perm.infra.cluster_create", false, RoleAdmin, true},
	{PermClusterDetach, CategoryInfrastructure, "perm.infra.cluster_detach", false, RoleAdmin, true},
	{PermClusterDestroy, CategoryInfrastructure, "perm.infra.cluster_destroy", false, RoleAdmin, true},
	{PermNodeManage, CategoryInfrastructure, "perm.infra.node_manage", false, RoleAdmin, true},
	{PermEnvManage, CategoryInfrastructure, "perm.infra.environment_manage", false, RoleAdmin, true},
	{PermIngressManage, CategoryInfrastructure, "perm.infra.ingress_manage", false, RoleAdmin, true},
	{PermCertManage, CategoryInfrastructure, "perm.infra.cert_manage", false, RoleAdmin, true},
	{PermAlertManage, CategoryInfrastructure, "perm.infra.alert_manage", false, RoleAdmin, true},
	{PermAlertRespond, CategoryInfrastructure, "perm.infra.alert_respond", false, RoleMember, true},
	{PermInfraRead, CategoryInfrastructure, "perm.infra.read", false, RoleMember, false},

	{PermWorkspaceSettings, CategoryWorkspaceAdmin, "perm.workspace.settings", false, RoleSuperAdmin, true},
	{PermRepoRead, CategoryWorkspaceAdmin, "perm.workspace.repo_read", false, RoleMember, false},
	{PermMemberInvite, CategoryWorkspaceAdmin, "perm.workspace.member_invite", false, RoleAdmin, true},
	{PermMemberRemove, CategoryWorkspaceAdmin, "perm.workspace.member_remove", false, RoleAdmin, true},
	{PermMemberGrantApp, CategoryWorkspaceAdmin, "perm.workspace.member_grant_app", false, RoleAdmin, true},
	{PermMemberRole, CategoryWorkspaceAdmin, "perm.workspace.member_role", false, RoleAdmin, true},
	{PermRoleManage, CategoryWorkspaceAdmin, "perm.workspace.role_manage", false, RoleAdmin, true},
	{PermRoleTransfer, CategoryWorkspaceAdmin, "perm.workspace.role_transfer", false, RoleSuperAdmin, true},
	{PermWorkspaceDelete, CategoryWorkspaceAdmin, "perm.workspace.delete", false, RoleSuperAdmin, true},
	{PermConnectionManage, CategoryWorkspaceAdmin, "perm.workspace.connection_manage", false, RoleAdmin, true},
	{PermAgentManageAny, CategoryWorkspaceAdmin, "perm.workspace.agent_manage_any", false, RoleAdmin, true},
	{PermSkillManage, CategoryWorkspaceAdmin, "perm.workspace.skill_manage", false, RoleAdmin, true},
	{PermFieldDefine, CategoryWorkspaceAdmin, "perm.workspace.field_define", false, RoleAdmin, true},
	{PermAuditRead, CategoryWorkspaceAdmin, "perm.workspace.audit_read", false, RoleAdmin, false},
}

// PermissionSpecs returns all permission point definitions in declaration order, grouped by category.
func PermissionSpecs() []PermissionSpec {
	out := make([]PermissionSpec, len(permissionSpecs))
	copy(out, permissionSpecs)
	return out
}

// PermissionSpecFor returns the definition for a permission point.
func PermissionSpecFor(point PermissionPoint) (PermissionSpec, bool) {
	for _, spec := range permissionSpecs {
		if spec.Point == point {
			return spec, true
		}
	}
	return PermissionSpec{}, false
}

// PresetPermissionPoints returns the points held by a built-in role.
//
// Custom roles store their own list; built-in roles keep deriving it from the contract so a new
// permission point does not leave the presets behind. App-related points are still re-checked per
// execution against the actual app and the user's app grants, so they are not pre-filtered per app here.
func PresetPermissionPoints(role UserRole) []PermissionPoint {
	out := make([]PermissionPoint, 0, len(permissionSpecs))
	for _, spec := range permissionSpecs {
		if RoleSatisfies(role, spec.MinUserRole) {
			out = append(out, spec.Point)
		}
	}
	return out
}

// CustomRoleAllowed reports whether a point may be part of a custom role.
// Owner-only points stay reserved to the superadmin role and cannot be delegated.
func CustomRoleAllowed(point PermissionPoint) bool {
	spec, ok := PermissionSpecFor(point)
	return ok && spec.MinUserRole != RoleSuperAdmin
}

// HasPermission reports whether a permission set contains a point.
func HasPermission(points []PermissionPoint, want PermissionPoint) bool {
	for _, point := range points {
		if point == want {
			return true
		}
	}
	return false
}

// NormalizePermissionPoints trims and deduplicates points, rejecting unknown ones.
func NormalizePermissionPoints(raw []string) ([]PermissionPoint, error) {
	out := make([]PermissionPoint, 0, len(raw))
	seen := make(map[PermissionPoint]bool, len(raw))
	for _, value := range raw {
		point := PermissionPoint(strings.TrimSpace(value))
		if point == "" || seen[point] {
			continue
		}
		if _, ok := PermissionSpecFor(point); !ok {
			return nil, fmt.Errorf("unknown permission point %q", point)
		}
		seen[point] = true
		out = append(out, point)
	}
	return out, nil
}

// PermissionPoints returns all permission point identifiers.
func PermissionPoints() []PermissionPoint {
	out := make([]PermissionPoint, 0, len(permissionSpecs))
	for _, spec := range permissionSpecs {
		out = append(out, spec.Point)
	}
	return out
}

// roleRank orders roles for minimum-role checks.
func roleRank(role UserRole) int {
	switch role {
	case RoleSuperAdmin:
		return 3
	case RoleAdmin:
		return 2
	case RoleMember:
		return 1
	}
	return 0
}

// RoleSatisfies reports whether the actual role meets the required minimum.
func RoleSatisfies(actual, required UserRole) bool {
	return roleRank(actual) >= roleRank(required) && roleRank(required) > 0
}
