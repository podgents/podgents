package machine

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

var (
	knownQuotaKinds = map[string]bool{
		v1.QuotaKindSubscription:  true,
		v1.QuotaKindAPICredit:     true,
		v1.QuotaKindWorkspaceCap:  true,
		v1.QuotaKindLocalEstimate: true,
		v1.QuotaKindUnknown:       true,
	}
	knownQuotaStatuses = map[string]bool{
		v1.QuotaStatusOK:           true,
		v1.QuotaStatusWarning:      true,
		v1.QuotaStatusExhausted:    true,
		v1.QuotaStatusUnavailable:  true,
		v1.QuotaStatusUnconfigured: true,
	}
)

// normalizeToolQuotas validates and normalizes daemon-reported tool quotas.
func normalizeToolQuotas(in []v1.ToolQuota, now time.Time) []v1.ToolQuota {
	if len(in) == 0 {
		return nil
	}
	out := make([]v1.ToolQuota, 0, len(in))
	seen := make(map[string]bool, len(in))
	for _, q := range in {
		tool := strings.TrimSpace(q.Tool)
		if !knownTools[tool] || seen[tool] {
			continue
		}
		seen[tool] = true
		kind := strings.TrimSpace(q.Kind)
		if !knownQuotaKinds[kind] {
			kind = v1.QuotaKindUnknown
		}
		status := strings.TrimSpace(q.Status)
		if !knownQuotaStatuses[status] {
			status = v1.QuotaStatusUnavailable
		}
		windows := make([]v1.QuotaWindow, 0, len(q.Windows))
		for _, w := range q.Windows {
			if strings.TrimSpace(w.Key) == "" {
				continue
			}
			if w.ResetsAt != nil {
				utc := w.ResetsAt.UTC()
				w.ResetsAt = &utc
			}
			windows = append(windows, w)
		}
		detectedAt := q.DetectedAt.UTC()
		if detectedAt.IsZero() {
			detectedAt = now
		}
		out = append(out, v1.ToolQuota{
			Tool:       tool,
			Provider:   truncateRunes(strings.TrimSpace(q.Provider), 64),
			Kind:       kind,
			Plan:       truncateRunes(strings.TrimSpace(q.Plan), 64),
			Status:     status,
			Windows:    windows,
			Balance:    q.Balance,
			Source:     truncateRunes(strings.TrimSpace(q.Source), 64),
			Detail:     truncateRunes(strings.TrimSpace(q.Detail), 240),
			DetectedAt: detectedAt,
		})
	}
	return out
}

func upsertToolQuotasTx(ctx context.Context, tx pgx.Tx, workspaceID, machineID string, quotas []v1.ToolQuota, now time.Time) error {
	batch := &pgx.Batch{}
	for _, q := range quotas {
		windowsJSON, err := json.Marshal(q.Windows)
		if err != nil {
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
		var balanceJSON []byte
		if q.Balance != nil {
			balanceJSON, err = json.Marshal(q.Balance)
			if err != nil {
				return v1.NewAPIError(v1.ErrInternal, nil)
			}
		}
		batch.Queue(`
			INSERT INTO machine_tool_quotas (
				workspace_id, machine_id, tool, provider, quota_kind, plan, status,
				windows, balance, source, detail, detected_at, updated_at
			) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)
			ON CONFLICT (workspace_id, machine_id, tool) DO UPDATE
			SET provider = EXCLUDED.provider,
			    quota_kind = EXCLUDED.quota_kind,
			    plan = EXCLUDED.plan,
			    status = EXCLUDED.status,
			    windows = EXCLUDED.windows,
			    balance = EXCLUDED.balance,
			    source = EXCLUDED.source,
			    detail = EXCLUDED.detail,
			    detected_at = EXCLUDED.detected_at,
			    updated_at = EXCLUDED.updated_at`,
			workspaceID, machineID, q.Tool, q.Provider, q.Kind, q.Plan, q.Status,
			windowsJSON, balanceJSON, q.Source, q.Detail, q.DetectedAt, now)
	}
	if err := sqlkit.ExecBatch(ctx, tx, batch); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	return nil
}

// loadWorkspaceQuotas loads all stored tool quotas grouped by machine_id.
func loadWorkspaceQuotas(ctx context.Context, q *pgxpool.Pool, workspaceID string) (map[string][]v1.ToolQuota, error) {
	out, err := sqlkit.QueryGrouped(ctx, q, `
		SELECT machine_id::text, tool, provider, quota_kind, plan, status,
		       windows, balance, source, detail, detected_at
		FROM machine_tool_quotas
		WHERE workspace_id = $1
		ORDER BY machine_id, tool`,
		func(sc sqlkit.Scanner) (string, v1.ToolQuota, error) {
			var machineID string
			var item v1.ToolQuota
			var windowsJSON, balanceJSON []byte
			if err := sc.Scan(&machineID, &item.Tool, &item.Provider, &item.Kind, &item.Plan, &item.Status,
				&windowsJSON, &balanceJSON, &item.Source, &item.Detail, &item.DetectedAt); err != nil {
				return "", v1.ToolQuota{}, v1.NewAPIError(v1.ErrInternal, nil)
			}
			item.DetectedAt = item.DetectedAt.UTC()
			item.Windows = []v1.QuotaWindow{}
			if len(windowsJSON) > 0 {
				_ = json.Unmarshal(windowsJSON, &item.Windows)
			}
			if len(balanceJSON) > 0 {
				var b v1.QuotaBalance
				if json.Unmarshal(balanceJSON, &b) == nil {
					item.Balance = &b
				}
			}
			return machineID, item, nil
		}, workspaceID)
	if err != nil {
		return nil, wrapAPIError(err, v1.ErrUnavailable)
	}
	return out, nil
}
