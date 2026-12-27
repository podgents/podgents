package executor

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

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
	// maxAttachmentStemBytes caps the sanitized filename stem in UTF-8 bytes so filenames
	// stay short and valid on filesystems such as macOS APFS.
	maxAttachmentStemBytes = 60
	// Cross-run retention bounds prevent <dir>/attachments from growing without bound across turns.
	maxRetainedAttachments     = maxAttachments
	maxRetainedAttachmentBytes = 200 << 20
	maxAttachmentAge           = 24 * time.Hour
	attachmentDir              = "attachments"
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
	target := filepath.Join(dir, attachmentDir)
	manifestPath := e.attachmentManifestPath(dir)
	if len(items) == 0 {
		// Only prune files previously recorded as daemon-managed; leave user files, subdirs, and symlinks untouched.
		if managed, ok := loadAttachmentManifest(manifestPath); ok && len(managed) > 0 {
			pruneManagedAttachments(target, manifestPath, managed, nil, maxRetainedAttachments, maxRetainedAttachmentBytes, maxAttachmentAge, time.Now())
		}
		return nil
	}
	if _, err := ensureSafeAttachmentDir(target, true); err != nil {
		e.logger().Warn("attachment_dir_failed", "run_id", runID, "error", err.Error())
		return appendFailure(items, "无法创建附件目录")
	}
	managed, _ := loadAttachmentManifest(manifestPath)
	if managed == nil {
		managed = map[string]bool{}
	}
	out := make([]materializedAttachment, 0, len(items))
	used := map[string]bool{}
	keep := map[string]bool{}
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
			e.logger().Warn("attachment_download_failed", "run_id", runID,
				"file_id", item.FileID, "error", err.Error())
			out = append(out, materializedAttachment{
				Name: displayName(item.Name), Kind: item.Kind, Sequence: item.Sequence, Failure: "取回失败",
			})
			continue
		}
		keep[localName] = true
		managed[localName] = true
		out = append(out, materializedAttachment{
			Name: displayName(item.Name), Kind: item.Kind, Sequence: item.Sequence, Size: size,
			Path: filepath.ToSlash(filepath.Join(attachmentDir, localName)),
		})
	}
	pruneManagedAttachments(target, manifestPath, managed, keep, maxRetainedAttachments, maxRetainedAttachmentBytes, maxAttachmentAge, time.Now())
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
	if info, err := os.Lstat(path); err == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return 0, fmt.Errorf("refusing to overwrite non-regular attachment path %s", filepath.Base(path))
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return 0, err
	}
	downloadCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	reader, _, err := e.client.OpenAttachment(downloadCtx, runID, fileID)
	if err != nil {
		return 0, err
	}
	defer func() { _ = reader.Close() }()
	tmp, err := os.CreateTemp(filepath.Dir(path), ".podgents-att-*.tmp")
	if err != nil {
		return 0, err
	}
	tmpPath := tmp.Name()
	cleanupTmp := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}
	if err := tmp.Chmod(0o600); err != nil {
		cleanupTmp()
		return 0, err
	}
	size, err := io.Copy(tmp, io.LimitReader(reader, maxAttachmentBytes+1))
	if err != nil {
		cleanupTmp()
		return 0, err
	}
	if size > maxAttachmentBytes {
		cleanupTmp()
		return 0, fmt.Errorf("attachment exceeds %d bytes", maxAttachmentBytes)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return 0, err
	}
	if info, err := os.Lstat(path); err == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			_ = os.Remove(tmpPath)
			return 0, fmt.Errorf("refusing to overwrite non-regular attachment path %s", filepath.Base(path))
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		_ = os.Remove(tmpPath)
		return 0, err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
		return 0, err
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
	cleaned = strings.TrimRight(truncateUTF8Bytes(cleaned, maxAttachmentStemBytes), ".-_")
	if cleaned == "" {
		cleaned = "file"
	}
	ext = sanitizeExtension(ext)
	candidate := fmt.Sprintf("%02d-%s%s", index+1, cleaned, ext)
	for suffix := 2; used[candidate]; suffix++ {
		candidate = fmt.Sprintf("%02d-%s-%d%s", index+1, cleaned, suffix, ext)
	}
	used[candidate] = true
	return candidate
}

// truncateUTF8Bytes shortens value to at most maxBytes without splitting a multibyte UTF-8 rune.
func truncateUTF8Bytes(value string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(value) <= maxBytes {
		return value
	}
	end := 0
	for index, char := range value {
		size := utf8.RuneLen(char)
		if index+size > maxBytes {
			break
		}
		end = index + size
	}
	return value[:end]
}

type attachmentManifest struct {
	Files []string `json:"files"`
}

