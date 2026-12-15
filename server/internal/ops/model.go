// Package ops manages responsible-agent assignments across infrastructure, apps, and projects,
// autonomous alert triage/remediation incidents, and full audit records of agent platform actions.
package ops

import (
	"strings"
	"time"
)

const (
	ObjectMachine     = "machine"
	ObjectCluster     = "cluster"
	ObjectEnvironment = "environment"
	ObjectApp         = "app"
	ObjectProject     = "project"
	ObjectIngress     = "ingress"
	ObjectCertificate = "certificate"
)

// ReadScope restricts ops reads to objects visible to the caller.
type ReadScope struct {
	AllowInfra    bool
	AllowProject  bool
	AllowAllApps  bool
	AllowedAppIDs []string
}

// IsEmpty reports whether the scope grants access to no object kind.
func (s ReadScope) IsEmpty() bool {
	return !s.AllowInfra && !s.AllowProject && !s.AllowAllApps && len(s.AllowedAppIDs) == 0
}

// Allows reports whether the caller may inspect an ops resource for (kind, objectID).
func (s ReadScope) Allows(kind, objectID string) bool {
	switch kind {
	case ObjectMachine, ObjectCluster, ObjectEnvironment, ObjectIngress, ObjectCertificate, "alert", "other", "":
		return s.AllowInfra
	case ObjectProject:
		return s.AllowProject
	case ObjectApp:
		if s.AllowAllApps {
			return true
		}
		if objectID == "" {
			return len(s.AllowedAppIDs) > 0
		}
		for _, id := range s.AllowedAppIDs {
			if id == objectID {
				return true
			}
		}
		return false
	default:
		return s.AllowInfra
	}
}

const (
	AutonomyAuto    = "auto"
	AutonomyObserve = "observe"
)

const (
	TriggerAlert         = "alert"
	TriggerManualCheck   = "manual_check"
	TriggerAlertResolved = "alert_resolved"
)

const (
	IncidentQueued           = "queued"
	IncidentInvestigating    = "investigating"
	IncidentActing           = "acting"
	IncidentAwaitingApproval = "awaiting_approval"
	IncidentResolved         = "resolved"
	IncidentFailed           = "failed"
	IncidentCancelled        = "cancelled"
)

// isActiveIncidentState reports whether an incident still collects its actions into one outcome.
func isActiveIncidentState(state string) bool {
	switch state {
	case IncidentQueued, IncidentInvestigating, IncidentActing, IncidentAwaitingApproval:
		return true
	default:
		return false
	}
}

const (
	AuthPregranted = "pregranted"
	AuthElevated   = "elevated"
)

const (
	OutcomeSucceeded        = "succeeded"
	OutcomeFailed           = "failed"
	OutcomeDenied           = "denied"
	OutcomeAwaitingApproval = "awaiting_approval"
)

// RequestMeta carries request tracing metadata for audit writes.
type RequestMeta struct {
	RequestID string
	TraceID   string
}

// Assignment binds a workspace object to a responsible agent and its autonomy settings.
type Assignment struct {
	ID                   string           `json:"id"`
	WorkspaceID          string           `json:"workspace_id"`
	ObjectKind           string           `json:"object_kind"`
	ObjectID             string           `json:"object_id"`
	ObjectName           string           `json:"object_name"`
	AgentID              string           `json:"agent_id"`
	AgentName            string           `json:"agent_name"`
	AgentAvatar          string           `json:"agent_avatar,omitempty"`
	AgentEnabled         bool             `json:"agent_enabled"`
	AssignedBy           string           `json:"assigned_by"`
	AssignedByName       string           `json:"assigned_by_name,omitempty"`
	AutonomyMode         string           `json:"autonomy_mode"`
	AlertSeverities      []string         `json:"alert_severities"`
	CooldownSeconds      int              `json:"cooldown_seconds"`
	NotifyOnAction       bool             `json:"notify_on_action"`
	Note                 string           `json:"note,omitempty"`
	RelevantPermissions  []string         `json:"relevant_permissions,omitempty"`
	GrantedPermissions   []string         `json:"granted_permissions,omitempty"`
	ActiveIncident       *IncidentSummary `json:"active_incident,omitempty"`
	RecentIncidentsCount int              `json:"recent_incidents_count"`
	RecentActionsCount   int              `json:"recent_actions_count"`
	LastActivityAt       *time.Time       `json:"last_activity_at,omitempty"`
	CreatedAt            time.Time        `json:"created_at"`
	UpdatedAt            time.Time        `json:"updated_at"`
}

