// Package file implements upload, deduplication, reading and deletion authorization for workspace files.
//
// Constraints:
//   - Files belong to a workspace; every download re-checks workspace and permissions, and no long-lived public links are issued.
//   - Storage paths consist only of server-generated identifiers; user file names are never used as paths, preventing path traversal.
//   - Content is deduplicated by sha256; re-uploading identical content returns the same file, so retries do not create copies.
package file

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// File is the externally visible file metadata.
type File struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	SizeBytes   int64     `json:"size_bytes"`
	ContentType string    `json:"content_type"`
	Checksum    string    `json:"checksum"`
	UploadedBy  string    `json:"uploaded_by"`
	CreatedAt   time.Time `json:"created_at"`
}

// Service is the single entry point for file storage and access control.
type Service struct {
	pool     *pgxpool.Pool
	root     string
	maxBytes int64
}

// New constructs the file service and ensures the root directory exists (0700).
func New(pool *pgxpool.Pool, root string, maxBytes int64) (*Service, error) {
	if strings.TrimSpace(root) == "" {
		return nil, errors.New("file storage root is required")
	}
	if err := os.MkdirAll(root, 0o700); err != nil {
		return nil, fmt.Errorf("create file root: %w", err)
	}
	if maxBytes <= 0 {
		maxBytes = 64 << 20
	}
	return &Service{pool: pool, root: root, maxBytes: maxBytes}, nil
}