func (e *Executor) attachmentManifestPath(dir string) string {
	baseDir := strings.TrimSpace(e.opts.DataDir)
	if baseDir == "" && e.store != nil && strings.TrimSpace(e.store.path) != "" {
		baseDir = filepath.Dir(e.store.path)
	}
	if baseDir == "" && strings.TrimSpace(e.layout.Root) != "" {
		baseDir = filepath.Dir(e.layout.Root)
	}
	if baseDir == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(filepath.Clean(dir)))
	return filepath.Join(baseDir, "attachment-manifests", hex.EncodeToString(sum[:16])+".json")
}

// ensureSafeAttachmentDir verifies that target is a real directory and never a symlink.
func ensureSafeAttachmentDir(target string, create bool) (bool, error) {
	info, err := os.Lstat(target)
	if errors.Is(err, os.ErrNotExist) {
		if !create {
			return false, nil
		}
		if err := os.MkdirAll(target, 0o700); err != nil {
			return false, err
		}
		info, err = os.Lstat(target)
		if err != nil {
			return false, err
		}
	} else if err != nil {
		return false, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return false, errors.New("attachments directory is a symlink")
	}
	if !info.IsDir() {
		return false, errors.New("attachments path is not a directory")
	}
	return true, nil
}

func loadAttachmentManifest(path string) (map[string]bool, bool) {
	if strings.TrimSpace(path) == "" {
		return nil, false
	}
	info, err := os.Lstat(path)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return nil, false
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, false
	}
	var manifest attachmentManifest
	if err := json.Unmarshal(raw, &manifest); err != nil {
		return nil, false
	}
	managed := make(map[string]bool, len(manifest.Files))
	for _, name := range manifest.Files {
		if isSafeAttachmentEntryName(name) {
			managed[name] = true
		}
	}
	return managed, true
}

func saveAttachmentManifest(path string, managed map[string]bool) {
	if strings.TrimSpace(path) == "" {
		return
	}
	if len(managed) == 0 {
		_ = os.Remove(path)
		return
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return
	}
	names := make([]string, 0, len(managed))
	for name := range managed {
		if isSafeAttachmentEntryName(name) {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	payload, err := json.Marshal(attachmentManifest{Files: names})
	if err != nil {
		return
	}
	tmp, err := os.CreateTemp(dir, ".manifest-*.tmp")
	if err != nil {
		return
	}
	tmpPath := tmp.Name()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return
	}
	if _, err := tmp.Write(payload); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return
	}
	_ = os.Rename(tmpPath, path)
}

func isSafeAttachmentEntryName(name string) bool {
	if name == "" || name == "." || name == ".." {
		return false
	}
	return filepath.Base(name) == name && !strings.ContainsAny(name, `/\`)
}

// pruneManagedAttachments evicts expired or oldest excess daemon-downloaded files recorded in managed.
// User-created files, subdirectories, and symlinks are never touched.
func pruneManagedAttachments(
	dir string,
	manifestPath string,
	managed map[string]bool,
	keep map[string]bool,
	maxFiles int,
	maxBytes int64,
	maxAge time.Duration,
	now time.Time,
) {
	exists, err := ensureSafeAttachmentDir(dir, false)
	if err != nil || !exists {
		return
	}
	type candidate struct {
		name    string
		size    int64
		modTime time.Time
		kept    bool
	}
	items := make([]candidate, 0, len(managed))
	totalFiles := 0
	var totalBytes int64
	for name := range managed {
		if !isSafeAttachmentEntryName(name) {
			delete(managed, name)
			continue
		}
		fullPath := filepath.Join(dir, name)
		info, statErr := os.Lstat(fullPath)
		if errors.Is(statErr, os.ErrNotExist) {
			delete(managed, name)
			continue
		}
		if statErr != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			// Refuse to follow or remove symlinks, directories, or other non-regular entries.
			delete(managed, name)
			continue
		}
		kept := keep[name]
		if !kept && maxAge > 0 && now.Sub(info.ModTime()) > maxAge {
			if rmErr := os.Remove(fullPath); rmErr == nil || os.IsNotExist(rmErr) {
				delete(managed, name)
			}
			continue
		}
		items = append(items, candidate{
			name:    name,
			size:    info.Size(),
			modTime: info.ModTime(),
			kept:    kept,
		})
		totalFiles++
		totalBytes += info.Size()
	}
	if (maxFiles > 0 && totalFiles > maxFiles) || (maxBytes > 0 && totalBytes > maxBytes) {
		sort.Slice(items, func(i, j int) bool {
			if items[i].modTime.Equal(items[j].modTime) {
				return items[i].name < items[j].name
			}
			return items[i].modTime.Before(items[j].modTime)
		})
		for _, item := range items {
			if (maxFiles <= 0 || totalFiles <= maxFiles) && (maxBytes <= 0 || totalBytes <= maxBytes) {
				break
			}
			if item.kept {
				continue
			}
			if rmErr := os.Remove(filepath.Join(dir, item.name)); rmErr == nil || os.IsNotExist(rmErr) {
				delete(managed, item.name)
				totalFiles--
				totalBytes -= item.size
			}
		}
	}
	saveAttachmentManifest(manifestPath, managed)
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
