package topic

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

const (
	ProjectStatusPlanned   = "planned"
	ProjectStatusActive    = "active"
	ProjectStatusPaused    = "paused"
	ProjectStatusCompleted = "completed"
	ProjectStatusCancelled = "cancelled"

	ProjectDispatchReview     = "review_before_dispatch"
	ProjectDispatchAutonomous = "autonomous"

	ProjectMemberRoleWorker   = "worker"
	ProjectMemberRoleReviewer = "reviewer"

	TaskStatusBacklog    = "backlog"
	TaskStatusTodo       = "todo"
	TaskStatusInProgress = "in_progress"
	TaskStatusInReview   = "in_review"
	TaskStatusBlocked    = "blocked"
	TaskStatusDone       = "done"
	TaskStatusCancelled  = "cancelled"

	TaskPriorityUrgent = "urgent"
	TaskPriorityHigh   = "high"
	TaskPriorityMedium = "medium"
	TaskPriorityLow    = "low"

	maxProjectKeyLen       = 12
	maxProjectBrief        = 20000
	maxProjectRepos        = 10
	maxProjectMembers      = 30
	defaultMaxParallelTask = 3
	maxParallelTasksLimit  = 16

	maxTaskTitle         = 200
	maxTaskSpec          = 20000
	maxTaskDeps          = 20
	maxTaskBranch        = 200
	maxTaskPRURL         = 2048
	maxTaskResultSummary = 4000
	maxTaskBlockedReason = 2000
	maxTaskInstruction   = 10000
)

var (
	projectKeyPattern = regexp.MustCompile(`^[A-Z][A-Z0-9]{1,11}$`)

	projectStatusValues = map[string]bool{
		ProjectStatusPlanned: true, ProjectStatusActive: true, ProjectStatusPaused: true,
		ProjectStatusCompleted: true, ProjectStatusCancelled: true,
	}
	projectDispatchModes = map[string]bool{
		ProjectDispatchReview: true, ProjectDispatchAutonomous: true,
	}
	projectMemberRoles = map[string]bool{
		ProjectMemberRoleWorker: true, ProjectMemberRoleReviewer: true,
	}
	taskStatusValues = map[string]bool{
		TaskStatusBacklog: true, TaskStatusTodo: true, TaskStatusInProgress: true,
		TaskStatusInReview: true, TaskStatusBlocked: true, TaskStatusDone: true, TaskStatusCancelled: true,
	}
	taskReportStatusValues = map[string]bool{
		TaskStatusInProgress: true, TaskStatusInReview: true, TaskStatusBlocked: true, TaskStatusDone: true,
	}
	taskPriorityValues = map[string]bool{
		TaskPriorityUrgent: true, TaskPriorityHigh: true, TaskPriorityMedium: true, TaskPriorityLow: true,
	}
)

// ProjectRepository links a remote Git repository to a project for agent prompt injection.
type ProjectRepository struct {
	Name          string `json:"name,omitempty"`
	URL           string `json:"url"`
	DefaultBranch string `json:"default_branch,omitempty"`
}

// ProjectMember is an agent assigned to a project's worker/reviewer pool.
type ProjectMember struct {
	AgentID     string `json:"agent_id"`
	Name        string `json:"name,omitempty"`
	Avatar      string `json:"avatar,omitempty"`
	Description string `json:"description,omitempty"`
	Role        string `json:"role"`
	Enabled     bool   `json:"enabled"`
}

// ProjectMemberInput specifies one member entry when updating a project team roster.
type ProjectMemberInput struct {
	AgentID string `json:"agent_id"`
	Role    string `json:"role,omitempty"`
}

// ProjectTaskCounts aggregates task counts by status along with currently running tasks.
type ProjectTaskCounts struct {
	Total      int `json:"total"`
	Backlog    int `json:"backlog"`
	Todo       int `json:"todo"`
	InProgress int `json:"in_progress"`
	InReview   int `json:"in_review"`
	Blocked    int `json:"blocked"`
	Done       int `json:"done"`
	Cancelled  int `json:"cancelled"`
	Running    int `json:"running"`
}

