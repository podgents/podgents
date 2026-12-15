package httpapi

import (
	"cmp"
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/agent"
	"github.com/podgents/podgents/server/internal/alerting"
	"github.com/podgents/podgents/server/internal/bot"
	"github.com/podgents/podgents/server/internal/run"
	"github.com/podgents/podgents/server/internal/topic"
	"github.com/podgents/podgents/server/internal/workflow"
)

const (
	triageKindElevation   = "elevation"
	triageKindTakeover    = "takeover"
	triageKindInteraction = "interaction"
	triageKindAlert       = "alert"
	triageKindFailure     = "failure"

	maxTriagePageLimit = 100
	maxTriageFetch     = 1000
)

var triageKindOrder = []string{
	triageKindElevation,
	triageKindTakeover,
	triageKindInteraction,
	triageKindAlert,
	triageKindFailure,
}

type triageCounts struct {
	Elevation   int `json:"elevation"`
	Takeover    int `json:"takeover"`
	Interaction int `json:"interaction"`
	Alert       int `json:"alert"`
	Failure     int `json:"failure"`
}

type triageFailureDetail struct {
	Source         string `json:"source"`
	RunID          string `json:"run_id,omitempty"`
	WorkflowID     string `json:"workflow_id,omitempty"`
	WorkflowName   string `json:"workflow_name,omitempty"`
	State          string `json:"state,omitempty"`
	FailureStage   string `json:"failure_stage,omitempty"`
	FailureReason  string `json:"failure_reason,omitempty"`
	FailureDetail  string `json:"failure_detail,omitempty"`
	FailureVersion string `json:"failure_version,omitempty"`
	Retryable      bool   `json:"retryable,omitempty"`
	AttemptCount   int    `json:"attempt_count,omitempty"`
	Trigger        string `json:"trigger,omitempty"`
}

type triageItem struct {
	ID          string                    `json:"id"`
	Kind        string                    `json:"kind"`
	Severity    string                    `json:"severity"`
	Title       string                    `json:"title"`
	Subtitle    string                    `json:"subtitle,omitempty"`
	TopicID     string                    `json:"topic_id,omitempty"`
	TopicTitle  string                    `json:"topic_title,omitempty"`
	AgentID     string                    `json:"agent_id,omitempty"`
	AgentName   string                    `json:"agent_name,omitempty"`
	AgentAvatar string                    `json:"agent_avatar,omitempty"`
	Link        string                    `json:"link"`
	CanAct      bool                      `json:"can_act"`
	CreatedAt   string                    `json:"created_at"`
	ExpiresAt   string                    `json:"expires_at,omitempty"`
	Elevation   *agent.PendingOperation   `json:"elevation,omitempty"`
	Takeover    *bot.ActiveTakeover       `json:"takeover,omitempty"`
	Interaction *topic.PendingInteraction `json:"interaction,omitempty"`
	Alert       *alerting.Event           `json:"alert,omitempty"`
	Failure     *triageFailureDetail      `json:"failure,omitempty"`

	// Sort metadata omitted from JSON.
	sortTier     int
	sortKindRank int
	sortTime     time.Time
	sortAscBy    bool
}

type triageResponse struct {
	Total            int          `json:"total"`
	Counts           triageCounts `json:"counts"`
	Items            []triageItem `json:"items"`
	HasMore          bool         `json:"has_more"`
	UnavailableKinds []string     `json:"unavailable_kinds,omitempty"`
}

