package httpapi

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// handleUploadFile accepts a multipart file. Content is deduplicated by sha256, so retrying the same content creates no copy.
func (s *Server) handleUploadFile(w http.ResponseWriter, r *http.Request) {
	if s.Files == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermFileUpload, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	// Uploads are not cached, but an idempotency key is still required to keep retry semantics consistent (deduplication guarantees the same result).
	if key := strings.TrimSpace(r.Header.Get("Idempotency-Key")); len(key) < 8 || len(key) > 128 {
		s.fail(w, r, codeInvalidArgument, map[string]any{
			"field": "Idempotency-Key", "reason": "missing_or_invalid_idempotency_key",
		})
		return
	}
	// The default 64 MiB limit can take minutes to transfer on a slow uplink.
	// Keep a finite deadline and never shorten a longer server allowance.
	const uploadTimeout = 15 * time.Minute
	if timeout := s.Config.HTTP.ReadTimeout; timeout > 0 && timeout < uploadTimeout {
		_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(uploadTimeout))
	}
	r.Body = http.MaxBytesReader(w, r.Body, s.Config.Limits.MaxUploadBytes+(1<<20))
	err := r.ParseMultipartForm(8 << 20)
	if r.MultipartForm != nil {
		// Middleware copies the request; net/http cannot see this form on the original.
		defer func() { _ = r.MultipartForm.RemoveAll() }()
	}
	if err != nil {
		s.fail(w, r, codeInvalidArgument, map[string]any{"field": "file", "reason": "invalid_multipart"})
		return
	}
	handle, header, err := r.FormFile("file")
	if err != nil {
		s.fail(w, r, codeInvalidArgument, map[string]any{"field": "file", "reason": "missing_file"})
		return
	}
	defer func() { _ = handle.Close() }()
	principal, _ := principalFrom(r.Context())
	file, err := s.Files.Upload(r.Context(), pathParam(r, "workspace_id"), principal.UserID,
		header.Filename, header.Header.Get("Content-Type"), handle)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusCreated, file)
}

// handleGetFile returns file metadata.
func (s *Server) handleGetFile(w http.ResponseWriter, r *http.Request) {
	if s.Files == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermFileDownload, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	if !s.allowFileAccess(w, r) {
		return
	}
	file, err := s.Files.Get(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "file_id"))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, file)
}

// allowFileAccess enforces topic-level file visibility: a file referenced by a private topic cannot be
// downloaded by unrelated members through the generic file link; workspace files not referenced by any message keep their original file permissions.
func (s *Server) allowFileAccess(w http.ResponseWriter, r *http.Request) bool {
	if s.FileVisibility == nil {
		return true
	}
	principal, ok := principalFrom(r.Context())
	if !ok {
		s.fail(w, r, codeUnauthorized, nil)
		return false
	}
	allowed, err := s.FileVisibility.CanAccessFile(r.Context(), pathParam(r, "workspace_id"),
		pathParam(r, "file_id"), principal.UserID)
	if err != nil {
		s.failErr(w, r, err)
		return false
	}
	if !allowed {
		s.fail(w, r, codeNotFound, nil)
		return false
	}
	return true
}

// handleDownloadFile re-authorizes on every download, so revoking a member or permission invalidates old links immediately.
func (s *Server) handleDownloadFile(w http.ResponseWriter, r *http.Request) {
	if s.Files == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermFileDownload, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	if !s.allowFileAccess(w, r) {
		return
	}
	file, handle, err := s.Files.Open(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "file_id"))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	defer func() { _ = handle.Close() }()
	setCorrelationHeaders(w, r)
	w.Header().Set("Content-Type", file.ContentType)
	w.Header().Set("Content-Length", fmt.Sprintf("%d", file.SizeBytes))
	w.Header().Set("Content-Disposition", contentDisposition(file.Name))
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("ETag", `"`+file.Checksum+`"`)
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, handle)
}

// contentDisposition provides both an ASCII fallback and an RFC 5987 filename so non-ASCII names are not truncated.
func contentDisposition(name string) string {
	fallback := make([]byte, 0, len(name))
	for _, r := range name {
		if r < 0x20 || r > 0x7e || r == '"' || r == '\\' {
			fallback = append(fallback, '_')
			continue
		}
		fallback = append(fallback, byte(r))
	}
	return fmt.Sprintf("attachment; filename=%q; filename*=UTF-8''%s", string(fallback), url.PathEscape(name))
}