// ProjectTaskActor identifies an agent or user assigned to or reviewing a task.
type ProjectTaskActor struct {
	Kind   string `json:"kind"`
	ID     string `json:"id"`
	Name   string `json:"name,omitempty"`
	Avatar string `json:"avatar,omitempty"`
}

// ProjectTask is one structured unit of work inside a project, lazily bound to an execution topic on dispatch.
type ProjectTask struct {
	ID             string            `json:"id"`
	ProjectID      string            `json:"project_id"`
	Seq            int               `json:"seq"`
	Key            string            `json:"key"`
	ParentTaskID   string            `json:"parent_task_id,omitempty"`
	Title          string            `json:"title"`
	Spec           string            `json:"spec"`
	Status         string            `json:"status"`
	Priority       string            `json:"priority"`
	Assignee       *ProjectTaskActor `json:"assignee,omitempty"`
	Reviewer       *ProjectTaskActor `json:"reviewer,omitempty"`
	DependsOn      []string          `json:"depends_on"`
	Ready          bool              `json:"ready"`
	BlockedByCount int               `json:"blocked_by_count"`
	TopicID        string            `json:"topic_id,omitempty"`
	RunningAgents  []string          `json:"running_agents,omitempty"`
	Branch         string            `json:"branch,omitempty"`
	PRURL          string            `json:"pr_url,omitempty"`
	ResultSummary  string            `json:"result_summary,omitempty"`
	BlockedReason  string            `json:"blocked_reason,omitempty"`
	Position       int               `json:"position"`
	Version        int               `json:"version"`
	StartedAt      *time.Time        `json:"started_at,omitempty"`
	CompletedAt    *time.Time        `json:"completed_at,omitempty"`
	CreatedAt      time.Time         `json:"created_at"`
	UpdatedAt      time.Time         `json:"updated_at"`
}

// ProjectTaskListOptions filters project task queries.
type ProjectTaskListOptions struct {
	Status     string
	Priority   string
	AssigneeID string
	Ready      *bool
}

// ProjectTaskWrite is the input for creating a project task.
type ProjectTaskWrite struct {
	Title        string   `json:"title"`
	Spec         string   `json:"spec,omitempty"`
	Status       string   `json:"status,omitempty"`
	Priority     string   `json:"priority,omitempty"`
	ParentTaskID string   `json:"parent_task_id,omitempty"`
	AssigneeKind string   `json:"assignee_kind,omitempty"`
	AssigneeID   string   `json:"assignee_id,omitempty"`
	ReviewerKind string   `json:"reviewer_kind,omitempty"`
	ReviewerID   string   `json:"reviewer_id,omitempty"`
	DependsOn    []string `json:"depends_on,omitempty"`
	Position     *int     `json:"position,omitempty"`
}

// ProjectTaskPatch updates fields of an existing project task.
type ProjectTaskPatch struct {
	Title         *string   `json:"title,omitempty"`
	Spec          *string   `json:"spec,omitempty"`
	Status        *string   `json:"status,omitempty"`
	Priority      *string   `json:"priority,omitempty"`
	ParentTaskID  *string   `json:"parent_task_id,omitempty"`
	AssigneeKind  *string   `json:"assignee_kind,omitempty"`
	AssigneeID    *string   `json:"assignee_id,omitempty"`
	ReviewerKind  *string   `json:"reviewer_kind,omitempty"`
	ReviewerID    *string   `json:"reviewer_id,omitempty"`
	DependsOn     *[]string `json:"depends_on,omitempty"`
	Branch        *string   `json:"branch,omitempty"`
	PRURL         *string   `json:"pr_url,omitempty"`
	ResultSummary *string   `json:"result_summary,omitempty"`
	BlockedReason *string   `json:"blocked_reason,omitempty"`
	Position      *int      `json:"position,omitempty"`
}

