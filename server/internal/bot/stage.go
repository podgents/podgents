package bot

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/agent"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// AuthorizeStage verifies workspace, Bot visibility, CanUse permission, session isolation,
// and target machine readiness for remote browser/desktop relay streaming or control.
func (s *Service) AuthorizeStage(ctx context.Context, workspaceID, agentID string, actor Actor, requestedSession, takeoverID string) (StageTarget, error) {
	if err := s.requireStageHumanMember(ctx, workspaceID, actor); err != nil {
		return StageTarget{}, err
	}
	item, err := s.loadAccessibleAgent(ctx, workspaceID, agentID, actor, true)
	if err != nil {
		return StageTarget{}, err
	}
	cfg, found, err := loadBotRow(ctx, s.pool, workspaceID, agentID, false)
	if err != nil {
		return StageTarget{}, err
	}
	if !found || !cfg.Enabled {
		return StageTarget{}, conflict("bot_disabled")
	}

	isManager := isAgentManager(item, actor)
	defaultSession := BrowserSessionName(agentID)
	sessionName, trimmedTakeover, err := s.resolveStageSession(ctx, workspaceID, agentID, "", defaultSession, requestedSession, takeoverID, true, isManager)
	if err != nil {
		return StageTarget{}, err
	}

	machineID, resolvedSession, routedToPool, err := s.resolveVirtualDesktopStageTarget(ctx, workspaceID, agentID, sessionName, item, cfg)
	if err != nil {
		return StageTarget{}, err
	}
	sessionName = resolvedSession
	if !routedToPool {
		machineID, err = s.resolveBotMachineID(ctx, workspaceID, item, cfg)
		if err != nil {
			return StageTarget{}, err
		}
		if machineID == "" {
			return StageTarget{}, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
				"reason": "machine_missing",
			})
		}
	}

	machineName, err := s.verifyStageMachine(ctx, workspaceID, machineID, actor, routedToPool)
	if err != nil {
		return StageTarget{}, err
	}

	return StageTarget{
		WorkspaceID: workspaceID,
		AgentID:     item.ID,
		AgentName:   item.Name,
		MachineID:   machineID,
		MachineName: machineName,
		SessionName: sessionName,
		TakeoverID:  trimmedTakeover,
		UserID:      actor.UserID,
		UserName:    loadUserDisplayName(ctx, s.pool, actor.UserID),
		IsManager:   isManager,
	}, nil
}

// AuthorizeStageRead checks workspace, Bot visibility, and CanUse permission without failing on offline machines.
func (s *Service) AuthorizeStageRead(ctx context.Context, workspaceID, agentID string, actor Actor) (agent.Agent, error) {
	if actor.Kind != "user" {
		return agent.Agent{}, forbidden("stage_human_only")
	}
	return s.loadAccessibleAgent(ctx, workspaceID, agentID, actor, true)
}

// AuthorizeVirtualDesktop validates whether actor may view or manage a Bot's pooled virtual desktop.
func (s *Service) AuthorizeVirtualDesktop(ctx context.Context, workspaceID, agentID string, actor Actor, manageRequired bool) (agent.Agent, error) {
	if actor.Kind == "agent" {
		if actor.ID != agentID {
			return agent.Agent{}, forbidden("bot_self_only")
		}
		item, err := s.loadAccessibleAgent(ctx, workspaceID, agentID, actor, false)
		if err != nil {
			return agent.Agent{}, err
		}
		cfg, found, err := loadBotRow(ctx, s.pool, workspaceID, agentID, false)
		if err != nil {
			return agent.Agent{}, err
		}
		if !found || !cfg.Enabled {
			return agent.Agent{}, conflict("bot_disabled")
		}
		return item, nil
	}
	if actor.Kind != "user" {
		return agent.Agent{}, forbidden("origin_user_required")
	}
	item, err := s.loadAccessibleAgent(ctx, workspaceID, agentID, actor, true)
	if err != nil {
		return agent.Agent{}, err
	}
	if manageRequired && !isAgentManager(item, actor) {
		return agent.Agent{}, forbidden("bot_manage_required")
	}
	return item, nil
}

