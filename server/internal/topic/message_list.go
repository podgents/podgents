package topic

import (
	"context"
	"strings"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// ListMessagesFilter narrows topic message reads by sequence bounds and optional substring query.
type ListMessagesFilter struct {
	AfterSequence int64
	ToSequence    int64
	Query         string
	Limit         int
}

const maxMessageQueryRunes = 200

// ListMessages reads messages by topic sequence.
func (s *Service) ListMessages(ctx context.Context, workspaceID, topicID, viewerID string,
	after int64, limit int) (MessageList, error) {
	return s.ListMessagesFiltered(ctx, workspaceID, topicID, viewerID, ListMessagesFilter{
		AfterSequence: after,
		Limit:         limit,
	})
}

// ListMessagesFiltered reads messages by topic sequence with optional upper bound and substring filter.
func (s *Service) ListMessagesFiltered(ctx context.Context, workspaceID, topicID, viewerID string,
	filter ListMessagesFilter) (MessageList, error) {
	page, err := listMessagePage(ctx, s, workspaceID, topicID, viewerID, filter, messageColumns, scanMessage,
		func(m Message) int64 { return m.Sequence })
	if err != nil {
		return MessageList{}, err
	}
	if err := s.hydrateMessages(ctx, s.pool, workspaceID, viewerID, page.Items); err != nil {
		return MessageList{}, err
	}
	return page, nil
}

// ListMessageLocations skips body and attachment hydration for search navigation.
func (s *Service) ListMessageLocations(ctx context.Context, workspaceID, topicID, viewerID string,
	filter ListMessagesFilter) (MessagePage[MessageLocation], error) {
	return listMessagePage(ctx, s, workspaceID, topicID, viewerID, filter, "m.id::text, m.sequence",
		func(row sqlkit.Scanner) (MessageLocation, error) {
			var hit MessageLocation
			err := row.Scan(&hit.ID, &hit.Sequence)
			return hit, err
		}, func(hit MessageLocation) int64 { return hit.Sequence })
}

func listMessagePage[T any](ctx context.Context, s *Service, workspaceID, topicID, viewerID string,
	filter ListMessagesFilter, columns string, scan func(sqlkit.Scanner) (T, error), sequence func(T) int64) (MessagePage[T], error) {
	topic, err := s.loadTopic(ctx, s.pool, workspaceID, topicID, false)
	if err != nil {
		return MessagePage[T]{}, err
	}
	if err := s.authorizeVisible(ctx, s.pool, topic, viewerID); err != nil {
		return MessagePage[T]{}, err
	}
	after := max(filter.AfterSequence, int64(0))
	limit := sqlkit.ClampLimit(filter.Limit, 50, 200)
	if filter.ToSequence > 0 && after >= filter.ToSequence {
		return MessagePage[T]{Items: []T{}, After: after}, nil
	}
	queryText := strings.TrimSpace(filter.Query)
	if runes := []rune(queryText); len(runes) > maxMessageQueryRunes {
		queryText = string(runes[:maxMessageQueryRunes])
	}

	w := sqlkit.NewWhere().
		AndEq("m.workspace_id", workspaceID).
		AndEq("m.topic_id", topicID).
		And("m.sequence > ?", after).
		And("m.withdrawn_at IS NULL")
	if filter.ToSequence > 0 {
		w.And("m.sequence <= ?", filter.ToSequence)
	}
	if queryText != "" {
		escaped := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(queryText)
		w.And(`m.body ILIKE ? ESCAPE '\'`, "%"+escaped+"%")
	}
	limitArg := w.AddArg(limit + 1)
	sqlText := `SELECT ` + columns + ` FROM topic_messages m ` + w.Clause() + ` ORDER BY m.sequence LIMIT ` + limitArg
	items, err := sqlkit.QueryAllCap(ctx, s.pool, limit+1, sqlText, scan, w.Args()...)
	if err != nil {
		return MessagePage[T]{}, mapDBErr(err, v1.ErrUnavailable)
	}
	page, hasMore := sqlkit.TrimPage(items, limit)
	result := MessagePage[T]{Items: page, After: after, HasMore: hasMore}
	if len(page) > 0 {
		result.After = sequence(page[len(page)-1])
	}
	return result, nil
}