// ProjectTaskDispatch carries optional instructions when dispatching or re-dispatching a task.
type ProjectTaskDispatch struct {
	Instruction string `json:"instruction,omitempty"`
	Force       bool   `json:"force,omitempty"`
}

// ProjectTaskReport lets an assigned agent or reviewer report execution progress and deliverables.
type ProjectTaskReport struct {
	Status        *string `json:"status,omitempty"`
	Branch        *string `json:"branch,omitempty"`
	PRURL         *string `json:"pr_url,omitempty"`
	ResultSummary *string `json:"result_summary,omitempty"`
	BlockedReason *string `json:"blocked_reason,omitempty"`
}

// DispatchReadyResult reports tasks dispatched and tasks skipped due to concurrency or missing assignee.
type DispatchReadyResult struct {
	Dispatched []ProjectTask `json:"dispatched"`
	Skipped    int           `json:"skipped"`
}

// formatTaskKey formats a task's human-readable identifier using project key or fallback "#N".
func formatTaskKey(projectKey string, seq int) string {
	key := strings.TrimSpace(projectKey)
	if key == "" {
		return fmt.Sprintf("#%d", seq)
	}
	return fmt.Sprintf("%s-%d", key, seq)
}

func normalizeProjectKey(raw string) (string, error) {
	key := strings.ToUpper(strings.TrimSpace(raw))
	if key == "" {
		return "", nil
	}
	if len(key) > maxProjectKeyLen || !projectKeyPattern.MatchString(key) {
		return "", invalid("key", "invalid_project_key")
	}
	return key, nil
}

func normalizeProjectStatus(raw string) (string, error) {
	status := strings.TrimSpace(raw)
	if status == "" {
		return ProjectStatusActive, nil
	}
	if !projectStatusValues[status] {
		return "", invalid("status", "invalid_status")
	}
	return status, nil
}

func normalizeProjectDispatchMode(raw string) (string, error) {
	mode := strings.TrimSpace(raw)
	if mode == "" {
		return ProjectDispatchReview, nil
	}
	if !projectDispatchModes[mode] {
		return "", invalid("dispatch_mode", "invalid_dispatch_mode")
	}
	return mode, nil
}

func normalizeProjectBrief(raw string) (string, error) {
	brief := strings.TrimSpace(raw)
	if utf8.RuneCountInString(brief) > maxProjectBrief {
		return "", invalid("brief", "brief_too_long")
	}
	return brief, nil
}

func normalizeProjectMaxParallel(value int) (int, error) {
	if value < 1 || value > maxParallelTasksLimit {
		return 0, invalid("max_parallel_tasks", "out_of_range")
	}
	return value, nil
}

func normalizeProjectRepositories(items []ProjectRepository) ([]ProjectRepository, error) {
	out := make([]ProjectRepository, 0, len(items))
	seen := make(map[string]bool, len(items))
	for _, raw := range items {
		repoURL := strings.TrimSpace(raw.URL)
		if repoURL == "" {
			continue
		}
		if len(repoURL) > maxProjectLinkLen || hasControlChars(repoURL) {
			return nil, invalid("repositories", "repo_url_invalid")
		}
		if !isRemoteRepoURL(repoURL) {
			return nil, invalid("repositories", "repo_url_invalid")
		}
		if seen[repoURL] {
			continue
		}
		seen[repoURL] = true
		name := strings.TrimSpace(raw.Name)
		if name == "" {
			name = deriveRepoName(repoURL)
		}
		if utf8.RuneCountInString(name) > 120 {
			return nil, invalid("repositories", "repo_name_too_long")
		}
		branch := strings.TrimSpace(raw.DefaultBranch)
		if utf8.RuneCountInString(branch) > 120 {
			return nil, invalid("repositories", "repo_branch_too_long")
		}
		out = append(out, ProjectRepository{Name: name, URL: repoURL, DefaultBranch: branch})
	}
	if len(out) > maxProjectRepos {
		return nil, invalid("repositories", "too_many_repositories")
	}
	return out, nil
}

