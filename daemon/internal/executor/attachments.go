package executor

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// Attachment materialization.
//
// The control plane lists the available attachments in the prompt; the executor
// fetches their contents into the working directory and writes the local paths
// back into the prompt. This way:
//   - images reach tools as local files, opened with the tool's own image-reading
//     ability rather than depending on URL support;
//   - text/PDF/spreadsheet files are likewise read as local files, so the Agent
//     need not assemble endpoint URLs and tokens itself;
//   - when fetching fails, the prompt says so and the Agent reports that the
//     attachment cannot be read instead of pretending it read it.

const (
	// maxAttachmentBytes is the per-attachment materialization limit: larger files
	// are not downloaded and are only reported in the prompt.
	maxAttachmentBytes = 50 << 20
	// maxAttachments caps attachments materialized per run so the working
	// directory cannot be flooded in extreme cases.
	maxAttachments = 32
	attachmentDir  = "attachments"
)

// materializedAttachment is one attachment that was materialized or explicitly failed.
type materializedAttachment struct {
	Name     string
	Path     string
	Kind     string
	Sequence int64
	Size     int64
	Failure  string
}

// materializeAttachments fetches the lease's attachments into <dir>/attachments.
// A single failure never blocks the run: the reason is written into the prompt
// for the Agent to report honestly.
func (e *Executor) materializeAttachments(ctx context.Context, runID, dir string, items []v1.RunAttachment) []materializedAttachment {
	if len(items) == 0 {
		return nil
	}
	target := filepath.Join(dir, attachmentDir)
	if err := os.MkdirAll(target, 0o700); err != nil {
		e.logger().Warn("attachment_dir_failed", "run_id", runID, "error", err.Error())
		return appendFailure(items, "无法创建附件目录")
	}
	out := make([]materializedAttachment, 0, len(items))
	used := map[string]bool{}
	for index, item := range items {
		if index >= maxAttachments {
			out = append(out, materializedAttachment{
				Name: displayName(item.Name), Kind: item.Kind, Sequence: item.Sequence, Failure: "超出单次运行附件数量上限",
			})
			continue
		}
		if item.Size > maxAttachmentBytes {
			out = append(out, materializedAttachment{
				Name: displayName(item.Name), Kind: item.Kind, Sequence: item.Sequence, Size: item.Size,
				Failure: "文件超过单次运行可取回的大小上限",
			})
			continue
		}
		localName := localAttachmentName(index, item.Name, used)
		path := filepath.Join(target, localName)
		size, err := e.downloadAttachment(ctx, runID, item.FileID, path)
		if err != nil {
			_ = os.Remove(path)
			e.logger().Warn("attachment_download_failed", "run_id", runID,
				"file_id", item.FileID, "error", err.Error())
			out = append(out, materializedAttachment{
				Name: displayName(item.Name), Kind: item.Kind, Sequence: item.Sequence, Failure: "取回失败",
			})
			continue
		}
		out = append(out, materializedAttachment{
			Name: displayName(item.Name), Kind: item.Kind, Sequence: item.Sequence, Size: size,
			Path: filepath.ToSlash(filepath.Join(attachmentDir, localName)),
		})
	}
	return out
}

func appendFailure(items []v1.RunAttachment, reason string) []materializedAttachment {
	out := make([]materializedAttachment, 0, len(items))
	for _, item := range items {
		out = append(out, materializedAttachment{Name: displayName(item.Name), Kind: item.Kind, Sequence: item.Sequence, Failure: reason})
	}
	return out
}

func (e *Executor) downloadAttachment(ctx context.Context, runID, fileID, path string) (int64, error) {
	downloadCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	reader, _, err := e.client.OpenAttachment(downloadCtx, runID, fileID)
	if err != nil {
		return 0, err
	}
	defer func() { _ = reader.Close() }()
	handle, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return 0, err
	}
	defer func() { _ = handle.Close() }()
	size, err := io.Copy(handle, io.LimitReader(reader, maxAttachmentBytes+1))
	if err != nil {
		return 0, err
	}
	if size > maxAttachmentBytes {
		return 0, fmt.Errorf("attachment exceeds %d bytes", maxAttachmentBytes)
	}
	return size, nil
}

// localAttachmentName builds a safe, stable, readable local file name:
// index + sanitized original name + original extension.
func localAttachmentName(index int, name string, used map[string]bool) string {
	base := strings.TrimSpace(filepath.Base(strings.ReplaceAll(name, "\\", "/")))
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	cleaned := sanitizeName(stem)
	if cleaned == "" {
		cleaned = "file"
	}
	if len(cleaned) > 60 {
		cleaned = cleaned[:60]
	}
	ext = sanitizeExtension(ext)
	candidate := fmt.Sprintf("%02d-%s%s", index+1, cleaned, ext)
	for suffix := 2; used[candidate]; suffix++ {
		candidate = fmt.Sprintf("%02d-%s-%d%s", index+1, cleaned, suffix, ext)
	}
	used[candidate] = true
	return candidate
}

// displayName keeps only the base name for prompt display, stripping any
// directory components (including ..); local paths come from localAttachmentName,
// so the two are never mixed.
func displayName(name string) string {
	base := strings.TrimSpace(filepath.Base(strings.ReplaceAll(name, "\\", "/")))
	if base == "" || base == "." || base == ".." {
		return "附件"
	}
	return base
}

func sanitizeName(value string) string {
	var builder strings.Builder
	for _, char := range value {
		switch {
		case unicode.IsLetter(char), unicode.IsDigit(char), char == '-', char == '_', char == '.':
			builder.WriteRune(char)
		case unicode.IsSpace(char):
			builder.WriteRune('-')
		}
	}
	return strings.Trim(builder.String(), ".-_")
}

func sanitizeExtension(ext string) string {
	if len(ext) <= 1 || len(ext) > 12 {
		return ""
	}
	cleaned := sanitizeName(strings.TrimPrefix(ext, "."))
	if cleaned == "" {
		return ""
	}
	return "." + cleaned
}

// attachmentPromptSection renders materialization results into the prompt:
// local paths first, failures item by item.
func attachmentPromptSection(items []materializedAttachment) string {
	if len(items) == 0 {
		return ""
	}
	var builder strings.Builder
	builder.WriteString("\n## 附件（已取到本机工作目录）\n")
	for _, item := range items {
		switch {
		case item.Failure != "":
			builder.WriteString(fmt.Sprintf("- %s（%s，来自 #%d）：%s，无法读取；请如实说明，不要猜测内容。\n",
				item.Name, kindLabel(item.Kind), item.Sequence, item.Failure))
		default:
			builder.WriteString(fmt.Sprintf("- %s（%s，来自 #%d）→ %s\n", item.Name, kindLabel(item.Kind), item.Sequence, item.Path))
		}
	}
	builder.WriteString("读取图片请直接用文件读取工具打开上面的路径；不要用文件名推测图片内容。\n")
	return builder.String()
}

func kindLabel(kind string) string {
	switch kind {
	case "image":
		return "图片"
	case "text":
		return "文本"
	case "pdf":
		return "PDF"
	case "audio":
		return "音频"
	case "video":
		return "视频"
	default:
		return "文件"
	}
}
