package httpapi

import (
	"context"
	"net/http"
	"strings"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/alerting"
	"github.com/podgents/podgents/server/internal/ops"
)

// collectCatalogSearch searches secondary workspace catalogs (groups, automations, infra, observability, settings).
func (s *Server) collectCatalogSearch(r *http.Request, wsID, userID string, isRun bool, q string, tokens []string, collect searchCollector) {
	canInfra := s.can(r, v1.PermInfraRead, "")

	if s.Topics != nil && s.can(r, v1.PermWorkGroupManage, "") {
		collect("work_group", func(ctx context.Context) ([]scoredSearchItem, error) {
			items, err := s.Topics.Groups().List(ctx, wsID, userID, false)
			if err != nil {
				return nil, err
			}
			out := make([]scoredSearchItem, 0, len(items))
			for _, it := range items {
				out = appendScored(out, q, tokens, searchResultItem{
					ID: it.ID, Kind: "work_group", Title: it.Name, Path: "groups/" + it.ID, Avatar: it.Avatar,
				}, it.UpdatedAt, it.Description, it.ID)
			}
			return out, nil
		})
	}
	if s.Workflows != nil && s.can(r, v1.PermAutomationManage, "") {
		collect("automation", func(ctx context.Context) ([]scoredSearchItem, error) {
			items, err := s.Workflows.List(ctx, wsID, userID, "", false)
			if err != nil {
				return nil, err
			}
			out := make([]scoredSearchItem, 0, len(items))
			for _, it := range items {
				status := "disabled"
				if it.Enabled {
					status = "enabled"
				}
				out = appendScored(out, q, tokens, searchResultItem{
					ID: it.ID, Kind: "automation", Title: it.Name, Status: status, Path: "automations/" + it.ID,
				}, it.UpdatedAt, it.Description, it.WorkGroupName, it.Trigger.Kind, it.ID)
			}
			return out, nil
		})
	}
	if canInfra {
		s.collectInfraAndObsSearch(wsID, userID, q, tokens, collect)
	}
	s.collectSettingsSearch(r, wsID, isRun, q, tokens, collect)
}