// ResolvedAssignment describes the effective responsible agent for an object,
// indicating whether it is directly assigned or inherited from a parent scope.
type ResolvedAssignment struct {
	Assignment        *Assignment `json:"assignment,omitempty"`
	Inherited         bool        `json:"inherited"`
	InheritedFromKind string      `json:"inherited_from_kind,omitempty"`
	InheritedFromID   string      `json:"inherited_from_id,omitempty"`
	InheritedFromName string      `json:"inherited_from_name,omitempty"`
}

// AssignmentInput carries fields for creating or updating an object's responsible agent.
type AssignmentInput struct {
	ObjectKind      string   `json:"object_kind"`
	ObjectID        string   `json:"object_id"`
	AgentID         string   `json:"agent_id"`
	AutonomyMode    string   `json:"autonomy_mode,omitempty"`
	AlertSeverities []string `json:"alert_severities,omitempty"`
	CooldownSeconds *int     `json:"cooldown_seconds,omitempty"`
	NotifyOnAction  *bool    `json:"notify_on_action,omitempty"`
	Note            string   `json:"note,omitempty"`
}

// AssignmentFilter narrows listed responsible-agent assignments.
type AssignmentFilter struct {
	ObjectKind string
	ObjectID   string
	AgentID    string
	Scope      *ReadScope
}

