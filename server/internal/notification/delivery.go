package notification

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/podgents/podgents/server/internal/sqlkit"
)

type memberLocale struct {
	UserID  string
	Locale  string
	Enabled *bool
}

type deliveredRow struct {
	UserID    string
	Sequence  int64
	ID        string
	Title     string
	Body      string
	CreatedAt time.Time
}

// Publish filters recipients by their personal preferences, persists notifications in a single
// batch insert, and broadcasts each persisted row to that user's live stream.
func (s *Service) Publish(ctx context.Context, in Input) error {
	if s == nil || s.pool == nil {
		return nil
	}
	in.WorkspaceID = strings.TrimSpace(in.WorkspaceID)
	in.Type = strings.TrimSpace(in.Type)
	if in.WorkspaceID == "" || in.Type == "" || len(in.Recipients) == 0 {
		return nil
	}
	spec, catalogued := TypeByKey(in.Type)
	category := strings.TrimSpace(in.Category)
	if category == "" {
		category = spec.Category
	}
	if category == "" {
		category = "system"
	}
	severity := strings.TrimSpace(in.Severity)
	if severity == "" {
		severity = spec.Severity
	}
	if severity == "" {
		severity = "info"
	}

	recipients := uniqueIDs(in.Recipients)
	if len(recipients) == 0 {
		return nil
	}
	members, err := s.recipientsWithPreferences(ctx, in.WorkspaceID, in.Type, recipients)
	if err != nil {
		return err
	}
	if len(members) == 0 {
		return nil
	}

	metadata := in.Metadata
	if metadata == nil {
		metadata = map[string]any{}
	}
	metadataJSON, err := json.Marshal(metadata)
	if err != nil {
		return err
	}

	userIDs := make([]string, 0, len(members))
	titles := make([]string, 0, len(members))
	bodies := make([]string, 0, len(members))
	for _, member := range members {
		if member.Enabled != nil {
			if !*member.Enabled {
				continue
			}
		} else if catalogued && !spec.DefaultEnabled {
			continue
		}
		title := in.Title
		if title == "" {
			if catalogued {
				title = renderTitle(member.Locale, in.Type, metadata)
			} else {
				title = in.Type
			}
		}
		body := in.Body
		if body == "" && catalogued {
			body = renderBody(member.Locale, in.Type, metadata)
		}
		userIDs = append(userIDs, member.UserID)
		titles = append(titles, title)
		bodies = append(bodies, body)
	}
	if len(userIDs) == 0 {
		return nil
	}

	delivered, err := sqlkit.QueryAllCap(ctx, s.pool, len(userIDs), `
		INSERT INTO notifications (
			workspace_id, recipient_user_id, category, type, severity,
			title, body, link, metadata, event_id, created_at
		)
		SELECT $1, r.user_id::uuid, $2, $3, $4,
		       r.title, r.body, $5, $6, NULLIF($7, '')::uuid, $8
		FROM unnest($9::text[], $10::text[], $11::text[]) AS r(user_id, title, body)
		ON CONFLICT (workspace_id, recipient_user_id, event_id) DO NOTHING
		RETURNING recipient_user_id::text, seq, id::text, title, body, created_at`,
		func(s sqlkit.Scanner) (deliveredRow, error) {
			var row deliveredRow
			err := s.Scan(&row.UserID, &row.Sequence, &row.ID, &row.Title, &row.Body, &row.CreatedAt)
			return row, err
		},
		in.WorkspaceID, category, in.Type, severity,
		in.Link, metadataJSON, in.EventID, s.now(),
		userIDs, titles, bodies)
	if err != nil {
		return err
	}

	for _, row := range delivered {
		item := Item{
			Sequence:  row.Sequence,
			ID:        row.ID,
			Category:  category,
			Type:      in.Type,
			Severity:  severity,
			Title:     row.Title,
			Body:      row.Body,
			Link:      in.Link,
			Metadata:  metadata,
			CreatedAt: row.CreatedAt.UTC(),
		}
		s.hub.Publish(in.WorkspaceID, row.UserID, Event{Kind: EventNotification, Notification: &item})
		if s.pushHook != nil {
			hook := s.pushHook
			wsID := in.WorkspaceID
			uid := row.UserID
			copied := item
			go func() {
				pushCtx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
				defer cancel()
				hook(pushCtx, wsID, uid, copied)
			}()
		}
	}
	return nil
}

// MachineConnected reports a successful enrollment to the person who created the connect instruction.
func (s *Service) MachineConnected(ctx context.Context, workspaceID, machineID, recipientID string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	var name, hostname, osName, arch, kind string
	err := s.pool.QueryRow(ctx, `
		SELECT name, coalesce(hostname, ''), os, arch, kind FROM machines
		WHERE workspace_id = $1 AND id = $2 AND revoked_at IS NULL`, workspaceID, machineID).Scan(
		&name, &hostname, &osName, &arch, &kind)
	if err != nil {
		return
	}
	platform := strings.Trim(strings.TrimSpace(osName)+"/"+strings.TrimSpace(arch), "/")
	_ = s.Publish(ctx, Input{
		WorkspaceID: workspaceID, Type: TypeMachineConnected, Recipients: []string{recipientID},
		Link: machineLink(kind, machineID), Metadata: map[string]any{
			"machine_id": machineID, "machine_name": name, "hostname": hostname, "platform": platform,
		},
	})
}