func (s *Server) collectInfraAndObsSearch(wsID, userID, q string, tokens []string, collect searchCollector) {
	if s.Machines != nil {
		collect("machine", func(ctx context.Context) ([]scoredSearchItem, error) {
			items, err := s.Machines.List(ctx, wsID)
			if err != nil {
				return nil, err
			}
			out := make([]scoredSearchItem, 0, len(items))
			for _, it := range items {
				title := firstNonEmpty(it.Name, it.Hostname, it.ID)
				out = appendScored(out, q, tokens, searchResultItem{
					ID: it.ID, Kind: "machine", Title: title, Status: it.DaemonState, Path: "infra/machines/" + it.ID,
				}, it.CreatedAt, it.Hostname, it.OwnerName, it.OS, it.Arch, it.ID)
			}
			return out, nil
		})
	}
	if s.Infra != nil {
		collect("cluster", func(ctx context.Context) ([]scoredSearchItem, error) {
			items, err := s.Infra.ListClusters(ctx, wsID)
			if err != nil {
				return nil, err
			}
			out := make([]scoredSearchItem, 0, len(items))
			for _, it := range items {
				out = appendScored(out, q, tokens, searchResultItem{
					ID: it.ID, Kind: "cluster", Title: it.Name, Status: it.State, Path: "infra/clusters/" + it.ID,
				}, it.UpdatedAt, it.Distribution, it.Origin, it.APIServer, it.ID)
			}
			return out, nil
		})
		collect("environment", func(ctx context.Context) ([]scoredSearchItem, error) {
			items, err := s.Infra.ListEnvironments(ctx, wsID)
			if err != nil {
				return nil, err
			}
			out := make([]scoredSearchItem, 0, len(items))
			for _, it := range items {
				out = appendScored(out, q, tokens, searchResultItem{
					ID: it.ID, Kind: "environment", Title: it.Name, Subtitle: it.Namespace, Path: "infra/environments/" + it.ID,
				}, it.UpdatedAt, it.Namespace, it.Description, it.ID)
			}
			return out, nil
		})
		collect("ingress", func(ctx context.Context) ([]scoredSearchItem, error) {
			items, err := s.Infra.ListIngresses(ctx, wsID, "", "")
			if err != nil {
				return nil, err
			}
			out := make([]scoredSearchItem, 0, len(items))
			for _, it := range items {
				title := it.Host
				if it.Path != "" && it.Path != "/" {
					title += it.Path
				}
				dest := "infra/environments"
				if it.AppID != "" && it.EnvironmentID != "" {
					dest = "apps/" + it.AppID + "/" + it.EnvironmentID + "/ingress"
				} else if it.EnvironmentID != "" {
					dest = "infra/environments/" + it.EnvironmentID
				}
				out = appendScored(out, q, tokens, searchResultItem{
					ID: it.ID, Kind: "ingress", Title: title, Status: it.Status.State, Path: dest,
				}, it.UpdatedAt, it.Host, it.Path, it.Address, it.ID)
			}
			return out, nil
		})
		collect("certificate", func(ctx context.Context) ([]scoredSearchItem, error) {
			items, err := s.Infra.ListCertificates(ctx, wsID)
			if err != nil {
				return nil, err
			}
			out := make([]scoredSearchItem, 0, len(items))
			for _, it := range items {
				domains := strings.Join(it.Domains, ", ")
				out = appendScored(out, q, tokens, searchResultItem{
					ID: it.ID, Kind: "certificate", Title: it.Name, Subtitle: domains, Status: it.State, Path: "infra/environments",
				}, it.UpdatedAt, domains, it.Subject, it.Issuer, it.ID)
			}
			return out, nil
		})
	}
	if s.Monitoring != nil {
		collect("dashboard", func(ctx context.Context) ([]scoredSearchItem, error) {
			items, err := s.Monitoring.ListDashboards(ctx, wsID)
			if err != nil {
				return nil, err
			}
			out := make([]scoredSearchItem, 0, len(items))
			for _, it := range items {
				out = appendScored(out, q, tokens, searchResultItem{
					ID: it.ID, Kind: "dashboard", Title: it.Name, Path: "monitoring/dashboards",
				}, it.UpdatedAt, it.Description, it.ID)
			}
			return out, nil
		})
		collect("monitoring_config", func(ctx context.Context) ([]scoredSearchItem, error) {
			items, err := s.Monitoring.ListConfigs(ctx, wsID, "", "", "")
			if err != nil {
				return nil, err
			}
			out := make([]scoredSearchItem, 0, len(items))
			for _, it := range items {
				out = appendScored(out, q, tokens, searchResultItem{
					ID: it.ID, Kind: "monitoring_config", Title: it.Name, Subtitle: it.Plugin, Path: "monitoring/configs",
				}, it.UpdatedAt, it.Plugin, it.ScopeKind, it.ID)
			}
			return out, nil
		})
	}
	if s.Alerting != nil {
		collect("alert_rule", func(ctx context.Context) ([]scoredSearchItem, error) {
			items, err := s.Alerting.ListRules(ctx, wsID, alerting.RuleFilter{UserID: userID})
			if err != nil {
				return nil, err
			}
			out := make([]scoredSearchItem, 0, len(items))
			for _, it := range items {
				out = appendScored(out, q, tokens, searchResultItem{
					ID: it.ID, Kind: "alert_rule", Title: it.Name, Subtitle: it.MetricName, Status: it.Severity, Path: "monitoring/alerts",
				}, it.UpdatedAt, it.Description, it.MetricName, it.TargetName, it.ID)
			}
			return out, nil
		})
		collect("alert_event", func(ctx context.Context) ([]scoredSearchItem, error) {
			items, err := s.Alerting.ListEvents(ctx, wsID, alerting.EventFilter{Status: "all", Query: q, Limit: 200})
			if err != nil {
				return nil, err
			}
			out := make([]scoredSearchItem, 0, len(items))
			for _, it := range items {
				title := it.RuleName
				if it.TargetName != "" {
					title += " · " + it.TargetName
				}
				out = appendScored(out, q, tokens, searchResultItem{
					ID: it.ID, Kind: "alert_event", Title: title, Status: it.State, Path: "monitoring/alerts?event=" + it.ID,
				}, it.UpdatedAt, it.RuleName, it.TargetName, it.MetricName, it.ID)
			}
			return out, nil
		})
	}
	if s.Ops != nil {
		collect("ops_incident", func(ctx context.Context) ([]scoredSearchItem, error) {
			items, err := s.Ops.ListIncidents(ctx, wsID, ops.IncidentFilter{Query: q, Limit: 100})
			if err != nil {
				return nil, err
			}
			out := make([]scoredSearchItem, 0, len(items))
			for _, it := range items {
				if scored, ok := scoreOpsIncident(q, tokens, it); ok {
					out = append(out, scored)
				}
			}
			return out, nil
		})
	}
}