// AuthorizeTopicStage verifies workspace membership, topic visibility, participant membership,
// agent access, session isolation, and target machine readiness for a topic's live stage relay.
func (s *Service) AuthorizeTopicStage(ctx context.Context, workspaceID, topicID, agentID string, actor Actor, requestedSession, takeoverID string) (StageTarget, error) {
	if actor.Kind != "user" {
		return StageTarget{}, forbidden("stage_human_only")
	}
	if _, err := uuid.Parse(actor.UserID); err != nil {
		return StageTarget{}, forbidden("origin_user_required")
	}
	if _, err := uuid.Parse(topicID); err != nil {
		return StageTarget{}, notFound("topic")
	}
	if _, err := uuid.Parse(agentID); err != nil {
		return StageTarget{}, notFound("agent")
	}
	if err := s.requireStageHumanMember(ctx, workspaceID, actor); err != nil {
		return StageTarget{}, err
	}

	var topicTitle, topicKind, visibility string
	var userIsParticipant, agentIsParticipant bool
	err := s.pool.QueryRow(ctx, `
		SELECT t.title, t.kind, t.visibility,
		       EXISTS (
		         SELECT 1 FROM topic_participants tp
		         WHERE tp.workspace_id = t.workspace_id AND tp.topic_id = t.id
		           AND tp.participant_kind = 'user' AND tp.participant_id = $3
		       ),
		       (
		         EXISTS (
		           SELECT 1 FROM topic_participants tp
		           WHERE tp.workspace_id = t.workspace_id AND tp.topic_id = t.id
		             AND tp.participant_kind = 'agent' AND tp.participant_id = $4
		         )
		         OR EXISTS (
		           SELECT 1 FROM runs r
		           WHERE r.workspace_id = t.workspace_id AND r.topic_id = t.id AND r.agent_id = $4
		         )
		       )
		FROM topics t
		WHERE t.workspace_id = $1 AND t.id = $2 AND t.deleted_at IS NULL`,
		workspaceID, topicID, actor.UserID, agentID).Scan(&topicTitle, &topicKind, &visibility, &userIsParticipant, &agentIsParticipant)
	if sqlkit.IsNotFound(err) {
		return StageTarget{}, notFound("topic")
	}
	if err != nil {
		return StageTarget{}, unavailable()
	}
	if visibility == "private" && !userIsParticipant {
		return StageTarget{}, notFound("topic")
	}
	if !agentIsParticipant {
		return StageTarget{}, notFound("agent")
	}

	item, err := s.loadAccessibleAgent(ctx, workspaceID, agentID, actor, true)
	if err != nil {
		return StageTarget{}, err
	}
	cfg, botFound, err := loadBotRow(ctx, s.pool, workspaceID, agentID, false)
	if err != nil {
		return StageTarget{}, err
	}
	botEnabled := botFound && cfg.Enabled

	isManager := isAgentManager(item, actor)
	defaultSession := v1.DefaultTopicBrowserSessionName(topicID, topicKind, agentID, botEnabled)
	sessionName, trimmedTakeover, err := s.resolveStageSession(ctx, workspaceID, agentID, topicID, defaultSession, requestedSession, takeoverID, botEnabled, isManager)
	if err != nil {
		return StageTarget{}, err
	}

	var machineID string
	routedToPool := false
	if botEnabled {
		poolMachineID, poolSession, routed, poolErr := s.resolveVirtualDesktopStageTarget(ctx, workspaceID, agentID, sessionName, item, cfg)
		if poolErr != nil {
			return StageTarget{}, poolErr
		}
		if routed {
			machineID = poolMachineID
			sessionName = poolSession
			routedToPool = true
		}
	}
	if !routedToPool {
		machineID, err = s.resolveTopicAgentMachineID(ctx, workspaceID, topicID, item)
		if err != nil {
			return StageTarget{}, err
		}
		if machineID == "" {
			return StageTarget{}, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
				"reason":       "machine_missing",
				"session_name": sessionName,
			})
		}
	}
	machineName, err := s.verifyStageMachine(ctx, workspaceID, machineID, actor, routedToPool)
	if err != nil {
		var stageErr v1.APIError
		if errors.As(err, &stageErr) && stageErr.Code == v1.ErrPrecondition {
			details := map[string]any{"session_name": sessionName}
			for k, v := range stageErr.Details {
				details[k] = v
			}
			return StageTarget{}, v1.NewAPIError(v1.ErrPrecondition, details)
		}
		return StageTarget{}, err
	}

	return StageTarget{
		WorkspaceID: workspaceID,
		TopicID:     topicID,
		TopicTitle:  topicTitle,
		AgentID:     item.ID,
		AgentName:   item.Name,
		MachineID:   machineID,
		MachineName: machineName,
		SessionName: sessionName,
		TakeoverID:  trimmedTakeover,
		UserID:      actor.UserID,
		UserName:    loadUserDisplayName(ctx, s.pool, actor.UserID),
		IsManager:   isManager,
	}, nil
}