// Upload stores a file. Nothing is persisted when the content exceeds the limit or the name is invalid.
func (s *Service) Upload(ctx context.Context, workspaceID, userID, name, contentType string, reader io.Reader) (File, error) {
	name, err := sanitizeName(name)
	if err != nil {
		return File{}, err
	}
	workspaceID = strings.TrimSpace(workspaceID)
	if _, err := uuid.Parse(workspaceID); err != nil {
		return File{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "workspace_id"})
	}
	dir := filepath.Join(s.root, workspaceID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return File{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	temp, err := os.CreateTemp(dir, ".upload-*")
	if err != nil {
		return File{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	tempPath := temp.Name()
	cleanup := func() {
		_ = temp.Close()
		_ = os.Remove(tempPath)
	}

	hasher := sha256.New()
	limited := io.LimitReader(reader, s.maxBytes+1)
	written, err := io.Copy(io.MultiWriter(temp, hasher), limited)
	if err != nil {
		cleanup()
		return File{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if written > s.maxBytes {
		cleanup()
		return File{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field": "file", "reason": "file_too_large", "max_bytes": s.maxBytes,
		})
	}
	if err := temp.Close(); err != nil {
		cleanup()
		return File{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	checksum := hex.EncodeToString(hasher.Sum(nil))

	if existing, err := s.findByChecksum(ctx, workspaceID, checksum, name); err == nil {
		_ = os.Remove(tempPath)
		return existing, nil
	} else if !errors.Is(err, pgx.ErrNoRows) {
		_ = os.Remove(tempPath)
		return File{}, v1.NewAPIError(v1.ErrInternal, nil)
	}

	fileID := uuid.NewString()
	storageKey := filepath.Join(workspaceID, fileID)
	finalPath := filepath.Join(s.root, storageKey)
	if err := os.Rename(tempPath, finalPath); err != nil {
		_ = os.Remove(tempPath)
		return File{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := os.Chmod(finalPath, 0o600); err != nil {
		_ = os.Remove(finalPath)
		return File{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if strings.TrimSpace(contentType) == "" {
		contentType = "application/octet-stream"
	}
	var file File
	err = s.pool.QueryRow(ctx, `
		INSERT INTO files (id, workspace_id, uploader_id, name, content_type, size_bytes, checksum, storage_key)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8)
		RETURNING id, name, size_bytes, content_type, checksum, uploader_id, created_at`,
		fileID, workspaceID, userID, name, contentType, written, checksum, storageKey,
	).Scan(&file.ID, &file.Name, &file.SizeBytes, &file.ContentType, &file.Checksum, &file.UploadedBy, &file.CreatedAt)
	if err != nil {
		_ = os.Remove(finalPath)
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			// Concurrent upload of the same content: return the existing file to avoid duplicates.
			if existing, findErr := s.findByChecksum(ctx, workspaceID, checksum, name); findErr == nil {
				return existing, nil
			}
		}
		return File{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return file, nil
}

// Get returns file metadata.
func (s *Service) Get(ctx context.Context, workspaceID, fileID string) (File, error) {
	return s.load(ctx, workspaceID, fileID)
}

// Open opens the file content for download; the caller must verify workspace and permissions first.
func (s *Service) Open(ctx context.Context, workspaceID, fileID string) (File, *os.File, error) {
	file, storageKey, err := s.loadWithKey(ctx, workspaceID, fileID)
	if err != nil {
		return File{}, nil, err
	}
	path, err := s.safePath(storageKey)
	if err != nil {
		return File{}, nil, v1.NewAPIError(v1.ErrInternal, nil)
	}
	handle, err := os.Open(path)
	if err != nil {
		return File{}, nil, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	return file, handle, nil
}

// RemoveWorkspaceBlobs deletes the file contents under the workspace directory and returns the number of removed entries.
func (s *Service) RemoveWorkspaceBlobs(_ context.Context, workspaceID string) (int, error) {
	if _, err := uuid.Parse(workspaceID); err != nil {
		return 0, errors.New("invalid workspace id")
	}
	dir := filepath.Join(s.root, workspaceID)
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return 0, nil
		}
		return 0, err
	}
	if err := os.RemoveAll(dir); err != nil {
		return 0, err
	}
	return len(entries), nil
}

func (s *Service) findByChecksum(ctx context.Context, workspaceID, checksum, name string) (File, error) {
	var file File
	err := s.pool.QueryRow(ctx, `
		SELECT id, name, size_bytes, content_type, checksum, uploader_id, created_at
		FROM files
		WHERE workspace_id = $1 AND checksum = $2 AND name = $3 AND deleted_at IS NULL`,
		workspaceID, checksum, name,
	).Scan(&file.ID, &file.Name, &file.SizeBytes, &file.ContentType, &file.Checksum, &file.UploadedBy, &file.CreatedAt)
	return file, err
}

func (s *Service) load(ctx context.Context, workspaceID, fileID string) (File, error) {
	file, _, err := s.loadWithKey(ctx, workspaceID, fileID)
	return file, err
}

func (s *Service) loadWithKey(ctx context.Context, workspaceID, fileID string) (File, string, error) {
	if _, err := uuid.Parse(strings.TrimSpace(fileID)); err != nil {
		return File{}, "", v1.NewAPIError(v1.ErrNotFound, nil)
	}
	var file File
	var storageKey string
	err := s.pool.QueryRow(ctx, `
		SELECT id, name, size_bytes, content_type, checksum, uploader_id, created_at, storage_key
		FROM files
		WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL`,
		workspaceID, fileID,
	).Scan(&file.ID, &file.Name, &file.SizeBytes, &file.ContentType, &file.Checksum,
		&file.UploadedBy, &file.CreatedAt, &storageKey)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return File{}, "", v1.NewAPIError(v1.ErrNotFound, nil)
		}
		return File{}, "", v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return file, storageKey, nil
}

// safePath ensures the resolved path stays inside the root, preventing out-of-bounds reads from legacy data or misconfiguration.
func (s *Service) safePath(storageKey string) (string, error) {
	root, err := filepath.Abs(s.root)
	if err != nil {
		return "", err
	}
	path, err := filepath.Abs(filepath.Join(root, storageKey))
	if err != nil {
		return "", err
	}
	if path != root && !strings.HasPrefix(path, root+string(os.PathSeparator)) {
		return "", errors.New("storage key escapes the file root")
	}
	return path, nil
}

func sanitizeName(name string) (string, error) {
	name = strings.TrimSpace(strings.ReplaceAll(name, "\\", "/"))
	name = filepath.Base(name)
	if name == "" || name == "." || name == "/" || strings.Contains(name, "..") {
		return "", v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "file", "reason": "invalid_name"})
	}
	if !utf8.ValidString(name) {
		return "", v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "file", "reason": "invalid_name"})
	}
	return truncateFileName(name, 255), nil
}

// truncateFileName truncates to a byte limit, keeping the extension and not splitting multibyte characters.
func truncateFileName(name string, maxBytes int) string {
	if len(name) <= maxBytes {
		return name
	}
	ext := filepath.Ext(name)
	if len(ext) > 20 || len(ext) >= maxBytes {
		ext = ""
	}
	stem := strings.TrimSuffix(name, ext)
	limit := maxBytes - len(ext)
	for len(stem) > limit {
		_, size := utf8.DecodeLastRuneInString(stem)
		stem = stem[:len(stem)-size]
	}
	return stem + ext
}
