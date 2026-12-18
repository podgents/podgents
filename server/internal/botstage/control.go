package botstage

import (
	"errors"
	"fmt"
	"math"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// AcquireControl grants exclusive input control to one viewer, enforcing a single controller
// per Bot across all active sessions in the workspace. The boolean return reports whether a
// new lease was created (false on idempotent re-acquire by the same viewer).
func (s *Service) AcquireControl(sessionID, viewerID, userID, userName, takeoverID string) (ControllerInfo, bool, error) {
	now := s.opts.Now().UTC()
	s.mu.Lock()
	defer s.mu.Unlock()

	ss, ok := s.byID[sessionID]
	if !ok || ss.state == SessionClosed {
		return ControllerInfo{}, false, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "stage_session_closed"})
	}
	if _, ok := ss.viewers[viewerID]; !ok {
		return ControllerInfo{}, false, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "stage_viewer_missing"})
	}

	// Enforce single active controller per (workspace, agent) across all open sessions.
	for _, other := range s.byKey {
		if other.state == SessionClosed || other.controller == nil {
			continue
		}
		if other.key.workspaceID != ss.key.workspaceID || other.key.agentID != ss.key.agentID {
			continue
		}
		if now.Sub(other.controller.lastInputAt) >= s.opts.ControlIdleTimeout {
			released := other.releaseController("idle_timeout", now)
			other.broadcastState()
			if released != nil {
				go s.emitReleased(released)
			}
			continue
		}
		if other.id == ss.id && other.controller.viewerID == viewerID && other.controller.userID == userID {
			other.controller.lastInputAt = now
			return *other.controller.info(), false, nil
		}
		return ControllerInfo{}, false, v1.NewAPIError(v1.ErrConflict, map[string]any{
			"reason":             "stage_control_occupied",
			"controller_user_id": other.controller.userID,
			"controller_name":    other.controller.userName,
			"takeover_id":        other.controller.takeoverID,
		})
	}

	ss.controller = &controllerLease{
		userID:      userID,
		userName:    userName,
		viewerID:    viewerID,
		takeoverID:  takeoverID,
		acquiredAt:  now,
		lastInputAt: now,
	}
	ss.broadcastState()
	return *ss.controller.info(), true, nil
}