// MachineConnectFailed reports an expired or already consumed connect instruction to its creator.
func (s *Service) MachineConnectFailed(ctx context.Context, workspaceID, recipientID, machineName, reason string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_ = s.Publish(ctx, Input{
		WorkspaceID: workspaceID, Type: TypeMachineConnectFail, Recipients: []string{recipientID},
		Link: "infra/machines", Metadata: map[string]any{
			"machine_name": machineName, "reason": reason,
		},
	})
}

// MachineDisconnected reports a machine that stopped heartbeating. The owner of a desktop runtime
// is notified; shared machines notify the person who enrolled them, falling back to workspace admins.
func (s *Service) MachineDisconnected(ctx context.Context, workspaceID, machineID string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	var name, hostname, ownerID, creatorID, kind string
	err := s.pool.QueryRow(ctx, `
		SELECT m.name, coalesce(m.hostname, ''), coalesce(m.owner_user_id::text, ''),
		       coalesce((
		           SELECT t.created_by::text FROM machine_connect_tokens t
		           WHERE t.workspace_id = m.workspace_id AND t.machine_id = m.id
		           ORDER BY t.used_at DESC NULLS LAST, t.created_at DESC
		           LIMIT 1
		       ), ''), m.kind
		FROM machines m
		WHERE m.workspace_id = $1 AND m.id = $2 AND m.revoked_at IS NULL`, workspaceID, machineID).Scan(
		&name, &hostname, &ownerID, &creatorID, &kind)
	if err != nil {
		return
	}
	candidates := make([]string, 0, 2)
	if ownerID != "" {
		candidates = append(candidates, ownerID)
	} else if creatorID != "" {
		candidates = append(candidates, creatorID)
	}
	var recipients []string
	if len(candidates) > 0 {
		active, activeErr := s.activeRecipients(ctx, workspaceID, candidates)
		if activeErr != nil {
			return
		}
		for _, member := range active {
			recipients = append(recipients, member.UserID)
		}
	}
	if len(recipients) == 0 {
		recipients, err = s.Admins(ctx, workspaceID)
		if err != nil {
			return
		}
	}
	_ = s.Publish(ctx, Input{
		WorkspaceID: workspaceID, Type: TypeMachineDisconnected, Recipients: recipients,
		Link: machineLink(kind, machineID), Metadata: map[string]any{
			"machine_id": machineID, "machine_name": name, "hostname": hostname,
		},
	})
}

// machineLink returns the infrastructure detail link for machines the workspace lists. The
// official runtime is internal and has no machine page.
func machineLink(kind, machineID string) string {
	if kind == "official" {
		return ""
	}
	return "infra/machines/" + machineID
}

// Admins returns active workspace admins and superadmins.
func (s *Service) Admins(ctx context.Context, workspaceID string) ([]string, error) {
	return sqlkit.QueryScalars[string](ctx, s.pool, `
		SELECT user_id::text FROM workspace_members
		WHERE workspace_id = $1 AND removed_at IS NULL AND role IN ('admin', 'superadmin')
		ORDER BY user_id`, workspaceID)
}

func (s *Service) activeRecipients(ctx context.Context, workspaceID string, ids []string) ([]memberLocale, error) {
	return sqlkit.QueryAllCap(ctx, s.pool, len(ids), `
		SELECT wm.user_id::text, u.locale
		FROM workspace_members wm
		JOIN users u ON u.id = wm.user_id
		WHERE wm.workspace_id = $1 AND wm.removed_at IS NULL AND wm.user_id::text = ANY($2)`,
		func(s sqlkit.Scanner) (memberLocale, error) {
			var item memberLocale
			err := s.Scan(&item.UserID, &item.Locale)
			return item, err
		}, workspaceID, ids)
}

func (s *Service) recipientsWithPreferences(ctx context.Context, workspaceID, typeKey string, ids []string) ([]memberLocale, error) {
	return sqlkit.QueryAllCap(ctx, s.pool, len(ids), `
		SELECT wm.user_id::text, u.locale, np.enabled
		FROM workspace_members wm
		JOIN users u ON u.id = wm.user_id
		LEFT JOIN notification_preferences np
		  ON np.workspace_id = wm.workspace_id AND np.user_id = wm.user_id AND np.type = $2
		WHERE wm.workspace_id = $1 AND wm.removed_at IS NULL AND wm.user_id::text = ANY($3)`,
		func(s sqlkit.Scanner) (memberLocale, error) {
			var item memberLocale
			err := s.Scan(&item.UserID, &item.Locale, &item.Enabled)
			return item, err
		}, workspaceID, typeKey, ids)
}

func uniqueIDs(ids []string) []string {
	return sqlkit.UniqueNonEmpty(ids)
}