// handleListTriage aggregates actionable workspace blockers that require human attention
// across elevations, Bot takeovers, unanswered interactive cards, firing alerts, and pending failures.
// Every category strictly reuses the caller's existing dual-axis RBAC and topic visibility rules.
func (s *Server) handleListTriage(w http.ResponseWriter, r *http.Request) {
	principal, ok := principalFrom(r.Context())
	if !ok {
		s.failErr(w, r, v1.NewAPIError(v1.ErrUnauthorized, nil))
		return
	}
	membership, ok := membershipFrom(r)
	if !ok {
		s.failErr(w, r, v1.NewAPIError(v1.ErrWorkspaceScope, nil))
		return
	}
	workspaceID := pathParam(r, "workspace_id")

	kindFilter := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("kind")))
	switch kindFilter {
	case "", "all", triageKindElevation, triageKindTakeover, triageKindInteraction, triageKindAlert, triageKindFailure:
	default:
		s.failErr(w, r, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "kind"}))
		return
	}

	limit := 50
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed <= 0 {
			s.failErr(w, r, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "limit"}))
			return
		}
		limit = min(parsed, maxTriagePageLimit)
	}

	offset := 0
	if raw := strings.TrimSpace(r.URL.Query().Get("offset")); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 0 {
			s.failErr(w, r, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "offset"}))
			return
		}
		offset = min(parsed, maxTriageFetch)
	}

	need := min(offset+limit, maxTriageFetch)
	fetchLimitFor := func(kind string) int {
		if kindFilter == "" || kindFilter == "all" || kindFilter == kind {
			return need
		}
		return 0
	}

	canTopics := s.can(r, v1.PermTopicMessage, "")
	canAutomations := s.can(r, v1.PermAutomationManage, "")
	canRespondAlert := s.can(r, v1.PermAlertRespond, "")
	alertHasInfra, alertAllApps, alertAllowedAppIDs, alertScopeErr := s.alertingReadScope(r)
	canReadAlerts := s.Alerting != nil && alertScopeErr == nil
	botActor := s.botActor(r)

	var (
		mu               sync.Mutex
		wg               sync.WaitGroup
		elevations       []triageItem
		takeovers        []triageItem
		interactions     []triageItem
		alerts           []triageItem
		runFailures      []triageItem
		autoFailures     []triageItem
		elevTotal        int
		takeoverTotal    int
		interactionTotal int
		alertTotal       int
		runFailTotal     int
		autoFailTotal    int
		attemptedSources int
		failedSources    int
		failedKinds      = make(map[string]bool)
	)

	recordFailure := func(kind, source string, err error) {
		s.Logger.Warn("triage_collect_failed", "kind", source, "error", err)
		mu.Lock()
		failedSources++
		failedKinds[kind] = true
		mu.Unlock()
	}

	collect := func(fn func(context.Context)) {
		attemptedSources++
		wg.Add(1)
		go func() {
			defer wg.Done()
			fn(r.Context())
		}()
	}

	if s.Agents != nil {
		elevLimit := fetchLimitFor(triageKindElevation)
		collect(func(ctx context.Context) {
			ops, count, err := s.Agents.ListPendingOperations(
				ctx, workspaceID, principal.UserID,
				membership.Role, membership.Permissions, membership.AppIDs, elevLimit,
			)
			if err != nil {
				recordFailure(triageKindElevation, triageKindElevation, err)
				return
			}
			out := make([]triageItem, 0, len(ops))
			for _, op := range ops {
				opCopy := op
				canDecide := opCopy.CanDecide != nil && *opCopy.CanDecide
				link := "topics"
				if opCopy.TopicID != "" && opCopy.RunID != "" {
					link = "topics/" + opCopy.TopicID + "/runs/" + opCopy.RunID
				} else if opCopy.TopicID != "" {
					link = "topics/" + opCopy.TopicID
				}
				tier := 1
				severity := "high"
				if !canDecide {
					tier = 4
					severity = "low"
				}
				out = append(out, triageItem{
					ID:           triageKindElevation + ":" + opCopy.ID,
					Kind:         triageKindElevation,
					Severity:     severity,
					Title:        opCopy.PermissionPoint,
					Subtitle:     opCopy.TargetResource,
					TopicID:      opCopy.TopicID,
					TopicTitle:   opCopy.TopicTitle,
					AgentID:      opCopy.AgentID,
					AgentName:    opCopy.AgentName,
					AgentAvatar:  opCopy.AgentAvatar,
					Link:         link,
					CanAct:       canDecide,
					CreatedAt:    formatTimeUTC(opCopy.RequestedAt),
					ExpiresAt:    formatTimeUTC(opCopy.ExpiresAt),
					Elevation:    &opCopy,
					sortTier:     tier,
					sortKindRank: 1,
					sortTime:     opCopy.ExpiresAt,
					sortAscBy:    true,
				})
			}
			mu.Lock()
			elevations = out
			elevTotal = count
			mu.Unlock()
		})
	}

	if s.Bots != nil {
		tkLimit := fetchLimitFor(triageKindTakeover)
		collect(func(ctx context.Context) {
			items, count, err := s.Bots.ListActiveTakeovers(ctx, workspaceID, botActor, tkLimit)
			if err != nil {
				recordFailure(triageKindTakeover, triageKindTakeover, err)
				return
			}
			out := make([]triageItem, 0, len(items))
			for _, tk := range items {
				tkCopy := tk
				link := "agents/" + tkCopy.AgentID + "/bot"
				if tkCopy.TopicID != "" {
					link = "topics/" + tkCopy.TopicID
				}
				out = append(out, triageItem{
					ID:           triageKindTakeover + ":" + tkCopy.ID,
					Kind:         triageKindTakeover,
					Severity:     "high",
					Title:        tkCopy.Reason,
					Subtitle:     tkCopy.TargetURL,
					TopicID:      tkCopy.TopicID,
					TopicTitle:   tkCopy.TopicTitle,
					AgentID:      tkCopy.AgentID,
					AgentName:    tkCopy.AgentName,
					AgentAvatar:  tkCopy.AgentAvatar,
					Link:         link,
					CanAct:       tkCopy.CanAct,
					CreatedAt:    formatTimeUTC(tkCopy.CreatedAt),
					ExpiresAt:    formatTimeUTC(tkCopy.ExpiresAt),
					Takeover:     &tkCopy,
					sortTier:     1,
					sortKindRank: 2,
					sortTime:     tkCopy.CreatedAt,
				})
			}
			mu.Lock()
			takeovers = out
			takeoverTotal = count
			mu.Unlock()
		})
	}

	if s.Topics != nil && canTopics {
		interLimit := fetchLimitFor(triageKindInteraction)
		collect(func(ctx context.Context) {
			items, count, err := s.Topics.ListPendingInteractions(ctx, workspaceID, principal.UserID, interLimit)
			if err != nil {
				recordFailure(triageKindInteraction, triageKindInteraction, err)
				return
			}
			out := make([]triageItem, 0, len(items))
			for _, item := range items {
				itemCopy := item
				title := interactionBlockTitle(itemCopy.Block, itemCopy.BlockType)
				desc := interactionBlockSubtitle(itemCopy.Block)
				agentID := ""
				agentName := itemCopy.AuthorName
				agentAvatar := itemCopy.AuthorAvatar
				if itemCopy.AuthorKind == "agent" {
					agentID = itemCopy.AuthorID
				}
				tier := 2
				severity := "medium"
				if itemCopy.BlockType == "confirm" && interactionBlockSeverity(itemCopy.Block) == "danger" {
					tier = 1
					severity = "high"
				}
				out = append(out, triageItem{
					ID:           triageKindInteraction + ":" + itemCopy.MessageID + ":" + itemCopy.BlockID,
					Kind:         triageKindInteraction,
					Severity:     severity,
					Title:        title,
					Subtitle:     desc,
					TopicID:      itemCopy.TopicID,
					TopicTitle:   itemCopy.TopicTitle,
					AgentID:      agentID,
					AgentName:    agentName,
					AgentAvatar:  agentAvatar,
					Link:         "topics/" + itemCopy.TopicID,
					CanAct:       itemCopy.CanRespond,
					CreatedAt:    formatTimeUTC(itemCopy.CreatedAt),
					Interaction:  &itemCopy,
					sortTier:     tier,
					sortKindRank: 4,
					sortTime:     itemCopy.CreatedAt,
				})
			}
			mu.Lock()
			interactions = out
			interactionTotal = count
			mu.Unlock()
		})
	}

	if canReadAlerts {
		alertLimit := fetchLimitFor(triageKindAlert)
		collect(func(ctx context.Context) {
			filter := alerting.EventFilter{
				Status:          alerting.StateFiring,
				Limit:           alertLimit,
				ExcludeSilenced: true,
			}
			if !alertHasInfra {
				filter.ScopeKind = alerting.ScopeApp
				if !alertAllApps {
					filter.AllowedAppIDs = alertAllowedAppIDs
				}
			}
			events, count, err := s.Alerting.ListTriageEvents(ctx, workspaceID, filter)
			if err != nil {
				recordFailure(triageKindAlert, triageKindAlert, err)
				return
			}
			out := make([]triageItem, 0, len(events))
			for _, ev := range events {
				evCopy := ev
				tier := 2
				severity := "medium"
				switch evCopy.Severity {
				case alerting.SeverityCritical:
					tier = 1
					severity = "critical"
				case alerting.SeverityInfo:
					tier = 3
					severity = "low"
				}
				out = append(out, triageItem{
					ID:           triageKindAlert + ":" + evCopy.ID,
					Kind:         triageKindAlert,
					Severity:     severity,
					Title:        evCopy.RuleName,
					Subtitle:     evCopy.TargetName,
					Link:         "monitoring/alerts?event=" + evCopy.ID,
					CanAct:       canRespondAlert,
					CreatedAt:    formatTimeUTC(evCopy.StartedAt),
					Alert:        &evCopy,
					sortTier:     tier,
					sortKindRank: 3,
					sortTime:     evCopy.StartedAt,
				})
			}
			mu.Lock()
			alerts = out
			alertTotal = count
			mu.Unlock()
		})
	}

	if s.Runs != nil && canTopics {
		failLimit := fetchLimitFor(triageKindFailure)
		collect(func(ctx context.Context) {
			runs, count, err := s.Runs.ListPendingFailedRuns(ctx, workspaceID, principal.UserID, failLimit)
			if err != nil {
				recordFailure(triageKindFailure, "run_failure", err)
				return
			}
			out := make([]triageItem, 0, len(runs))
			for _, item := range runs {
				out = append(out, triageRunFailureItem(item))
			}
			mu.Lock()
			runFailures = out
			runFailTotal = count
			mu.Unlock()
		})
	}

	if s.Workflows != nil && canAutomations {
		failLimit := fetchLimitFor(triageKindFailure)
		collect(func(ctx context.Context) {
			runs, count, err := s.Workflows.ListPendingFailedRuns(ctx, workspaceID, principal.UserID, failLimit)
			if err != nil {
				recordFailure(triageKindFailure, "automation_failure", err)
				return
			}
			out := make([]triageItem, 0, len(runs))
			for _, item := range runs {
				out = append(out, triageWorkflowFailureItem(item))
			}
			mu.Lock()
			autoFailures = out
			autoFailTotal = count
			mu.Unlock()
		})
	}

	wg.Wait()

	if attemptedSources > 0 && failedSources == attemptedSources {
		s.failErr(w, r, v1.NewAPIError(v1.ErrUnavailable, nil))
		return
	}

	var unavailableKinds []string
	if len(failedKinds) > 0 {
		unavailableKinds = make([]string, 0, len(failedKinds))
		for _, k := range triageKindOrder {
			if failedKinds[k] {
				unavailableKinds = append(unavailableKinds, k)
			}
		}
	}

	failures := make([]triageItem, 0, len(runFailures)+len(autoFailures))
	failures = append(failures, runFailures...)
	failures = append(failures, autoFailures...)

	counts := triageCounts{
		Elevation:   elevTotal,
		Takeover:    takeoverTotal,
		Interaction: interactionTotal,
		Alert:       alertTotal,
		Failure:     runFailTotal + autoFailTotal,
	}
	total := counts.Elevation + counts.Takeover + counts.Interaction + counts.Alert + counts.Failure

	var combined []triageItem
	var matchingTotal int
	switch kindFilter {
	case triageKindElevation:
		combined = elevations
		matchingTotal = counts.Elevation
	case triageKindTakeover:
		combined = takeovers
		matchingTotal = counts.Takeover
	case triageKindInteraction:
		combined = interactions
		matchingTotal = counts.Interaction
	case triageKindAlert:
		combined = alerts
		matchingTotal = counts.Alert
	case triageKindFailure:
		combined = failures
		matchingTotal = counts.Failure
	default:
		combined = make([]triageItem, 0, len(elevations)+len(takeovers)+len(interactions)+len(alerts)+len(failures))
		combined = append(combined, elevations...)
		combined = append(combined, takeovers...)
		combined = append(combined, interactions...)
		combined = append(combined, alerts...)
		combined = append(combined, failures...)
		matchingTotal = total
	}

	slices.SortFunc(combined, func(a, b triageItem) int {
		if c := cmp.Compare(a.sortTier, b.sortTier); c != 0 {
			return c
		}
		if c := cmp.Compare(a.sortKindRank, b.sortKindRank); c != 0 {
			return c
		}
		if a.sortAscBy {
			if a.sortTime.Before(b.sortTime) {
				return -1
			}
			if a.sortTime.After(b.sortTime) {
				return 1
			}
		} else {
			if a.sortTime.After(b.sortTime) {
				return -1
			}
			if a.sortTime.Before(b.sortTime) {
				return 1
			}
		}
		return cmp.Compare(a.ID, b.ID)
	})

	var page []triageItem
	if offset < len(combined) {
		end := min(len(combined), offset+limit)
		page = combined[offset:end]
	} else {
		page = []triageItem{}
	}
	hasMore := offset+len(page) < matchingTotal && offset+len(page) < maxTriageFetch

	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, triageResponse{
		Total:            total,
		Counts:           counts,
		Items:            page,
		HasMore:          hasMore,
		UnavailableKinds: unavailableKinds,
	})
}

