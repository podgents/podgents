// Package avatar defines avatar values for accounts, agents, groups, projects, and apps.
//
// Avatars only convey identity and presentation; they do not affect authorization,
// scheduling, or runtime behavior. Five value forms:
//
//	""                    unset; the UI falls back to the object's default marker
//	set:<family>:<preset> built-in asset shipped with the web bundle (web/public/avatars)
//	icon:<name>           shadcn icon (lucide, list shipped with the web bundle)
//	emoji:<grapheme>      a single emoji
//	upload:<file_id>      image uploaded to the workspace file library (image/* only)
//
// Assets and icons are shared: every object kind draws from the same pool, and
// `family` only names the asset directory, not which kind may use it. Accounts
// cannot use uploads: a file lives in one workspace, an account avatar does not. Validation
// lives in the control plane: preset and icon names must exist, and an uploaded
// file must belong to the same workspace, still be an image, and stay under the
// avatar size limit. The frontend only renders values and does not duplicate these rules.
package avatar

import (
	"context"
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// Kind is the object category an avatar belongs to, also used as the asset family (the app family is retired and not validated).
type Kind string

const (
	KindUser    Kind = "user"
	KindAgent   Kind = "agent"
	KindGroup   Kind = "group"
	KindProject Kind = "project"
	KindApp     Kind = "app"
)

// Source is the avatar source.
type Source string

const (
	SourceNone   Source = ""
	SourceSet    Source = "set"
	SourceIcon   Source = "icon"
	SourceEmoji  Source = "emoji"
	SourceUpload Source = "upload"
)

const (
	// MaxEmojiBytes caps emoji length; compound emoji (ZWJ families, flags) fit within it.
	MaxEmojiBytes = 32
	// MaxUploadBytes is the avatar image size limit; larger files can still be used as ordinary attachments.
	MaxUploadBytes = 5 << 20
)

// Value is a parsed avatar value.
//
// Kind is the object category; Family is the asset family (only meaningful for the set source, the first segment of the value).
type Value struct {
	Kind   Kind
	Family Kind
	Source Source
	Preset string
	Icon   string
	Emoji  string
	FileID string
}

// String returns the canonical form stored in the database and returned to clients.
func (v Value) String() string {
	switch v.Source {
	case SourceSet:
		return string(SourceSet) + ":" + string(v.Family) + ":" + v.Preset
	case SourceIcon:
		return string(SourceIcon) + ":" + v.Icon
	case SourceEmoji:
		return string(SourceEmoji) + ":" + v.Emoji
	case SourceUpload:
		return string(SourceUpload) + ":" + v.FileID
	default:
		return ""
	}
}

func invalid(field, reason string) error {
	return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": field, "reason": reason})
}

// Parse validates and normalizes an avatar value; it does not access the database (Resolve checks upload file existence).
func Parse(kind Kind, raw string) (Value, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return Value{}, nil
	}
	if len(raw) > 256 || !utf8.ValidString(raw) {
		return Value{}, invalid("avatar", "invalid_format")
	}
	scheme, rest, ok := strings.Cut(raw, ":")
	if !ok || rest == "" {
		return Value{}, invalid("avatar", "invalid_format")
	}
	switch Source(strings.ToLower(scheme)) {
	case SourceSet:
		family, preset, ok := strings.Cut(rest, ":")
		if !ok || preset == "" {
			return Value{}, invalid("avatar", "invalid_format")
		}
		presetFamily := Kind(strings.ToLower(family))
		if _, exists := presetNames[presetFamily][preset]; !exists {
			return Value{}, invalid("avatar", "unknown_preset")
		}
		return Value{Kind: kind, Family: presetFamily, Source: SourceSet, Preset: preset}, nil
	case SourceIcon:
		if _, exists := iconNames[rest]; !exists {
			return Value{}, invalid("avatar", "unknown_icon")
		}
		return Value{Kind: kind, Source: SourceIcon, Icon: rest}, nil
	case SourceEmoji:
		if err := validateEmoji(rest); err != nil {
			return Value{}, err
		}
		return Value{Kind: kind, Source: SourceEmoji, Emoji: rest}, nil
	case SourceUpload:
		fileID, err := uuid.Parse(rest)
		if err != nil {
			return Value{}, invalid("avatar", "invalid_file_id")
		}
		return Value{Kind: kind, Source: SourceUpload, FileID: fileID.String()}, nil
	default:
		return Value{}, invalid("avatar", "invalid_format")
	}
}

// ParseAccount validates an account avatar: presets, icons and emoji are allowed, uploads are not.
// An account avatar is shown in every workspace the person belongs to, while a file belongs to one.
func ParseAccount(raw string) (Value, error) {
	value, err := Parse(KindUser, raw)
	if err != nil {
		return Value{}, err
	}
	if value.Source == SourceUpload {
		return Value{}, invalid("avatar", "upload_not_supported")
	}
	return value, nil
}

// validateEmoji requires a single emoji: no whitespace or control characters, at least one symbol-range code point.
func validateEmoji(value string) error {
	if value == "" || len(value) > MaxEmojiBytes {
		return invalid("avatar", "invalid_emoji")
	}
	if !utf8.ValidString(value) {
		return invalid("avatar", "invalid_emoji")
	}
	hasSymbol := false
	for _, r := range value {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return invalid("avatar", "invalid_emoji")
		}
		// 0x2000 and above covers symbols, emoji, and supplementary planes; ASCII digits are only allowed in keycap sequences.
		if r >= 0x2000 {
			hasSymbol = true
			continue
		}
		if r >= 0x80 || r == '#' || r == '*' || (r >= '0' && r <= '9') {
			continue
		}
		return invalid("avatar", "invalid_emoji")
	}
	if !hasSymbol {
		return invalid("avatar", "invalid_emoji")
	}
	return nil
}

// QueryRower is the common subset of *pgxpool.Pool and pgx.Tx, so the same validation works inside and outside transactions.
type QueryRower interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Resolve parses and validates an avatar value; for uploads it also confirms the file is an image in the same workspace within the size limit.
func Resolve(ctx context.Context, q QueryRower, workspaceID string, kind Kind, raw string) (Value, error) {
	value, err := Parse(kind, raw)
	if err != nil {
		return Value{}, err
	}
	if value.Source != SourceUpload {
		return value, nil
	}
	var contentType string
	var sizeBytes int64
	err = q.QueryRow(ctx, `
		SELECT content_type, size_bytes FROM files
		WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL`,
		workspaceID, value.FileID).Scan(&contentType, &sizeBytes)
	if errors.Is(err, pgx.ErrNoRows) {
		return Value{}, invalid("avatar", "upload_not_found")
	}
	if err != nil {
		return Value{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if !strings.HasPrefix(strings.ToLower(contentType), "image/") {
		return Value{}, invalid("avatar", "upload_not_image")
	}
	if sizeBytes > MaxUploadBytes {
		return Value{}, invalid("avatar", "upload_too_large")
	}
	return value, nil
}