func (s *Server) collectSettingsSearch(r *http.Request, wsID string, isRun bool, q string, tokens []string, collect searchCollector) {
	if s.Skills != nil && (!isRun || s.can(r, v1.PermSkillManage, "")) {
		collect("skill", func(ctx context.Context) ([]scoredSearchItem, error) {
			items, err := s.Skills.List(ctx, wsID)
			if err != nil {
				return nil, err
			}
			out := make([]scoredSearchItem, 0, len(items))
			for _, it := range items {
				out = appendScored(out, q, tokens, searchResultItem{
					ID: it.ID, Kind: "skill", Title: it.Name, Path: "settings/skills",
				}, it.UpdatedAt, it.Description, it.BuiltinKey, it.ID)
			}
			return out, nil
		})
	}
	if s.Repositories != nil && s.can(r, v1.PermRepoRead, "") {
		collect("repository", func(ctx context.Context) ([]scoredSearchItem, error) {
			items, err := s.Repositories.List(ctx, wsID)
			if err != nil {
				return nil, err
			}
			out := make([]scoredSearchItem, 0, len(items))
			for _, it := range items {
				title := firstNonEmpty(it.Name, it.URL)
				out = appendScored(out, q, tokens, searchResultItem{
					ID: it.ID, Kind: "repository", Title: title, Subtitle: it.URL, Path: "settings/repositories",
				}, it.UpdatedAt, it.URL, it.DefaultBranch, it.ID)
			}
			return out, nil
		})
	}
	if s.Connections != nil && (!isRun || s.can(r, v1.PermConnectionManage, "")) {
		collect("connection", func(ctx context.Context) ([]scoredSearchItem, error) {
			items, err := s.Connections.List(ctx, wsID)
			if err != nil {
				return nil, err
			}
			out := make([]scoredSearchItem, 0, len(items))
			for _, it := range items {
				out = appendScored(out, q, tokens, searchResultItem{
					ID: it.ID, Kind: "connection", Title: it.Name, Subtitle: it.Kind, Path: "settings/connections",
				}, it.UpdatedAt, it.Kind, it.Endpoint, it.ID)
			}
			return out, nil
		})
	}
	if s.Team != nil && s.canAny(r, v1.PermMemberInvite, v1.PermMemberGrantApp, v1.PermMemberRole, v1.PermMemberRemove) {
		collect("member", func(ctx context.Context) ([]scoredSearchItem, error) {
			items, err := s.Team.ListMembers(ctx, wsID)
			if err != nil {
				return nil, err
			}
			out := make([]scoredSearchItem, 0, len(items))
			for _, it := range items {
				title := firstNonEmpty(it.DisplayName, it.Email, it.UserID)
				out = appendScored(out, q, tokens, searchResultItem{
					ID: it.UserID, Kind: "member", Title: title, Subtitle: it.Email, Path: "settings/members", Avatar: it.Avatar,
				}, it.JoinedAt, it.Email, it.RoleName, string(it.Role), it.UserID)
			}
			return out, nil
		})
	}
	if s.Team != nil && s.canAny(r, v1.PermMemberRole, v1.PermMemberInvite, v1.PermRoleManage) {
		collect("role", func(ctx context.Context) ([]scoredSearchItem, error) {
			items, err := s.Team.ListRoles(ctx, wsID)
			if err != nil {
				return nil, err
			}
			out := make([]scoredSearchItem, 0, len(items))
			for _, it := range items {
				var updated time.Time
				if it.UpdatedAt != nil {
					updated = *it.UpdatedAt
				}
				out = appendScored(out, q, tokens, searchResultItem{
					ID: it.ID, Kind: "role", Title: it.Name, Path: "settings/roles",
				}, updated, it.Description, it.ID)
			}
			return out, nil
		})
	}
	if s.Fields != nil && (!isRun || s.can(r, v1.PermFieldDefine, "")) {
		collect("field", func(ctx context.Context) ([]scoredSearchItem, error) {
			items, err := s.Fields.List(ctx, wsID)
			if err != nil {
				return nil, err
			}
			out := make([]scoredSearchItem, 0, len(items))
			for _, it := range items {
				title := firstNonEmpty(it.Label, it.Key)
				out = appendScored(out, q, tokens, searchResultItem{
					ID: it.ID, Kind: "field", Title: title, Subtitle: it.ResourceKind, Path: "settings/fields",
				}, it.UpdatedAt, it.Key, it.ResourceKind, it.ID)
			}
			return out, nil
		})
	}
}

func scoreOpsIncident(q string, tokens []string, item ops.Incident) (scoredSearchItem, bool) {
	title := strings.TrimSpace(item.Title)
	if title == "" {
		title = firstNonEmpty(item.ObjectName, item.ObjectID)
		if item.AlertRuleName != "" {
			title = item.AlertRuleName + " · " + title
		}
	}
	score := scoreSearchMatch(q, tokens, title, item.Title, item.ObjectName, item.AlertRuleName, item.AgentName, item.ObjectKind, item.ID)
	if score == 0 {
		return scoredSearchItem{}, false
	}
	return scoredSearchItem{
		item: searchResultItem{
			ID: item.ID, Kind: "ops_incident", Title: title, Status: item.State,
			Path: "monitoring/ops?incident=" + item.ID, UpdatedAt: formatTimeUTC(item.UpdatedAt),
		},
		score: score, updatedAt: item.UpdatedAt,
	}, true
}
