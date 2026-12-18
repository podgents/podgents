package notification

import (
	"context"
	"fmt"
	"strings"

	"github.com/podgents/podgents/server/internal/sqlkit"
)

// Preferences returns the catalog grouped by category with the user's effective switches.
func (s *Service) Preferences(ctx context.Context, workspaceID, userID, locale string) ([]CategoryPreference, error) {
	if strings.TrimSpace(locale) == "" {
		var err error
		locale, err = sqlkit.QueryScalar[string](ctx, s.pool, `SELECT locale FROM users WHERE id = $1`, userID)
		if err != nil {
			return nil, err
		}
	}
	effective, err := sqlkit.QueryMap(ctx, s.pool, `
		SELECT type, enabled FROM notification_preferences
		WHERE workspace_id = $1 AND user_id = $2`,
		func(s sqlkit.Scanner) (string, bool, error) {
			var typeKey string
			var enabled bool
			err := s.Scan(&typeKey, &enabled)
			return typeKey, enabled, err
		}, workspaceID, userID)
	if err != nil {
		return nil, err
	}
	return buildPreferences(locale, effective), nil
}

// SavePreferences upserts explicit personal choices. Omitted types keep their catalog default.
func (s *Service) SavePreferences(ctx context.Context, workspaceID, userID string, updates []PreferenceUpdate) error {
	if len(updates) == 0 {
		return nil
	}
	typeKeys := make([]string, 0, len(updates))
	enabled := make([]bool, 0, len(updates))
	seen := make(map[string]struct{}, len(updates))
	for _, update := range updates {
		if _, ok := TypeByKey(update.Type); !ok {
			return fmt.Errorf("%w: %s", ErrUnknownNotificationType, update.Type)
		}
		if _, ok := seen[update.Type]; ok {
			continue
		}
		seen[update.Type] = struct{}{}
		typeKeys = append(typeKeys, update.Type)
		enabled = append(enabled, update.Enabled)
	}
	if len(typeKeys) == 0 {
		return nil
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO notification_preferences (workspace_id, user_id, type, enabled, updated_at)
		SELECT $1, $2, item.type, item.enabled, now()
		FROM unnest($3::text[], $4::boolean[]) AS item(type, enabled)
		ON CONFLICT (workspace_id, user_id, type)
		DO UPDATE SET enabled = EXCLUDED.enabled, updated_at = now()`,
		workspaceID, userID, typeKeys, enabled)
	return err
}

func buildPreferences(locale string, effective map[string]bool) []CategoryPreference {
	out := make([]CategoryPreference, 0, len(Categories))
	for _, category := range Categories {
		label, description := localizedCategory(category, locale)
		items := make([]TypePreference, 0)
		for _, spec := range Types {
			if spec.Category != category.Key {
				continue
			}
			typeLabel, typeDescription := localizedType(spec, locale)
			enabled, ok := effective[spec.Key]
			if !ok {
				enabled = spec.DefaultEnabled
			}
			items = append(items, TypePreference{
				Type: spec.Key, Label: typeLabel, Description: typeDescription,
				Severity: spec.Severity, Enabled: enabled,
			})
		}
		out = append(out, CategoryPreference{
			Key: category.Key, Label: label, Description: description, Types: items,
		})
	}
	return out
}