func triageRunFailureItem(item run.PendingFailedRun) triageItem {
	title := firstNonEmpty(item.AgentName, item.TopicTitle, item.ID)
	subtitle := firstNonEmpty(item.FailureReason, item.FailureDetail, item.State)
	return triageItem{
		ID:          triageKindFailure + ":run:" + item.ID,
		Kind:        triageKindFailure,
		Severity:    "medium",
		Title:       title,
		Subtitle:    subtitle,
		TopicID:     item.TopicID,
		TopicTitle:  item.TopicTitle,
		AgentID:     item.AgentID,
		AgentName:   item.AgentName,
		AgentAvatar: item.AgentAvatar,
		Link:        "topics/" + item.TopicID + "/runs/" + item.ID,
		CanAct:      true,
		CreatedAt:   formatTimeUTC(item.UpdatedAt),
		Failure: &triageFailureDetail{
			Source:         "run",
			RunID:          item.ID,
			State:          item.State,
			FailureStage:   item.FailureStage,
			FailureReason:  item.FailureReason,
			FailureDetail:  item.FailureDetail,
			FailureVersion: item.FailureVersion,
			Retryable:      item.Retryable,
			AttemptCount:   item.AttemptCount,
		},
		sortTier:     3,
		sortKindRank: 5,
		sortTime:     item.UpdatedAt,
	}
}