func (s *Service) resolveStageSession(ctx context.Context, workspaceID, agentID, topicID, defaultSession, requestedSession, takeoverID string, botEnabled, isManager bool) (string, string, error) {
	sessionName := strings.TrimSpace(requestedSession)
	trimmedTakeover := strings.TrimSpace(takeoverID)
	if trimmedTakeover != "" {
		if _, err := uuid.Parse(trimmedTakeover); err != nil {
			return "", "", notFound("takeover")
		}
		tk, err := loadTakeoverByID(ctx, s.pool, workspaceID, agentID, trimmedTakeover, false)
		if err != nil {
			return "", "", err
		}
		if topicID != "" && tk.TopicID != topicID {
			return "", "", notFound("takeover")
		}
		if sessionName == "" && tk.SessionName != "" {
			sessionName = tk.SessionName
		}
	}
	if sessionName == "" {
		sessionName = defaultSession
	}
	if !ValidateBrowserSessionName(sessionName) {
		return "", "", invalid("session_name", "invalid_session_name")
	}
	isAllowedVDesktop := sessionName == v1.VirtualDesktopStageSession || (botEnabled && v1.IsVirtualDesktopStageSession(sessionName))
	if sessionName != defaultSession && !isAllowedVDesktop && !v1.IsHostDesktopStageSession(sessionName) && !isManager {
		allowed := false
		if botEnabled {
			var err error
			if topicID != "" {
				allowed, err = sqlkit.QueryScalar[bool](ctx, s.pool, `
					SELECT EXISTS (
						SELECT 1 FROM agent_bot_takeovers
						WHERE workspace_id = $1 AND agent_id = $2
						  AND topic_id = $3
						  AND session_name = $4
						  AND status IN ('pending', 'in_control')
						  AND expires_at > $5
					)`, workspaceID, agentID, topicID, sessionName, s.now().UTC())
			} else {
				allowed, err = sqlkit.QueryScalar[bool](ctx, s.pool, `
					SELECT EXISTS (
						SELECT 1 FROM agent_bot_takeovers
						WHERE workspace_id = $1 AND agent_id = $2
						  AND session_name = $3
						  AND status IN ('pending', 'in_control')
						  AND expires_at > $4
					)`, workspaceID, agentID, sessionName, s.now().UTC())
			}
			if err != nil {
				return "", "", unavailable()
			}
		}
		if !allowed {
			return "", "", forbidden("stage_session_forbidden")
		}
	}
	return sessionName, trimmedTakeover, nil
}
