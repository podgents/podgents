package stats

import (
	"context"
	"encoding/json"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/modelquota"
)

// MachineToolQuota is one tool's quota snapshot enriched with its host machine metadata.
type MachineToolQuota struct {
	MachineID   string       `json:"machine_id"`
	MachineName string       `json:"machine_name"`
	MachineKind string       `json:"machine_kind"`
	DaemonState string       `json:"daemon_state"`
	Quota       v1.ToolQuota `json:"quota"`
}

// QuotaSummary counts runtimes across quota health buckets.
type QuotaSummary struct {
	Total        int `json:"total"`
	Healthy      int `json:"healthy"`
	Warning      int `json:"warning"`
	Exhausted    int `json:"exhausted"`
	Unavailable  int `json:"unavailable"`
	Unconfigured int `json:"unconfigured"`
}

// QuotasOverview aggregates machine tool quotas and workspace model service quota usage.
type QuotasOverview struct {
	Summary       QuotaSummary          `json:"summary"`
	MachineQuotas []MachineToolQuota    `json:"machine_quotas"`
	ModelService  *modelquota.UsageView `json:"model_service,omitempty"`
}

// Quotas returns all active machines' tool quotas and optional workspace model service usage.
func (s *Service) Quotas(ctx context.Context, workspaceID string, modelService *modelquota.UsageView) (QuotasOverview, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT m.id::text, m.name, m.kind, m.daemon_state, m.last_seen_at,
		       q.tool, q.provider, q.quota_kind, q.plan, q.status,
		       q.windows, q.balance, q.source, q.detail, q.detected_at
		FROM machine_tool_quotas q
		JOIN machines m ON m.workspace_id = q.workspace_id AND m.id = q.machine_id
		WHERE q.workspace_id = $1 AND m.revoked_at IS NULL
		ORDER BY m.name, q.tool`, workspaceID)
	if err != nil {
		return QuotasOverview{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()

	now := s.now()
	out := QuotasOverview{
		MachineQuotas: make([]MachineToolQuota, 0),
		ModelService:  modelService,
	}
	for rows.Next() {
		var (
			item        MachineToolQuota
			lastSeen    *time.Time
			windowsJSON []byte
			balanceJSON []byte
		)
		if err := rows.Scan(
			&item.MachineID, &item.MachineName, &item.MachineKind, &item.DaemonState, &lastSeen,
			&item.Quota.Tool, &item.Quota.Provider, &item.Quota.Kind, &item.Quota.Plan, &item.Quota.Status,
			&windowsJSON, &balanceJSON, &item.Quota.Source, &item.Quota.Detail, &item.Quota.DetectedAt,
		); err != nil {
			return QuotasOverview{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if lastSeen == nil {
			item.DaemonState = "unknown"
		} else if now.Sub(lastSeen.UTC()) > s.opts.OfflineAfter {
			item.DaemonState = "offline"
		} else {
			item.DaemonState = "online"
		}
		item.Quota.DetectedAt = item.Quota.DetectedAt.UTC()
		item.Quota.Windows = []v1.QuotaWindow{}
		if len(windowsJSON) > 0 {
			_ = json.Unmarshal(windowsJSON, &item.Quota.Windows)
		}
		if len(balanceJSON) > 0 {
			var b v1.QuotaBalance
			if json.Unmarshal(balanceJSON, &b) == nil {
				item.Quota.Balance = &b
			}
		}

		out.Summary.Total++
		switch item.Quota.Status {
		case v1.QuotaStatusOK:
			out.Summary.Healthy++
		case v1.QuotaStatusWarning:
			out.Summary.Warning++
		case v1.QuotaStatusExhausted:
			out.Summary.Exhausted++
		case v1.QuotaStatusUnconfigured:
			out.Summary.Unconfigured++
		default:
			out.Summary.Unavailable++
		}
		out.MachineQuotas = append(out.MachineQuotas, item)
	}
	if err := rows.Err(); err != nil {
		return QuotasOverview{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return out, nil
}
