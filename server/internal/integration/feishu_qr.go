package integration

import (
	"context"
	"errors"
	"strings"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/feishu"
)

// BeginFeishuQR initiates Feishu's QR code PersonalAgent provisioning session for an agent.
func (s *Service) BeginFeishuQR(ctx context.Context, workspaceID, agentID string, actor Actor, in QRBeginInput) (feishu.QRRegistrationBeginResult, error) {
	if _, err := s.requireAgentManager(ctx, workspaceID, agentID, actor); err != nil {
		return feishu.QRRegistrationBeginResult{}, err
	}
	region := feishu.NormalizeRegion(in.Region)
	res, err := feishu.BeginQRRegistration(ctx, s.httpClient, region, s.feishuAccountURL)
	if err != nil {
		return feishu.QRRegistrationBeginResult{}, v1.NewAPIError(v1.ErrUnavailable, map[string]any{
			"reason": "feishu_qr_begin_failed",
			"detail": err.Error(),
		})
	}
	return res, nil
}

// PollFeishuQR polls a QR provisioning session and automatically creates the encrypted agent integration
// plus binds the scanning user's Feishu open_id once confirmed on mobile.
func (s *Service) PollFeishuQR(ctx context.Context, workspaceID, agentID string, actor Actor, in QRPollInput, meta RequestMeta) (QRPollResponse, error) {
	if _, err := s.requireAgentManager(ctx, workspaceID, agentID, actor); err != nil {
		return QRPollResponse{}, err
	}
	if strings.TrimSpace(in.DeviceCode) == "" {
		return QRPollResponse{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "device_code", "reason": "required"})
	}
	region := feishu.NormalizeRegion(in.Region)
	polled, err := feishu.PollQRRegistration(ctx, s.httpClient, region, s.feishuAccountURL, in.DeviceCode)
	if err != nil {
		return QRPollResponse{}, v1.NewAPIError(v1.ErrUnavailable, map[string]any{
			"reason": "feishu_qr_poll_failed",
			"detail": err.Error(),
		})
	}
	if polled.Status != "approved" {
		return QRPollResponse{Status: polled.Status, Error: polled.Error}, nil
	}

	autoCreate := true
	if in.AutoCreate != nil {
		autoCreate = *in.AutoCreate
	}
	if !autoCreate {
		return QRPollResponse{Status: "approved"}, nil
	}

	// Return the existing integration idempotently when the same QR approval is polled more than once.
	if existing, found, findErr := s.findByProviderAppID(ctx, workspaceID, agentID, ProviderFeishu, polled.ClientID, true); findErr != nil {
		return QRPollResponse{}, findErr
	} else if found {
		if polled.UserOpenID != "" && actor.UserID != "" {
			_ = s.upsertExternalIdentity(ctx, workspaceID, actor.UserID, ProviderFeishu, polled.UserOpenID, "", "", "", "")
		}
		return QRPollResponse{
			Status:      "approved",
			Integration: &existing,
		}, nil
	}

	cfg := map[string]any{
		"region": region,
		"app_id": polled.ClientID,
	}
	if in.SessionMode != "" {
		cfg["session_mode"] = in.SessionMode
	}
	if in.GroupPolicy != "" {
		cfg["group_policy"] = in.GroupPolicy
	}
	if in.ReplyFormat != "" {
		cfg["reply_format"] = in.ReplyFormat
	}
	if in.ReplyInThread != nil {
		cfg["reply_in_thread"] = *in.ReplyInThread
	}
	if in.IdentityMode != "" {
		cfg["identity_mode"] = in.IdentityMode
	}

	created, err := s.Create(ctx, workspaceID, agentID, actor, CreateInput{
		Provider:       ProviderFeishu,
		Name:           strings.TrimSpace(in.Name),
		ConnectionMode: ConnModeWebSocket,
		Config:         cfg,
		Secrets:        map[string]string{"app_secret": polled.ClientSecret},
		DelegatedBy:    actor.UserID,
	}, meta)
	if err != nil {
		// Handle concurrent QR polls that raced past the initial lookup before the transaction lock.
		var apiErr *v1.APIError
		if errors.As(err, &apiErr) && apiErr.Code == v1.ErrConflict && apiErr.Details["reason"] == "integration_app_already_exists" {
			if existing, found, findErr := s.findByProviderAppID(ctx, workspaceID, agentID, ProviderFeishu, polled.ClientID, true); findErr == nil && found {
				if polled.UserOpenID != "" && actor.UserID != "" {
					_ = s.upsertExternalIdentity(ctx, workspaceID, actor.UserID, ProviderFeishu, polled.UserOpenID, "", "", "", "")
				}
				return QRPollResponse{
					Status:      "approved",
					Integration: &existing,
				}, nil
			}
		}
		return QRPollResponse{}, err
	}

	// If Feishu returned the scanning user's open_id, bind their account automatically so DMs and approvals work immediately.
	if polled.UserOpenID != "" && actor.UserID != "" {
		_ = s.upsertExternalIdentity(ctx, workspaceID, actor.UserID, ProviderFeishu, polled.UserOpenID, "", "", "", "")
	}

	return QRPollResponse{
		Status:      "approved",
		Integration: &created,
	}, nil
}
