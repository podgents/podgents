package topic

import (
	"encoding/json"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
)

func normalizeCreateInput(in *CreateInput) error {
	in.Title = strings.TrimSpace(in.Title)
	if in.Title != "" && utf8.RuneCountInString(in.Title) > maxTitleRunes {
		return invalid("title", "title_too_long")
	}
	if !visibilityValues[in.Visibility] {
		return invalid("visibility", "invalid_visibility")
	}
	if !modeValues[in.Mode] {
		return invalid("mode", "invalid_mode")
	}
	if in.ProjectID != "" {
		if _, err := uuid.Parse(in.ProjectID); err != nil {
			return invalid("project_id", "invalid_uuid")
		}
	}
	if in.GroupID != "" {
		if _, err := uuid.Parse(in.GroupID); err != nil {
			return invalid("group_id", "invalid_uuid")
		}
	}
	return normalizeMessageInput(&in.FirstMessage)
}

func normalizeSubtopicInput(in *SubtopicInput) error {
	in.Title = strings.TrimSpace(in.Title)
	if in.Title != "" && utf8.RuneCountInString(in.Title) > maxTitleRunes {
		return invalid("title", "title_too_long")
	}
	if in.Mode != "" && !modeValues[in.Mode] {
		return invalid("mode", "invalid_mode")
	}
	if in.Owner.Kind == "" || in.Owner.ID == "" {
		return invalid("owner", "owner_required")
	}
	in.Background = strings.TrimSpace(in.Background)
	if utf8.RuneCountInString(in.Background) > maxBackground {
		return invalid("background", "background_too_long")
	}
	return normalizeMessageInput(&in.FirstMessage)
}

func normalizeMessageInput(in *MessageInput) error {
	in.BodyFormat = strings.TrimSpace(in.BodyFormat)
	if in.BodyFormat == "" {
		in.BodyFormat = "markdown"
	}
	if !bodyFormats[in.BodyFormat] {
		return invalid("body_format", "invalid_body_format")
	}
	in.Body = strings.TrimSpace(in.Body)
	if utf8.RuneCountInString(in.Body) > maxBodyRunes {
		return invalid("body", "body_too_long")
	}
	in.Mentions = dedupeStrings(in.Mentions)
	if len(in.Mentions) > maxMentions {
		return invalid("mentions", "too_many_mentions")
	}
	in.BodyRefs = bodyAttachmentRefs(in.Body)
	explicit := make(map[string]bool, len(in.AttachmentIDs))
	for _, id := range in.AttachmentIDs {
		explicit[id] = true
	}
	for _, id := range in.BodyRefs {
		if !explicit[id] {
			in.AttachmentIDs = append(in.AttachmentIDs, id)
		}
	}
	in.AttachmentIDs = dedupeStrings(in.AttachmentIDs)
	if len(in.AttachmentIDs) > maxAttachments {
		return invalid("attachment_ids", "too_many_attachments")
	}
	in.ClientMessageID = strings.TrimSpace(in.ClientMessageID)
	if len(in.ClientMessageID) > 128 || hasControlChars(in.ClientMessageID) {
		return invalid("client_message_id", "invalid_client_message_id")
	}
	in.ReplyToMessageID = strings.TrimSpace(in.ReplyToMessageID)
	if in.ReplyToMessageID != "" {
		if _, err := uuid.Parse(in.ReplyToMessageID); err != nil {
			return invalid("reply_to_message_id", "invalid_uuid")
		}
	}
	in.DeliveryMode = strings.TrimSpace(in.DeliveryMode)
	switch in.DeliveryMode {
	case "", "queue", "interrupt":
	default:
		return invalid("delivery_mode", "invalid_delivery_mode")
	}
	normalizedBlocks, err := NormalizeBlocks(in.Blocks)
	if err != nil {
		return err
	}
	in.Blocks = normalizedBlocks
	if in.BodyFormat == "attachment_only" && len(in.AttachmentIDs) == 0 {
		return invalid("body_format", "attachments_required")
	}
	if in.Body == "" && len(in.AttachmentIDs) == 0 && len(in.Blocks) == 0 {
		return invalid("body", "body_required")
	}
	return nil
}

const attachmentScheme = "attachment:"

var attachmentRefPattern = regexp.MustCompile(attachmentScheme + `([0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12})`)

// bodyAttachmentRefs returns file IDs referenced in body in order of appearance, lowercased and deduplicated.
func bodyAttachmentRefs(body string) []string {
	if body == "" {
		return nil
	}
	matches := attachmentRefPattern.FindAllStringSubmatch(body, -1)
	if len(matches) == 0 {
		return nil
	}
	out := make([]string, 0, len(matches))
	seen := make(map[string]bool, len(matches))
	for _, match := range matches {
		id := strings.ToLower(match[1])
		if seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

func normalizeUpdateInput(in *UpdateInput) error {
	if in.Title != nil {
		value := strings.TrimSpace(*in.Title)
		if value == "" {
			return invalid("title", "title_required")
		}
		if utf8.RuneCountInString(value) > maxTitleRunes {
			return invalid("title", "title_too_long")
		}
		in.Title = &value
	}
	if in.Status != nil && !statusValues[*in.Status] {
		return invalid("status", "invalid_status")
	}
	if in.Mode != nil && !modeValues[*in.Mode] {
		return invalid("mode", "invalid_mode")
	}
	if in.Visibility != nil && !visibilityValues[*in.Visibility] {
		return invalid("visibility", "invalid_visibility")
	}
	if in.Owner != nil {
		if !participantKinds[in.Owner.Kind] {
			return invalid("owner", "invalid_participant_kind")
		}
		if _, err := uuid.Parse(in.Owner.ID); err != nil {
			return invalid("owner", "invalid_participant_id")
		}
	}
	if in.ProjectID != nil && *in.ProjectID != "" {
		if _, err := uuid.Parse(*in.ProjectID); err != nil {
			return invalid("project_id", "invalid_uuid")
		}
	}
	return nil
}

func hasFieldValues(values map[string]json.RawMessage) bool {
	for _, value := range values {
		if len(value) > 0 {
			return true
		}
	}
	return false
}
