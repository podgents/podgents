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

type searchCollector func(kind string, fn func(context.Context) ([]scoredSearchItem, error))

var searchKindOrder = []string{
	"topic", "agent", "project", "app", "work_group", "automation",
	"machine", "cluster", "environment", "ingress", "certificate",
	"dashboard", "alert_rule", "alert_event", "ops_incident", "monitoring_config",
	"skill", "repository", "connection", "member", "role", "field",
}

func appendScored(out []scoredSearchItem, q string, tokens []string, item searchResultItem, updatedAt time.Time, fields ...string) []scoredSearchItem {
	score := scoreSearchMatch(q, tokens, item.Title, fields...)
	if score == 0 {
		return out
	}
	item.UpdatedAt = formatTimeUTC(updatedAt)
	return append(out, scoredSearchItem{item: item, score: score, updatedAt: updatedAt})
}

// handleWorkspaceSearch searches accessible workspace objects across platform modules.
func (s *Server) handleWorkspaceSearch(w http.ResponseWriter, r *http.Request) {
	principal, ok := principalFrom(r.Context())
	if !ok {
		s.failErr(w, r, v1.NewAPIError(v1.ErrUnauthorized, nil))
		return
	}
	wsID := pathParam(r, "workspace_id")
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

	s.collectCoreSearch(r, wsID, principal.UserID, q, tokens, perKind, collect)
	if len(tokens) > 0 {
		s.collectCatalogSearch(r, wsID, principal.UserID, principal.Run != nil, q, tokens, collect)
	}
	wg.Wait()

	items := make([]searchResultItem, 0)
	for _, kind := range searchKindOrder {
		items = append(items, buckets[kind]...)
	}
	s.respondJSON(w, r, http.StatusOK, searchResponse{Query: q, Items: items})
}

func (s *Server) collectCoreSearch(r *http.Request, wsID, userID, q string, tokens []string, perKind int, collect searchCollector) {
	if s.Topics != nil && s.can(r, v1.PermTopicMessage, "") {
		collect("topic", func(ctx context.Context) ([]scoredSearchItem, error) {
			res, err := s.Topics.List(ctx, wsID, userID, topic.ListOptions{
				Query: q, IncludeSubtopics: len(tokens) > 0, Limit: max(perKind*3, 24),
			})
			if err != nil {
				return nil, err
			}
			out := make([]scoredSearchItem, 0, len(res.Items))
			for _, it := range res.Items {
				sub := ""
				if it.ParentTopicID != "" {
					sub = "subtopic"
				}
				out = appendScored(out, q, tokens, searchResultItem{
					ID: it.ID, Kind: "topic", Title: it.Title, Subtitle: sub, Status: it.Status, Path: "topics/" + it.ID,
				}, it.UpdatedAt, it.ID)
			}
			return out, nil
		})
	}
	if s.Agents != nil {
		managesAny := s.can(r, v1.PermAgentManageAny, "")
		collect("agent", func(ctx context.Context) ([]scoredSearchItem, error) {
			items, err := s.Agents.List(ctx, wsID, userID, managesAny, false)
			if err != nil {
				return nil, err
			}
			out := make([]scoredSearchItem, 0, len(items))
			for _, it := range items {
				out = appendScored(out, q, tokens, searchResultItem{
					ID: it.ID, Kind: "agent", Title: it.Name, Subtitle: it.RuntimeKind, Path: "agents/" + it.ID, Avatar: it.Avatar,
				}, it.UpdatedAt, it.Description, it.RuntimeKind, it.Tool, it.Model, it.ID)
			}
			return out, nil
		})
	}
	if s.Topics != nil && s.can(r, v1.PermProjectRead, "") {
		collect("project", func(ctx context.Context) ([]scoredSearchItem, error) {
			items, err := s.Topics.Projects().List(ctx, wsID, userID, false)
			if err != nil {
				return nil, err
			}
			out := make([]scoredSearchItem, 0, len(items))
			for _, it := range items {
				out = appendScored(out, q, tokens, searchResultItem{
					ID: it.ID, Kind: "project", Title: it.Name, Path: "projects/" + it.ID, Avatar: it.Avatar,
				}, it.UpdatedAt, it.Description, it.ID)
			}
			return out, nil
		})
	}
	if s.App != nil {
		collect("app", func(ctx context.Context) ([]scoredSearchItem, error) {
			items, err := s.App.List(ctx, wsID, userID)
			if err != nil {
				return nil, err
			}
			out := make([]scoredSearchItem, 0, len(items))
			for _, it := range items {
				if !s.can(r, v1.PermAppRead, it.ID) {
					continue
				}
				var sourceRef string
				if it.Git != nil {
					sourceRef = it.Git.Repository + " " + it.Git.ImageRepository
				} else if it.Image != nil {
					sourceRef = it.Image.Reference
				}
				out = appendScored(out, q, tokens, searchResultItem{
					ID: it.ID, Kind: "app", Title: it.Name, Subtitle: it.Source, Path: "apps/" + it.ID, Avatar: it.Avatar,
				}, it.UpdatedAt, it.Description, it.Source, sourceRef, it.ID)
			}
			return out, nil
		})
	}
}

func splitSearchTokens(query string) []string {
	return strings.Fields(strings.ToLower(strings.TrimSpace(query)))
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
	for _, token := range tokens {
		if !strings.Contains(primaryLower, token) {
			return 1
		}
	}
	return 2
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