// BindControlTakeover attaches a takeover ID to an existing free controller lease held by viewerID.
func (s *Service) BindControlTakeover(sessionID, viewerID, takeoverID string) (ControllerInfo, bool) {
	if takeoverID == "" {
		return ControllerInfo{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	ss, ok := s.byID[sessionID]
	if !ok || ss.state == SessionClosed || ss.controller == nil || ss.controller.viewerID != viewerID {
		return ControllerInfo{}, false
	}
	if ss.controller.takeoverID == "" {
		ss.controller.takeoverID = takeoverID
		ss.broadcastState()
		return *ss.controller.info(), true
	}
	return *ss.controller.info(), false
}

// ReleaseControl drops the controller lock held by viewerID (or overridden by a manager).
func (s *Service) ReleaseControl(sessionID, viewerID, userID string, allowManagerOverride bool, reason string) (*ControlReleaseInfo, error) {
	now := s.opts.Now().UTC()
	s.mu.Lock()
	defer s.mu.Unlock()

	ss, ok := s.byID[sessionID]
	if !ok || ss.controller == nil {
		return nil, nil
	}
	if ss.controller.viewerID != viewerID && ss.controller.userID != userID && !allowManagerOverride {
		return nil, v1.NewAPIError(v1.ErrConflict, map[string]any{
			"reason":             "stage_control_occupied",
			"controller_user_id": ss.controller.userID,
			"controller_name":    ss.controller.userName,
		})
	}
	released := ss.releaseController(reason, now)
	ss.broadcastState()
	return released, nil
}

// ReleaseControlForTakeover clears any active stage controller lease bound to takeoverID
// (or any active controller for that Bot when takeoverID is empty).
func (s *Service) ReleaseControlForTakeover(workspaceID, agentID, takeoverID, reason string) *ControlReleaseInfo {
	now := s.opts.Now().UTC()
	s.mu.Lock()
	defer s.mu.Unlock()

	for _, ss := range s.byKey {
		if ss.state == SessionClosed || ss.controller == nil {
			continue
		}
		if ss.key.workspaceID != workspaceID || ss.key.agentID != agentID {
			continue
		}
		if takeoverID != "" && ss.controller.takeoverID != "" && ss.controller.takeoverID != takeoverID {
			continue
		}
		released := ss.releaseController(reason, now)
		ss.broadcastState()
		return released
	}
	return nil
}

// ValidateAndNormalizeInput verifies input_mouse / input_keyboard payloads before queuing them.
func ValidateAndNormalizeInput(cmd InputCommand) (InputCommand, error) {
	switch cmd.Type {
	case "input_mouse":
		switch cmd.EventType {
		case "mousePressed", "mouseReleased", "mouseMoved", "mouseWheel":
		default:
			return InputCommand{}, errors.New("invalid mouse event_type")
		}
		if cmd.X < -10000 || cmd.X > 20000 || cmd.Y < -10000 || cmd.Y > 20000 {
			return InputCommand{}, errors.New("mouse coordinates out of range")
		}
		if cmd.EventType == "mousePressed" || cmd.EventType == "mouseReleased" {
			switch cmd.Button {
			case "", "left":
				cmd.Button = "left"
			case "middle", "right":
			default:
				return InputCommand{}, errors.New("invalid mouse button")
			}
			cmd.ClickCount = min(max(cmd.ClickCount, 1), 4)
		} else {
			cmd.Button = ""
			cmd.ClickCount = 0
		}
		if cmd.EventType == "mouseWheel" {
			if math.Abs(float64(cmd.DeltaX)) > 20000 || math.Abs(float64(cmd.DeltaY)) > 20000 {
				return InputCommand{}, errors.New("wheel delta out of range")
			}
		} else {
			cmd.DeltaX = 0
			cmd.DeltaY = 0
		}
		cmd.Modifiers &= 0x0f
		cmd.Key = ""
		cmd.Code = ""
		cmd.Text = ""
		return cmd, nil

	case "input_keyboard":
		switch cmd.EventType {
		case "keyDown", "keyUp", "char":
		default:
			return InputCommand{}, errors.New("invalid keyboard event_type")
		}
		if len(cmd.Key) > maxInputKeyLen || len(cmd.Code) > maxInputKeyLen {
			return InputCommand{}, errors.New("key identifier too long")
		}
		if len([]rune(cmd.Text)) > maxInputTextRunes {
			return InputCommand{}, errors.New("text payload too long")
		}
		if cmd.EventType == "char" && cmd.Text == "" {
			return InputCommand{}, errors.New("char text required")
		}
		if (cmd.EventType == "keyDown" || cmd.EventType == "keyUp") && cmd.Key == "" && cmd.Code == "" && cmd.Text == "" {
			return InputCommand{}, errors.New("key required")
		}
		cmd.Modifiers &= 0x0f
		cmd.X, cmd.Y, cmd.ClickCount, cmd.DeltaX, cmd.DeltaY = 0, 0, 0, 0, 0
		cmd.Button = ""
		return cmd, nil

	default:
		return InputCommand{}, fmt.Errorf("unsupported input type %q", cmd.Type)
	}
}

// EnqueueInput buffers one mouse or keyboard command for the Daemon if and only if viewerID holds control.
func (s *Service) EnqueueInput(sessionID, viewerID, userID string, raw InputCommand) error {
	cmd, err := ValidateAndNormalizeInput(raw)
	if err != nil {
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "stage_input_invalid", "detail": err.Error()})
	}
	now := s.opts.Now().UTC()
	s.mu.Lock()
	defer s.mu.Unlock()

	ss, ok := s.byID[sessionID]
	if !ok || ss.state == SessionClosed {
		return v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "stage_session_closed"})
	}
	if ss.controller == nil || ss.controller.viewerID != viewerID || ss.controller.userID != userID {
		return v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "stage_control_required"})
	}
	if len(ss.inputs) >= maxInputQueue {
		if cmd.EventType == "mouseMoved" {
			return nil
		}
		// Evict the oldest mouseMoved event to make room for discrete clicks or keys.
		evicted := false
		for i, existing := range ss.inputs {
			if existing.EventType == "mouseMoved" {
				ss.inputs = append(ss.inputs[:i], ss.inputs[i+1:]...)
				evicted = true
				break
			}
		}
		if !evicted {
			return v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "stage_input_backpressure"})
		}
	}
	ss.nextInputSeq++
	cmd.Seq = ss.nextInputSeq
	ss.inputs = append(ss.inputs, cmd)
	ss.controller.lastInputAt = now
	ss.controller.inputCount++
	ss.wakeDaemon()
	return nil
}
