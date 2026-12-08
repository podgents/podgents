package topic

import (
	"context"
	"regexp"
	"sort"
	"strings"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

const (
	// ResourceKindFile is a file shared through a message attachment.
	ResourceKindFile = "file"
	// ResourceKindLink is an http(s) link found in message text.
	ResourceKindLink = "link"
)

// Resource is one item the topic produced: a shared file or a link mentioned in a message.
// The payload lives under the field named by kind, so new kinds add a field instead of reshaping the list.
type Resource struct {
	Kind      string        `json:"kind"`
	CreatedAt time.Time     `json:"created_at"`
	File      *Attachment   `json:"file,omitempty"`
	Link      *ResourceLink `json:"link,omitempty"`
	// sequence is the message order used to mix files and links; it is not part of the response.
	sequence int64
}

// ResourceLink is a link found in a topic message.
type ResourceLink struct {
	URL       string `json:"url"`
	Title     string `json:"title,omitempty"`
	MessageID string `json:"message_id,omitempty"`
}

// ListResources returns the files and links of a topic, newest first.
// A file or link mentioned several times appears once, at its newest mention; deleted files stay listed as missing.
func (s *Service) ListResources(ctx context.Context, workspaceID, topicID, viewerID string) ([]Resource, error) {
	topic, err := s.loadTopic(ctx, s.pool, workspaceID, topicID, false)
	if err != nil {
		return nil, err
	}
	if err := s.authorizeVisible(ctx, s.pool, topic, viewerID); err != nil {
		return nil, err
	}
	files, err := s.listFiles(ctx, workspaceID, topicID)
	if err != nil {
		return nil, err
	}
	links, err := s.listLinks(ctx, workspaceID, topicID)
	if err != nil {
		return nil, err
	}
	items := make([]Resource, 0, len(files)+len(links))
	items = append(items, files...)
	items = append(items, links...)
	sort.SliceStable(items, func(i, j int) bool { return items[i].sequence > items[j].sequence })
	return items, nil
}

// listFiles groups attachments by file, keeping the newest message that referenced each one.
func (s *Service) listFiles(ctx context.Context, workspaceID, topicID string) ([]Resource, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT f.id::text, f.name, f.content_type, f.size_bytes, f.checksum,
		       CASE WHEN f.deleted_at IS NULL THEN 'attached' ELSE 'missing' END,
		       f.uploader_id::text, MAX(a.created_at), MAX(m.sequence)
		FROM topic_message_attachments a
		JOIN topic_messages m ON m.id = a.message_id AND m.workspace_id = a.workspace_id
		JOIN files f ON f.id = a.file_id AND f.workspace_id = a.workspace_id
		WHERE a.workspace_id = $1 AND m.topic_id = $2 AND a.status = 'attached' AND m.withdrawn_at IS NULL
		GROUP BY f.id, f.name, f.content_type, f.size_bytes, f.checksum, f.deleted_at, f.uploader_id
		ORDER BY MAX(m.sequence) DESC, MAX(a.created_at) DESC`, workspaceID, topicID)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()
	items := make([]Resource, 0)
	for rows.Next() {
		var file Attachment
		var sequence int64
		if err := rows.Scan(&file.FileID, &file.Name, &file.ContentType, &file.SizeBytes,
			&file.Checksum, &file.Status, &file.UploadedBy, &file.CreatedAt, &sequence); err != nil {
			return nil, v1.NewAPIError(v1.ErrInternal, nil)
		}
		file.CreatedAt = file.CreatedAt.UTC()
		item := file
		items = append(items, Resource{
			Kind:      ResourceKindFile,
			CreatedAt: file.CreatedAt,
			File:      &item,
			sequence:  sequence,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return items, nil
}

// ListAttachments returns all files referenced in the topic, ordered by most recent message.
// A file referenced by several messages appears once; deleted files keep their place marked missing.
func (s *Service) ListAttachments(ctx context.Context, workspaceID, topicID, viewerID string) ([]Attachment, error) {
	topic, err := s.loadTopic(ctx, s.pool, workspaceID, topicID, false)
	if err != nil {
		return nil, err
	}
	if err := s.authorizeVisible(ctx, s.pool, topic, viewerID); err != nil {
		return nil, err
	}
	resources, err := s.listFiles(ctx, workspaceID, topicID)
	if err != nil {
		return nil, err
	}
	items := make([]Attachment, 0, len(resources))
	for _, resource := range resources {
		if resource.File != nil {
			items = append(items, *resource.File)
		}
	}
	return items, nil
}

// linkScanLimit bounds the link read to the newest messages that can contain one.
// The panel lists recent resources, and every new topic message refreshes this read, so the
// window keeps that refresh from re-reading a long topic's whole history.
const linkScanLimit = 500

// listLinks reads message text newest first and keeps the first mention of each URL, so a link
// sits where it was mentioned last. A markdown link title fills in from the newest mention that has one.
// Code messages are skipped: they are logs or source, not something someone linked on purpose.
func (s *Service) listLinks(ctx context.Context, workspaceID, topicID string) ([]Resource, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT m.id::text, m.body, m.sequence, m.created_at
		FROM topic_messages m
		WHERE m.workspace_id = $1 AND m.topic_id = $2 AND m.withdrawn_at IS NULL
		  AND m.body_format <> 'code' AND m.body ~* 'https?://'
		ORDER BY m.sequence DESC
		LIMIT $3`, workspaceID, topicID, linkScanLimit)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()
	items := make([]Resource, 0)
	index := make(map[string]int)
	for rows.Next() {
		var messageID, body string
		var sequence int64
		var createdAt time.Time
		if err := rows.Scan(&messageID, &body, &sequence, &createdAt); err != nil {
			return nil, v1.NewAPIError(v1.ErrInternal, nil)
		}
		for _, link := range extractLinks(body) {
			if position, ok := index[link.URL]; ok {
				if items[position].Link.Title == "" {
					items[position].Link.Title = link.Title
				}
				continue
			}
			index[link.URL] = len(items)
			items = append(items, Resource{
				Kind:      ResourceKindLink,
				CreatedAt: createdAt.UTC(),
				Link: &ResourceLink{
					URL:       link.URL,
					Title:     link.Title,
					MessageID: messageID,
				},
				sequence: sequence,
			})
		}
	}
	if err := rows.Err(); err != nil {
		return nil, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return items, nil
}

// linkRef is one link occurrence inside a message body.
type linkRef struct {
	URL   string
	Title string
}

var (
	fencedCodePattern   = regexp.MustCompile("(?s)~~~.*?~~~|```.*?```")
	inlineCodePattern   = regexp.MustCompile("`[^`\\n]*`")
	markdownLinkPattern = regexp.MustCompile(
		`(!?)\[([^\]\n]*)\]\(\s*<?(https?://[^\s)>]+)>?[^)]*\)`)
	autolinkPattern = regexp.MustCompile(`<(https?://[^\s>]+)>`)
	bareLinkPattern = regexp.MustCompile(`https?://[A-Za-z0-9\-._~:/?#@!$&'*+,;=%]+`)
)

// extractLinks finds the http(s) links in a message body in reading order.
// Markdown links keep their text as the title; autolinks and bare URLs have none.
// Fenced and inline code are skipped, and image embeds are not links.
func extractLinks(body string) []linkRef {
	text := fencedCodePattern.ReplaceAllString(body, " ")
	text = inlineCodePattern.ReplaceAllString(text, " ")

	links := make([]linkRef, 0, 2)
	blank := []byte(text)
	for _, match := range markdownLinkPattern.FindAllStringSubmatchIndex(text, -1) {
		for i := match[0]; i < match[1]; i++ {
			blank[i] = ' '
		}
		if match[2] != match[3] {
			// A leading "!" marks an image embed.
			continue
		}
		url := strings.TrimSpace(text[match[6]:match[7]])
		title := strings.TrimSpace(text[match[4]:match[5]])
		if title == url {
			title = ""
		}
		links = append(links, linkRef{URL: trimLinkTail(url), Title: title})
	}

	rest := string(blank)
	for _, match := range autolinkPattern.FindAllStringSubmatch(rest, -1) {
		links = append(links, linkRef{URL: trimLinkTail(match[1])})
	}
	rest = autolinkPattern.ReplaceAllString(rest, " ")
	for _, match := range bareLinkPattern.FindAllString(rest, -1) {
		links = append(links, linkRef{URL: trimLinkTail(match)})
	}

	seen := make(map[string]struct{}, len(links))
	unique := links[:0]
	for _, link := range links {
		if link.URL == "" {
			continue
		}
		if _, ok := seen[link.URL]; ok {
			continue
		}
		seen[link.URL] = struct{}{}
		unique = append(unique, link)
	}
	return unique
}

// trimLinkTail removes sentence punctuation a bare URL picks up from the surrounding text.
func trimLinkTail(url string) string {
	return strings.TrimRight(url, ".,;:!?、。，；：！？'\"")
}
