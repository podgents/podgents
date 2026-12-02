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
	"github.com/podgents/podgents/server/internal/alerting"
	"github.com/podgents/podgents/server/internal/ops"
	"github.com/podgents/podgents/server/internal/topic"
)

type searchResultItem struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	Title     string `json:"title"`
	Subtitle  string `json:"subtitle,omitempty"`
	Status    string `json:"status,omitempty"`
	Path      string `json:"path"`
	Avatar    string `json:"avatar,omitempty"`
	UpdatedAt string `json:"updated_at,omitempty"`
}

type searchResponse struct {
	Query string             `json:"query"`
	Items []searchResultItem `json:"items"`
}

type scoredSearchItem struct {
	item      searchResultItem
	score     int
	updatedAt time.Time
}

var searchKindOrder = []string{
	"topic",
	"agent",
	"project",
	"app",
	"work_group",
	"automation",
	"machine",
	"cluster",
	"environment",
	"ingress",
	"certificate",
	"dashboard",
	"alert_rule",
	"alert_event",
	"ops_incident",
	"monitoring_config",
	"skill",
	"repository",
	"connection",
	"member",
	"role",
	"field",
}

// handleWorkspaceSearch searches accessible workspace objects across platform modules.
// Empty queries return recent core items; non-empty queries match across all permitted object kinds.
func (s *Server) handleWorkspaceSearch(w http.ResponseWriter, r *http.Request) {
	principal, ok := principalFrom(r.Context())
	if !ok {
		s.failErr(w, r, v1.NewAPIError(v1.ErrUnauthorized, nil))
		return
	}
	workspaceID := pathParam(r, "workspace_id")
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	tokens := splitSearchTokens(q)

	perKind := 8
	if len(tokens) == 0 {
		perKind = 4
	}
	if rawLimit := strings.TrimSpace(r.URL.Query().Get("limit")); rawLimit != "" {
		if parsed, err := strconv.Atoi(rawLimit); err == nil && parsed > 0 {
			perKind = min(parsed, 20)
		}
	}

	isRun := principal.Run != nil
	canTopics := s.Topics != nil && s.can(r, v1.PermTopicMessage, "")
	canAgents := s.Agents != nil
	managesAnyAgents := s.can(r, v1.PermAgentManageAny, "")
	canGroups := s.Topics != nil && s.can(r, v1.PermWorkGroupManage, "")
	canAutomations := s.Workflows != nil && s.can(r, v1.PermAutomationManage, "")
	canProjects := s.Topics != nil && s.can(r, v1.PermProjectRead, "")
	canApps := s.App != nil
	canInfra := s.can(r, v1.PermInfraRead, "")
	canSkills := s.Skills != nil && (!isRun || s.can(r, v1.PermSkillManage, ""))
	canRepos := s.Repositories != nil && s.can(r, v1.PermRepoRead, "")
	canConnections := s.Connections != nil && (!isRun || s.can(r, v1.PermConnectionManage, ""))
	canMembers := s.Team != nil && s.canAny(r, v1.PermMemberInvite, v1.PermMemberGrantApp, v1.PermMemberRole, v1.PermMemberRemove)
	canRoles := s.Team != nil && s.canAny(r, v1.PermMemberRole, v1.PermMemberInvite, v1.PermRoleManage)
	canFields := s.Fields != nil && (!isRun || s.can(r, v1.PermFieldDefine, ""))

	var (
		mu      sync.Mutex
		buckets = make(map[string][]searchResultItem)
		wg      sync.WaitGroup
	)
	collect := func(kind string, fn func(context.Context) ([]scoredSearchItem, error)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			scored, err := fn(r.Context())
			if err != nil || len(scored) == 0 {
				return
			}
			sorted := rankAndCapSearch(scored, perKind)
			if len(sorted) == 0 {
				return
			}
			mu.Lock()
			buckets[kind] = sorted
			mu.Unlock()
		}()
	}

	if canTopics {
		collect("topic", func(ctx context.Context) ([]scoredSearchItem, error) {
			listLimit := max(perKind*3, 24)
			res, err := s.Topics.List(ctx, workspaceID, principal.UserID, topic.ListOptions{
				Query:            q,
				IncludeSubtopics: len(tokens) > 0,
				Limit:            listLimit,
			})
			if err != nil {
				return nil, err
			}
			out := make([]scoredSearchItem, 0, len(res.Items))
			for _, item := range res.Items {
				subtitle := ""
				if item.ParentTopicID != "" {
					subtitle = "subtopic"
				}
				score := scoreSearchMatch(q, tokens, item.Title, item.ID)
				if score == 0 {
					continue
				}
				out = append(out, scoredSearchItem{
					item: searchResultItem{
						ID:        item.ID,
						Kind:      "topic",
						Title:     item.Title,
						Subtitle:  subtitle,
						Status:    item.Status,
						Path:      "topics/" + item.ID,
						UpdatedAt: formatTimeUTC(item.UpdatedAt),
					},
					score:     score,
					updatedAt: item.UpdatedAt,
				})
			}
			return out, nil
		})
	}

	if canAgents {
		collect("agent", func(ctx context.Context) ([]scoredSearchItem, error) {
			items, err := s.Agents.List(ctx, workspaceID, principal.UserID, managesAnyAgents, false)
			if err != nil {
				return nil, err
			}
			out := make([]scoredSearchItem, 0, len(items))
			for _, item := range items {
				score := scoreSearchMatch(q, tokens, item.Name, item.Description, item.RuntimeKind, item.Tool, item.Model, item.ID)
				if score == 0 {
					continue
				}
				out = append(out, scoredSearchItem{
					item: searchResultItem{
						ID:        item.ID,
						Kind:      "agent",
						Title:     item.Name,
						Subtitle:  item.RuntimeKind,
						Path:      "agents/" + item.ID,
						Avatar:    item.Avatar,
						UpdatedAt: formatTimeUTC(item.UpdatedAt),
					},
					score:     score,
					updatedAt: item.UpdatedAt,
				})
			}
			return out, nil
		})
	}

	if canProjects {
		collect("project", func(ctx context.Context) ([]scoredSearchItem, error) {
			items, err := s.Topics.Projects().List(ctx, workspaceID, principal.UserID, false)
			if err != nil {
				return nil, err
			}
			out := make([]scoredSearchItem, 0, len(items))
			for _, item := range items {
				score := scoreSearchMatch(q, tokens, item.Name, item.Description, item.ID)
				if score == 0 {
					continue
				}
				out = append(out, scoredSearchItem{
					item: searchResultItem{
						ID:        item.ID,
						Kind:      "project",
						Title:     item.Name,
						Path:      "projects/" + item.ID,
						Avatar:    item.Avatar,
						UpdatedAt: formatTimeUTC(item.UpdatedAt),
					},
					score:     score,
					updatedAt: item.UpdatedAt,
				})
			}
			return out, nil
		})
	}

	if canApps {
		collect("app", func(ctx context.Context) ([]scoredSearchItem, error) {
			items, err := s.App.List(ctx, workspaceID, principal.UserID)
			if err != nil {
				return nil, err
			}
			out := make([]scoredSearchItem, 0, len(items))
			for _, item := range items {
				if !s.can(r, v1.PermAppRead, item.ID) {
					continue
				}
				var sourceRef string
				if item.Git != nil {
					sourceRef = item.Git.Repository + " " + item.Git.ImageRepository
				} else if item.Image != nil {
					sourceRef = item.Image.Reference
				}
				score := scoreSearchMatch(q, tokens, item.Name, item.Description, item.Source, sourceRef, item.ID)
				if score == 0 {
					continue
				}
				out = append(out, scoredSearchItem{
					item: searchResultItem{
						ID:        item.ID,
						Kind:      "app",
						Title:     item.Name,
						Subtitle:  item.Source,
						Path:      "apps/" + item.ID,
						Avatar:    item.Avatar,
						UpdatedAt: formatTimeUTC(item.UpdatedAt),
					},
					score:     score,
					updatedAt: item.UpdatedAt,
				})
			}
			return out, nil
		})
	}

	// Only search secondary/catalog kinds when the user enters a search query;
	// empty queries stay focused on recent core workspace entities.
	if len(tokens) > 0 {
		if canGroups {
			collect("work_group", func(ctx context.Context) ([]scoredSearchItem, error) {
				items, err := s.Topics.Groups().List(ctx, workspaceID, principal.UserID, false)
				if err != nil {
					return nil, err
				}
				out := make([]scoredSearchItem, 0, len(items))
				for _, item := range items {
					score := scoreSearchMatch(q, tokens, item.Name, item.Description, item.ID)
					if score == 0 {
						continue
					}
					out = append(out, scoredSearchItem{
						item: searchResultItem{
							ID:        item.ID,
							Kind:      "work_group",
							Title:     item.Name,
							Path:      "groups/" + item.ID,
							Avatar:    item.Avatar,
							UpdatedAt: formatTimeUTC(item.UpdatedAt),
						},
						score:     score,
						updatedAt: item.UpdatedAt,
					})
				}
				return out, nil
			})
		}

		if canAutomations {
			collect("automation", func(ctx context.Context) ([]scoredSearchItem, error) {
				items, err := s.Workflows.List(ctx, workspaceID, principal.UserID, "", false)
				if err != nil {
					return nil, err
				}
				out := make([]scoredSearchItem, 0, len(items))
				for _, item := range items {
					score := scoreSearchMatch(q, tokens, item.Name, item.Description, item.WorkGroupName, item.Trigger.Kind, item.ID)
					if score == 0 {
						continue
					}
					status := "disabled"
					if item.Enabled {
						status = "enabled"
					}
					out = append(out, scoredSearchItem{
						item: searchResultItem{
							ID:        item.ID,
							Kind:      "automation",
							Title:     item.Name,
							Status:    status,
							Path:      "automations/" + item.ID,
							UpdatedAt: formatTimeUTC(item.UpdatedAt),
						},
						score:     score,
						updatedAt: item.UpdatedAt,
					})
				}
				return out, nil
			})
		}

		if s.Machines != nil && canInfra {
			collect("machine", func(ctx context.Context) ([]scoredSearchItem, error) {
				items, err := s.Machines.List(ctx, workspaceID)
				if err != nil {
					return nil, err
				}
				out := make([]scoredSearchItem, 0, len(items))
				for _, item := range items {
					title := firstNonEmpty(item.Name, item.Hostname, item.ID)
					score := scoreSearchMatch(q, tokens, title, item.Hostname, item.OwnerName, item.OS, item.Arch, item.ID)
					if score == 0 {
						continue
					}
					out = append(out, scoredSearchItem{
						item: searchResultItem{
							ID:        item.ID,
							Kind:      "machine",
							Title:     title,
							Status:    item.DaemonState,
							Path:      "infra/machines/" + item.ID,
							UpdatedAt: formatTimeUTC(item.CreatedAt),
						},
						score:     score,
						updatedAt: item.CreatedAt,
					})
				}
				return out, nil
			})
		}

		if s.Infra != nil && canInfra {
			collect("cluster", func(ctx context.Context) ([]scoredSearchItem, error) {
				items, err := s.Infra.ListClusters(ctx, workspaceID)
				if err != nil {
					return nil, err
				}
				out := make([]scoredSearchItem, 0, len(items))
				for _, item := range items {
					score := scoreSearchMatch(q, tokens, item.Name, item.Distribution, item.Origin, item.APIServer, item.ID)
					if score == 0 {
						continue
					}
					out = append(out, scoredSearchItem{
						item: searchResultItem{
							ID:        item.ID,
							Kind:      "cluster",
							Title:     item.Name,
							Status:    item.State,
							Path:      "infra/clusters/" + item.ID,
							UpdatedAt: formatTimeUTC(item.UpdatedAt),
						},
						score:     score,
						updatedAt: item.UpdatedAt,
					})
				}
				return out, nil
			})

			collect("environment", func(ctx context.Context) ([]scoredSearchItem, error) {
				items, err := s.Infra.ListEnvironments(ctx, workspaceID)
				if err != nil {
					return nil, err
				}
				out := make([]scoredSearchItem, 0, len(items))
				for _, item := range items {
					score := scoreSearchMatch(q, tokens, item.Name, item.Namespace, item.Description, item.ID)
					if score == 0 {
						continue
					}
					out = append(out, scoredSearchItem{
						item: searchResultItem{
							ID:        item.ID,
							Kind:      "environment",
							Title:     item.Name,
							Subtitle:  item.Namespace,
							Path:      "infra/environments/" + item.ID,
							UpdatedAt: formatTimeUTC(item.UpdatedAt),
						},
						score:     score,
						updatedAt: item.UpdatedAt,
					})
				}
				return out, nil
			})

			collect("ingress", func(ctx context.Context) ([]scoredSearchItem, error) {
				items, err := s.Infra.ListIngresses(ctx, workspaceID, "", "")
				if err != nil {
					return nil, err
				}
				out := make([]scoredSearchItem, 0, len(items))
				for _, item := range items {
					title := item.Host
					if item.Path != "" && item.Path != "/" {
						title += item.Path
					}
					score := scoreSearchMatch(q, tokens, title, item.Host, item.Path, item.Address, item.ID)
					if score == 0 {
						continue
					}
					path := "infra/environments"
					if item.AppID != "" && item.EnvironmentID != "" {
						path = "apps/" + item.AppID + "/" + item.EnvironmentID + "/ingress"
					} else if item.EnvironmentID != "" {
						path = "infra/environments/" + item.EnvironmentID
					}
					out = append(out, scoredSearchItem{
						item: searchResultItem{
							ID:        item.ID,
							Kind:      "ingress",
							Title:     title,
							Status:    item.Status.State,
							Path:      path,
							UpdatedAt: formatTimeUTC(item.UpdatedAt),
						},
						score:     score,
						updatedAt: item.UpdatedAt,
					})
				}
				return out, nil
			})

			collect("certificate", func(ctx context.Context) ([]scoredSearchItem, error) {
				items, err := s.Infra.ListCertificates(ctx, workspaceID)
				if err != nil {
					return nil, err
				}
				out := make([]scoredSearchItem, 0, len(items))
				for _, item := range items {
					domains := strings.Join(item.Domains, ", ")
					score := scoreSearchMatch(q, tokens, item.Name, domains, item.Subject, item.Issuer, item.ID)
					if score == 0 {
						continue
					}
					out = append(out, scoredSearchItem{
						item: searchResultItem{
							ID:        item.ID,
							Kind:      "certificate",
							Title:     item.Name,
							Subtitle:  domains,
							Status:    item.State,
							Path:      "infra/environments",
							UpdatedAt: formatTimeUTC(item.UpdatedAt),
						},
						score:     score,
						updatedAt: item.UpdatedAt,
					})
				}
				return out, nil
			})
		}

		if s.Monitoring != nil && canInfra {
			collect("dashboard", func(ctx context.Context) ([]scoredSearchItem, error) {
				items, err := s.Monitoring.ListDashboards(ctx, workspaceID)
				if err != nil {
					return nil, err
				}
				out := make([]scoredSearchItem, 0, len(items))
				for _, item := range items {
					score := scoreSearchMatch(q, tokens, item.Name, item.Description, item.ID)
					if score == 0 {
						continue
					}
					out = append(out, scoredSearchItem{
						item: searchResultItem{
							ID:        item.ID,
							Kind:      "dashboard",
							Title:     item.Name,
							Path:      "monitoring/dashboards",
							UpdatedAt: formatTimeUTC(item.UpdatedAt),
						},
						score:     score,
						updatedAt: item.UpdatedAt,
					})
				}
				return out, nil
			})

			collect("monitoring_config", func(ctx context.Context) ([]scoredSearchItem, error) {
				items, err := s.Monitoring.ListConfigs(ctx, workspaceID, "", "", "")
				if err != nil {
					return nil, err
				}
				out := make([]scoredSearchItem, 0, len(items))
				for _, item := range items {
					score := scoreSearchMatch(q, tokens, item.Name, item.Plugin, item.ScopeKind, item.ID)
					if score == 0 {
						continue
					}
					out = append(out, scoredSearchItem{
						item: searchResultItem{
							ID:        item.ID,
							Kind:      "monitoring_config",
							Title:     item.Name,
							Subtitle:  item.Plugin,
							Path:      "monitoring/configs",
							UpdatedAt: formatTimeUTC(item.UpdatedAt),
						},
						score:     score,
						updatedAt: item.UpdatedAt,
					})
				}
				return out, nil
			})
		}

		if s.Alerting != nil && canInfra {
			collect("alert_rule", func(ctx context.Context) ([]scoredSearchItem, error) {
				items, err := s.Alerting.ListRules(ctx, workspaceID, alerting.RuleFilter{
					UserID: principal.UserID,
				})
				if err != nil {
					return nil, err
				}
				out := make([]scoredSearchItem, 0, len(items))
				for _, item := range items {
					score := scoreSearchMatch(q, tokens, item.Name, item.Description, item.MetricName, item.TargetName, item.ID)
					if score == 0 {
						continue
					}
					out = append(out, scoredSearchItem{
						item: searchResultItem{
							ID:        item.ID,
							Kind:      "alert_rule",
							Title:     item.Name,
							Subtitle:  item.MetricName,
							Status:    item.Severity,
							Path:      "monitoring/alerts",
							UpdatedAt: formatTimeUTC(item.UpdatedAt),
						},
						score:     score,
						updatedAt: item.UpdatedAt,
					})
				}
				return out, nil
			})

			collect("alert_event", func(ctx context.Context) ([]scoredSearchItem, error) {
				items, err := s.Alerting.ListEvents(ctx, workspaceID, alerting.EventFilter{
					Status: "all",
					Query:  q,
					Limit:  200,
				})
				if err != nil {
					return nil, err
				}
				out := make([]scoredSearchItem, 0, len(items))
				for _, item := range items {
					title := item.RuleName
					if item.TargetName != "" {
						title += " · " + item.TargetName
					}
					score := scoreSearchMatch(q, tokens, title, item.RuleName, item.TargetName, item.MetricName, item.ID)
					if score == 0 {
						continue
					}
					out = append(out, scoredSearchItem{
						item: searchResultItem{
							ID:        item.ID,
							Kind:      "alert_event",
							Title:     title,
							Status:    item.State,
							Path:      "monitoring/alerts?event=" + item.ID,
							UpdatedAt: formatTimeUTC(item.UpdatedAt),
						},
						score:     score,
						updatedAt: item.UpdatedAt,
					})
				}
				return out, nil
			})
		}

		if s.Ops != nil && canInfra {
			collect("ops_incident", func(ctx context.Context) ([]scoredSearchItem, error) {
				items, err := s.Ops.ListIncidents(ctx, workspaceID, ops.IncidentFilter{
					Query: q,
					Limit: 100,
				})
				if err != nil {
					return nil, err
				}
				out := make([]scoredSearchItem, 0, len(items))
				for _, item := range items {
					if scored, ok := scoreOpsIncident(q, tokens, item); ok {
						out = append(out, scored)
					}
				}
				return out, nil
			})
		}

		if canSkills {
			collect("skill", func(ctx context.Context) ([]scoredSearchItem, error) {
				items, err := s.Skills.List(ctx, workspaceID)
				if err != nil {
					return nil, err
				}
				out := make([]scoredSearchItem, 0, len(items))
				for _, item := range items {
					score := scoreSearchMatch(q, tokens, item.Name, item.Description, item.BuiltinKey, item.ID)
					if score == 0 {
						continue
					}
					out = append(out, scoredSearchItem{
						item: searchResultItem{
							ID:        item.ID,
							Kind:      "skill",
							Title:     item.Name,
							Path:      "settings/skills",
							UpdatedAt: formatTimeUTC(item.UpdatedAt),
						},
						score:     score,
						updatedAt: item.UpdatedAt,
					})
				}
				return out, nil
			})
		}

		if canRepos {
			collect("repository", func(ctx context.Context) ([]scoredSearchItem, error) {
				items, err := s.Repositories.List(ctx, workspaceID)
				if err != nil {
					return nil, err
				}
				out := make([]scoredSearchItem, 0, len(items))
				for _, item := range items {
					title := firstNonEmpty(item.Name, item.URL)
					score := scoreSearchMatch(q, tokens, title, item.URL, item.DefaultBranch, item.ID)
					if score == 0 {
						continue
					}
					out = append(out, scoredSearchItem{
						item: searchResultItem{
							ID:        item.ID,
							Kind:      "repository",
							Title:     title,
							Subtitle:  item.URL,
							Path:      "settings/repositories",
							UpdatedAt: formatTimeUTC(item.UpdatedAt),
						},
						score:     score,
						updatedAt: item.UpdatedAt,
					})
				}
				return out, nil
			})
		}

		if canConnections {
			collect("connection", func(ctx context.Context) ([]scoredSearchItem, error) {
				items, err := s.Connections.List(ctx, workspaceID)
				if err != nil {
					return nil, err
				}
				out := make([]scoredSearchItem, 0, len(items))
				for _, item := range items {
					score := scoreSearchMatch(q, tokens, item.Name, item.Kind, item.Endpoint, item.ID)
					if score == 0 {
						continue
					}
					out = append(out, scoredSearchItem{
						item: searchResultItem{
							ID:        item.ID,
							Kind:      "connection",
							Title:     item.Name,
							Subtitle:  item.Kind,
							Path:      "settings/connections",
							UpdatedAt: formatTimeUTC(item.UpdatedAt),
						},
						score:     score,
						updatedAt: item.UpdatedAt,
					})
				}
				return out, nil
			})
		}

		if canMembers {
			collect("member", func(ctx context.Context) ([]scoredSearchItem, error) {
				items, err := s.Team.ListMembers(ctx, workspaceID)
				if err != nil {
					return nil, err
				}
				out := make([]scoredSearchItem, 0, len(items))
				for _, item := range items {
					title := firstNonEmpty(item.DisplayName, item.Email, item.UserID)
					score := scoreSearchMatch(q, tokens, title, item.Email, item.RoleName, string(item.Role), item.UserID)
					if score == 0 {
						continue
					}
					out = append(out, scoredSearchItem{
						item: searchResultItem{
							ID:        item.UserID,
							Kind:      "member",
							Title:     title,
							Subtitle:  item.Email,
							Path:      "settings/members",
							Avatar:    item.Avatar,
							UpdatedAt: formatTimeUTC(item.JoinedAt),
						},
						score:     score,
						updatedAt: item.JoinedAt,
					})
				}
				return out, nil
			})
		}

		if canRoles {
			collect("role", func(ctx context.Context) ([]scoredSearchItem, error) {
				items, err := s.Team.ListRoles(ctx, workspaceID)
				if err != nil {
					return nil, err
				}
				out := make([]scoredSearchItem, 0, len(items))
				for _, item := range items {
					score := scoreSearchMatch(q, tokens, item.Name, item.Description, item.ID)
					if score == 0 {
						continue
					}
					var updated time.Time
					if item.UpdatedAt != nil {
						updated = *item.UpdatedAt
					}
					out = append(out, scoredSearchItem{
						item: searchResultItem{
							ID:        item.ID,
							Kind:      "role",
							Title:     item.Name,
							Path:      "settings/roles",
							UpdatedAt: formatTimeUTC(updated),
						},
						score:     score,
						updatedAt: updated,
					})
				}
				return out, nil
			})
		}

		if canFields {
			collect("field", func(ctx context.Context) ([]scoredSearchItem, error) {
				items, err := s.Fields.List(ctx, workspaceID)
				if err != nil {
					return nil, err
				}
				out := make([]scoredSearchItem, 0, len(items))
				for _, item := range items {
					title := firstNonEmpty(item.Label, item.Key)
					score := scoreSearchMatch(q, tokens, title, item.Key, item.ResourceKind, item.ID)
					if score == 0 {
						continue
					}
					out = append(out, scoredSearchItem{
						item: searchResultItem{
							ID:        item.ID,
							Kind:      "field",
							Title:     title,
							Subtitle:  item.ResourceKind,
							Path:      "settings/fields",
							UpdatedAt: formatTimeUTC(item.UpdatedAt),
						},
						score:     score,
						updatedAt: item.UpdatedAt,
					})
				}
				return out, nil
			})
		}
	}

	wg.Wait()

	items := make([]searchResultItem, 0)
	for _, kind := range searchKindOrder {
		items = append(items, buckets[kind]...)
	}

	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, searchResponse{
		Query: q,
		Items: items,
	})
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
			ID:        item.ID,
			Kind:      "ops_incident",
			Title:     title,
			Status:    item.State,
			Path:      "monitoring/ops?incident=" + item.ID,
			UpdatedAt: formatTimeUTC(item.UpdatedAt),
		},
		score:     score,
		updatedAt: item.UpdatedAt,
	}, true
}