// IncidentSummary is a compact live-status projection embedded on assignments and cards.
type IncidentSummary struct {
	ID           string    `json:"id"`
	State        string    `json:"state"`
	TriggerKind  string    `json:"trigger_kind"`
	Title        string    `json:"title"`
	TopicID      string    `json:"topic_id,omitempty"`
	RunID        string    `json:"run_id,omitempty"`
	ActionsCount int       `json:"actions_count"`
	StartedAt    time.Time `json:"started_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// Incident records one autonomous alert triage or patrol session by a responsible agent.
type Incident struct {
	ID              string         `json:"id"`
	WorkspaceID     string         `json:"workspace_id"`
	AssignmentID    string         `json:"assignment_id,omitempty"`
	ObjectKind      string         `json:"object_kind"`
	ObjectID        string         `json:"object_id"`
	ObjectName      string         `json:"object_name"`
	AgentID         string         `json:"agent_id"`
	AgentName       string         `json:"agent_name"`
	AgentAvatar     string         `json:"agent_avatar,omitempty"`
	DelegatedBy     string         `json:"delegated_by"`
	DelegatedByName string         `json:"delegated_by_name,omitempty"`
	TriggerKind     string         `json:"trigger_kind"`
	AlertEventID    string         `json:"alert_event_id,omitempty"`
	AlertRuleName   string         `json:"alert_rule_name,omitempty"`
	AlertSeverity   string         `json:"alert_severity,omitempty"`
	AlertState      string         `json:"alert_state,omitempty"`
	TopicID         string         `json:"topic_id,omitempty"`
	RunID           string         `json:"run_id,omitempty"`
	AutonomyMode    string         `json:"autonomy_mode,omitempty"`
	State           string         `json:"state"`
	Title           string         `json:"title"`
	Diagnosis       string         `json:"diagnosis,omitempty"`
	Resolution      string         `json:"resolution,omitempty"`
	ActionsCount    int            `json:"actions_count"`
	StartedAt       time.Time      `json:"started_at"`
	FinishedAt      *time.Time     `json:"finished_at,omitempty"`
	CreatedAt       time.Time      `json:"created_at"`
	UpdatedAt       time.Time      `json:"updated_at"`
	Actions         []ActionRecord `json:"actions,omitempty"`
}

// IncidentFilter narrows listed autonomous ops incidents.
type IncidentFilter struct {
	ObjectKind   string
	ObjectID     string
	AgentID      string
	AlertEventID string
	State        string
	Query        string
	Limit        int
	Scope        *ReadScope
}

// ActionRecord captures a single platform operation executed by an agent for auditing and replay.
type ActionRecord struct {
	ID              string         `json:"id"`
	WorkspaceID     string         `json:"workspace_id"`
	AgentID         string         `json:"agent_id"`
	AgentName       string         `json:"agent_name"`
	AgentAvatar     string         `json:"agent_avatar,omitempty"`
	RunID           string         `json:"run_id,omitempty"`
	TopicID         string         `json:"topic_id,omitempty"`
	IncidentID      string         `json:"incident_id,omitempty"`
	DelegatedBy     string         `json:"delegated_by,omitempty"`
	DelegatedByName string         `json:"delegated_by_name,omitempty"`
	PermissionPoint string         `json:"permission_point"`
	HTTPMethod      string         `json:"http_method"`
	TargetPath      string         `json:"target_path"`
	ObjectKind      string         `json:"object_kind,omitempty"`
	ObjectID        string         `json:"object_id,omitempty"`
	ObjectName      string         `json:"object_name,omitempty"`
	ActionLabel     string         `json:"action_label"`
	AuthMode        string         `json:"auth_mode"`
	OperationID     string         `json:"operation_id,omitempty"`
	StatusCode      int            `json:"status_code"`
	Outcome         string         `json:"outcome"`
	RequestSummary  map[string]any `json:"request_summary,omitempty"`
	ResponseSummary map[string]any `json:"response_summary,omitempty"`
	DurationMS      int            `json:"duration_ms"`
	Notified        bool           `json:"notified"`
	CreatedAt       time.Time      `json:"created_at"`
}

// Ops actions cover infrastructure and application operations, plus management of a guarded
// project. The Go check and the SQL filter both read these lists so they can never diverge.
var (
	opsPermissionPrefixes = []string{"infra.", "app."}
	opsPermissionPoints   = []string{"collab.project.manage"}
)

// IsOpsPermissionPoint reports whether a permission point operates a guarded object, so the
// action belongs to the autonomous ops record rather than collaboration.
func IsOpsPermissionPoint(point string) bool {
	for _, prefix := range opsPermissionPrefixes {
		if strings.HasPrefix(point, prefix) {
			return true
		}
	}
	for _, allowed := range opsPermissionPoints {
		if point == allowed {
			return true
		}
	}
	return false
}

// ActionFilter narrows listed ops action records.
type ActionFilter struct {
	AgentID    string
	ObjectKind string
	ObjectID   string
	IncidentID string
	AuthMode   string
	Outcome    string
	Limit      int
	Scope      *ReadScope
}

// RecordActionInput describes a single platform request made by an agent run.
type RecordActionInput struct {
	WorkspaceID     string
	AgentID         string
	RunID           string
	TopicID         string
	DelegatedBy     string
	PermissionPoint string
	HTTPMethod      string
	TargetPath      string
	ObjectKind      string
	ObjectID        string
	ActionLabel     string
	AuthMode        string
	OperationID     string
	StatusCode      int
	Outcome         string
	RequestSummary  map[string]any
	ResponseSummary map[string]any
	DurationMS      int
	RequestID       string
	TraceID         string
}

// OnDutyAgent summarizes one agent's active autonomous ops footprint in a workspace.
type OnDutyAgent struct {
	AgentID         string           `json:"agent_id"`
	AgentName       string           `json:"agent_name"`
	AgentAvatar     string           `json:"agent_avatar,omitempty"`
	AgentEnabled    bool             `json:"agent_enabled"`
	GuardedCount    int              `json:"guarded_count"`
	ActiveIncidents int              `json:"active_incidents"`
	Actions24h      int              `json:"actions_24h"`
	LiveState       string           `json:"live_state"`
	LatestIncident  *IncidentSummary `json:"latest_incident,omitempty"`
}

// Overview aggregates workspace-wide autonomous ops metrics and on-duty agents.
type Overview struct {
	AssignedObjects      int           `json:"assigned_objects"`
	ActiveAgents         int           `json:"active_agents"`
	ActiveIncidents      int           `json:"active_incidents"`
	ResolvedIncidents24h int           `json:"resolved_incidents_24h"`
	AutonomousActions24h int           `json:"autonomous_actions_24h"`
	AwaitingApprovals    int           `json:"awaiting_approvals"`
	OnDutyAgents         []OnDutyAgent `json:"on_duty_agents"`
}

// AlertSnapshot decouples the alerting engine from the ops dispatcher.
type AlertSnapshot struct {
	WorkspaceID  string
	EventID      string
	RuleID       string
	RuleName     string
	ScopeKind    string
	ScopeID      string
	TargetName   string
	Severity     string
	MetricName   string
	TriggerExpr  string
	TriggerValue float64
	Threshold    float64
	Operator     string
	Summary      string
	Labels       map[string]string
}

// ObjectDetailPayload bundles an object's effective responsible agent along with recent incidents and actions.
type ObjectDetailPayload struct {
	Resolved        ResolvedAssignment `json:"resolved"`
	RelevantPoints  []string           `json:"relevant_permissions"`
	RecentIncidents []Incident         `json:"recent_incidents"`
	RecentActions   []ActionRecord     `json:"recent_actions"`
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