func isRemoteRepoURL(raw string) bool {
	if strings.HasPrefix(raw, "git@") {
		rest := strings.TrimPrefix(raw, "git@")
		host, path, ok := strings.Cut(rest, ":")
		return ok && strings.TrimSpace(host) != "" && strings.TrimSpace(path) != ""
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return false
	}
	switch strings.ToLower(parsed.Scheme) {
	case "http", "https", "ssh", "git":
		return parsed.Host != "" && strings.Trim(parsed.Path, "/") != ""
	default:
		return false
	}
}

func deriveRepoName(raw string) string {
	trimmed := strings.TrimRight(strings.TrimSuffix(strings.TrimSpace(raw), ".git"), "/")
	if idx := strings.LastIndexAny(trimmed, "/:"); idx >= 0 && idx+1 < len(trimmed) {
		return trimmed[idx+1:]
	}
	return trimmed
}

func normalizeProjectMembers(items []ProjectMemberInput) ([]ProjectMemberInput, error) {
	out := make([]ProjectMemberInput, 0, len(items))
	seen := make(map[string]bool, len(items))
	for _, raw := range items {
		id := strings.TrimSpace(raw.AgentID)
		if id == "" {
			continue
		}
		if _, err := uuid.Parse(id); err != nil {
			return nil, invalid("members", "invalid_agent_id")
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		role := strings.TrimSpace(raw.Role)
		if role == "" {
			role = ProjectMemberRoleWorker
		}
		if !projectMemberRoles[role] {
			return nil, invalid("members", "invalid_member_role")
		}
		out = append(out, ProjectMemberInput{AgentID: id, Role: role})
	}
	if len(out) > maxProjectMembers {
		return nil, invalid("members", "too_many_members")
	}
	return out, nil
}

func normalizeTaskPRURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	if len(trimmed) > maxTaskPRURL {
		return "", invalid("pr_url", "pr_url_too_long")
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return "", invalid("pr_url", "pr_url_invalid")
	}
	return trimmed, nil
}

func canonicalUUID(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if parsed, err := uuid.Parse(trimmed); err == nil {
		return parsed.String()
	}
	return strings.ToLower(trimmed)
}

func normalizeTaskDeps(deps []string, selfID string) ([]string, error) {
	canonicalSelf := ""
	if strings.TrimSpace(selfID) != "" {
		canonicalSelf = canonicalUUID(selfID)
	}
	out := make([]string, 0, len(deps))
	seen := make(map[string]bool, len(deps))
	for _, raw := range deps {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		parsed, err := uuid.Parse(trimmed)
		if err != nil {
			return nil, invalid("depends_on", "invalid_task_id")
		}
		id := parsed.String()
		if canonicalSelf != "" && id == canonicalSelf {
			return nil, invalid("depends_on", "self_dependency")
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	if len(out) > maxTaskDeps {
		return nil, invalid("depends_on", "too_many_dependencies")
	}
	return out, nil
}

// detectDependencyCycle reports whether replacing taskID's outgoing dependencies with nextDeps
// introduces a cycle in the directed dependency graph (task -> depends_on).
func detectDependencyCycle(edges map[string][]string, taskID string, nextDeps []string) bool {
	if len(nextDeps) == 0 {
		return false
	}
	target := canonicalUUID(taskID)
	normEdges := make(map[string][]string, len(edges))
	for src, dsts := range edges {
		ns := canonicalUUID(src)
		list := make([]string, 0, len(dsts))
		for _, d := range dsts {
			list = append(list, canonicalUUID(d))
		}
		normEdges[ns] = list
	}
	visited := make(map[string]bool, len(normEdges)+1)
	stack := make([]string, 0, len(nextDeps))
	for _, dep := range nextDeps {
		stack = append(stack, canonicalUUID(dep))
	}
	for len(stack) > 0 {
		curr := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if curr == target {
			return true
		}
		if visited[curr] {
			continue
		}
		visited[curr] = true
		stack = append(stack, normEdges[curr]...)
	}
	return false
}