func splitSearchTokens(query string) []string {
	fields := strings.Fields(strings.ToLower(strings.TrimSpace(query)))
	return fields
}

func scoreSearchMatch(fullQuery string, tokens []string, primary string, secondary ...string) int {
	if len(tokens) == 0 {
		return 1
	}
	primaryLower := strings.ToLower(primary)
	var combined strings.Builder
	combined.WriteString(primaryLower)
	for _, field := range secondary {
		if field == "" {
			continue
		}
		combined.WriteByte(' ')
		combined.WriteString(strings.ToLower(field))
	}
	haystack := combined.String()
	for _, token := range tokens {
		if !strings.Contains(haystack, token) {
			return 0
		}
	}
	queryLower := strings.ToLower(fullQuery)
	if primaryLower == queryLower {
		return 4
	}
	if strings.HasPrefix(primaryLower, queryLower) {
		return 3
	}
	allInPrimary := true
	for _, token := range tokens {
		if !strings.Contains(primaryLower, token) {
			allInPrimary = false
			break
		}
	}
	if allInPrimary {
		return 2
	}
	return 1
}

func rankAndCapSearch(items []scoredSearchItem, limit int) []searchResultItem {
	slices.SortFunc(items, func(a, b scoredSearchItem) int {
		if c := cmp.Compare(b.score, a.score); c != 0 {
			return c
		}
		if !a.updatedAt.Equal(b.updatedAt) {
			if b.updatedAt.After(a.updatedAt) {
				return 1
			}
			return -1
		}
		return cmp.Compare(strings.ToLower(a.item.Title), strings.ToLower(b.item.Title))
	})
	if limit > 0 && len(items) > limit {
		items = items[:limit]
	}
	out := make([]searchResultItem, len(items))
	for i := range items {
		out[i] = items[i].item
	}
	return out
}

func formatTimeUTC(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