func triageWorkflowFailureItem(item workflow.PendingFailedRun) triageItem {
	return triageItem{
		ID:        triageKindFailure + ":automation:" + item.RunID,
		Kind:      triageKindFailure,
		Severity:  "medium",
		Title:     firstNonEmpty(item.WorkflowName, item.WorkflowID),
		Subtitle:  item.Error,
		Link:      "automations/" + item.WorkflowID,
		CanAct:    item.CanManage,
		CreatedAt: formatTimeUTC(item.FinishedAt),
		Failure: &triageFailureDetail{
			Source:        "automation",
			RunID:         item.RunID,
			WorkflowID:    item.WorkflowID,
			WorkflowName:  item.WorkflowName,
			State:         workflow.StatusFailed,
			FailureDetail: item.Error,
			Trigger:       item.Trigger,
		},
		sortTier:     3,
		sortKindRank: 5,
		sortTime:     item.FinishedAt,
	}
}

type dismissTriageFailureRequest struct {
	Source         string `json:"source"`
	RunID          string `json:"run_id"`
	WorkflowID     string `json:"workflow_id,omitempty"`
	FailureVersion string `json:"failure_version,omitempty"`
}

// handleDismissTriageFailure clears a pending failed agent run or automation run from the triage inbox
// without triggering a retry or mutating the underlying execution history.
func (s *Server) handleDismissTriageFailure(w http.ResponseWriter, r *http.Request) {
	principal, ok := principalFrom(r.Context())
	if !ok {
		s.failErr(w, r, v1.NewAPIError(v1.ErrUnauthorized, nil))
		return
	}
	workspaceID := pathParam(r, "workspace_id")

	var body dismissTriageFailureRequest
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	source := strings.ToLower(strings.TrimSpace(body.Source))
	runID := strings.TrimSpace(body.RunID)
	workflowID := strings.TrimSpace(body.WorkflowID)
	failureVersion := strings.TrimSpace(body.FailureVersion)

	if runID == "" {
		s.failErr(w, r, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "run_id"}))
		return
	}

	switch source {
	case "automation":
		if s.Workflows == nil {
			s.failErr(w, r, s.serviceUnavailable())
			return
		}
		if err := s.authorize(r, v1.PermAutomationManage, ""); err != nil {
			s.failErr(w, r, err)
			return
		}
		if workflowID == "" {
			s.failErr(w, r, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "workflow_id"}))
			return
		}
		if err := s.Workflows.DismissFailedRun(r.Context(), workspaceID, workflowID, runID, principal.UserID); err != nil {
			s.failErr(w, r, err)
			return
		}
	case "run":
		if s.Runs == nil {
			s.failErr(w, r, s.serviceUnavailable())
			return
		}
		if err := s.authorize(r, v1.PermTopicMessage, ""); err != nil {
			s.failErr(w, r, err)
			return
		}
		if failureVersion == "" {
			s.failErr(w, r, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "failure_version"}))
			return
		}
		if err := s.Runs.DismissFailedRun(r.Context(), workspaceID, runID, failureVersion, principal.UserID); err != nil {
			s.failErr(w, r, err)
			return
		}
	default:
		s.failErr(w, r, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "source"}))
		return
	}

	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, map[string]any{"dismissed": true})
}

func interactionBlockTitle(block topic.MessageBlock, fallback string) string {
	if raw, ok := block["title"].(string); ok && strings.TrimSpace(raw) != "" {
		return strings.TrimSpace(raw)
	}
	return fallback
}

func interactionBlockSubtitle(block topic.MessageBlock) string {
	if raw, ok := block["description"].(string); ok && strings.TrimSpace(raw) != "" {
		return strings.TrimSpace(raw)
	}
	return ""
}

func interactionBlockSeverity(block topic.MessageBlock) string {
	if raw, ok := block["severity"].(string); ok {
		return strings.TrimSpace(raw)
	}
	return ""
}
