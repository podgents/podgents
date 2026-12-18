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
	"github.com/podgents/podgents/server/internal/topic"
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

// handleListTriage aggregates actionable workspace blockers across elevations, takeovers, interactions, alerts, and failures.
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
	fetchLimit := func(kind string) int {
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
		mu                                                                  sync.Mutex
		wg                                                                  sync.WaitGroup
		elevations, takeovers, interactions, alerts, runFailures, autoFails []triageItem
		elevTotal, takeoverTotal, interactionTotal, alertTotal              int
		runFailTotal, autoFailTotal, attemptedSources, failedSources        int
		failedKinds                                                         = make(map[string]bool)
	)

	collect := func(kind, source string, fetch func(context.Context) ([]triageItem, int, error), dst *[]triageItem, dstTotal *int) {
		attemptedSources++
		wg.Add(1)
		go func() {
			defer wg.Done()
			items, count, err := fetch(r.Context())
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				s.Logger.Warn("triage_collect_failed", "kind", source, "error", err)
				failedSources++
				failedKinds[kind] = true
				return
			}
			*dst = items
			*dstTotal = count
		}()
	}

	if s.Agents != nil {
		n := fetchLimit(triageKindElevation)
		collect(triageKindElevation, triageKindElevation, func(ctx context.Context) ([]triageItem, int, error) {
			return s.collectTriageElevations(ctx, workspaceID, principal.UserID, membership, n)
		}, &elevations, &elevTotal)
	}
	if s.Bots != nil {
		n := fetchLimit(triageKindTakeover)
		collect(triageKindTakeover, triageKindTakeover, func(ctx context.Context) ([]triageItem, int, error) {
			return s.collectTriageTakeovers(ctx, workspaceID, botActor, n)
		}, &takeovers, &takeoverTotal)
	}
	if s.Topics != nil && canTopics {
		n := fetchLimit(triageKindInteraction)
		collect(triageKindInteraction, triageKindInteraction, func(ctx context.Context) ([]triageItem, int, error) {
			return s.collectTriageInteractions(ctx, workspaceID, principal.UserID, n)
		}, &interactions, &interactionTotal)
	}
	if canReadAlerts {
		n := fetchLimit(triageKindAlert)
		collect(triageKindAlert, triageKindAlert, func(ctx context.Context) ([]triageItem, int, error) {
			return s.collectTriageAlerts(ctx, workspaceID, alertHasInfra, alertAllApps, alertAllowedAppIDs, canRespondAlert, n)
		}, &alerts, &alertTotal)
	}
	if s.Runs != nil && canTopics {
		n := fetchLimit(triageKindFailure)
		collect(triageKindFailure, "run_failure", func(ctx context.Context) ([]triageItem, int, error) {
			return s.collectTriageRunFailures(ctx, workspaceID, principal.UserID, n)
		}, &runFailures, &runFailTotal)
	}
	if s.Workflows != nil && canAutomations {
		n := fetchLimit(triageKindFailure)
		collect(triageKindFailure, "automation_failure", func(ctx context.Context) ([]triageItem, int, error) {
			return s.collectTriageWorkflowFailures(ctx, workspaceID, principal.UserID, n)
		}, &autoFails, &autoFailTotal)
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

	failures := make([]triageItem, 0, len(runFailures)+len(autoFails))
	failures = append(failures, runFailures...)
	failures = append(failures, autoFails...)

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
		combined, matchingTotal = elevations, counts.Elevation
	case triageKindTakeover:
		combined, matchingTotal = takeovers, counts.Takeover
	case triageKindInteraction:
		combined, matchingTotal = interactions, counts.Interaction
	case triageKindAlert:
		combined, matchingTotal = alerts, counts.Alert
	case triageKindFailure:
		combined, matchingTotal = failures, counts.Failure
	default:
		combined = make([]triageItem, 0, len(elevations)+len(takeovers)+len(interactions)+len(alerts)+len(failures))
		combined = append(combined, elevations...)
		combined = append(combined, takeovers...)
		combined = append(combined, interactions...)
		combined = append(combined, alerts...)
		combined = append(combined, failures...)
		matchingTotal = total
	}

	sortTriageItems(combined)

	page := []triageItem{}
	if offset < len(combined) {
		page = combined[offset:min(len(combined), offset+limit)]
	}
	hasMore := offset+len(page) < matchingTotal && offset+len(page) < maxTriageFetch

	s.respondJSON(w, r, http.StatusOK, triageResponse{
		Total:            total,
		Counts:           counts,
		Items:            page,
		HasMore:          hasMore,
		UnavailableKinds: unavailableKinds,
	})
}

func sortTriageItems(items []triageItem) {
	slices.SortFunc(items, func(a, b triageItem) int {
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
}

type dismissTriageFailureRequest struct {
	Source         string `json:"source"`
	RunID          string `json:"run_id"`
	WorkflowID     string `json:"workflow_id,omitempty"`
	FailureVersion string `json:"failure_version,omitempty"`
}

// handleDismissTriageFailure clears a pending failed agent or automation run from the triage inbox.
func (s *Server) handleDismissTriageFailure(w http.ResponseWriter, r *http.Request) {
	principal, ok := principalFrom(r.Context())
	if !ok {
		s.failErr(w, r, v1.NewAPIError(v1.ErrUnauthorized, nil))
		return
	}
	workspaceID := pathParam(r, "workspace_id")
	body, ok := decodeJSON[dismissTriageFailureRequest](s, w, r)
	if !ok {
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
		if _, _, ok := s.guard(w, r, s.Workflows != nil, v1.PermAutomationManage); !ok {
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
		if _, _, ok := s.guard(w, r, s.Runs != nil, v1.PermTopicMessage); !ok {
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

	s.respondJSON(w, r, http.StatusOK, map[string]any{"dismissed": true})
}
