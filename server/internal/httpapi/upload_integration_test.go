package httpapi_test

import (
	"bytes"
	"context"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/podgents/podgents/server/internal/auth"
	"github.com/podgents/podgents/server/internal/file"
	"github.com/podgents/podgents/server/internal/httpapi"
)

func TestSlowUploadRemovesMultipartFiles(t *testing.T) {
	env := newT05EnvWithSchema(t, "upload_cleanup")
	token, user := env.registerUser("upload@example.dev", "Uploader")
	ws := env.createWorkspace(token, "Uploads")
	cfg := testConfig()
	cfg.HTTP.ReadTimeout = 250 * time.Millisecond
	cfg.Limits.MaxUploadBytes = 9 << 20
	files, err := file.New(env.pool, env.filesDir, cfg.Limits.MaxUploadBytes)
	if err != nil {
		t.Fatal(err)
	}
	api := httpapi.New(cfg, nil, nil, auth.NewStaticResolver([]auth.TokenEntry{
		{Token: token, UserID: user, WorkspaceID: ws, Role: "superadmin"},
	}), nil)
	api.Files = files
	srv := httptest.NewUnstartedServer(api.Routes())
	srv.Config.ReadTimeout = cfg.HTTP.ReadTimeout
	srv.Start()
	defer srv.Close()
	t.Setenv("TMPDIR", t.TempDir())
	for _, tc := range []struct {
		name, field, query string
		extra              int
		status             int
	}{
		{"slow", "file", "", 0, http.StatusCreated},
		{"too-large", "file", "", 1, http.StatusBadRequest},
		{"missing", "other", "", 0, http.StatusBadRequest},
		{"bad-query", "file", "?bad=%zz", 0, http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var body bytes.Buffer
			form := multipart.NewWriter(&body)
			part, err := form.CreateFormFile(tc.field, "large.bin")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := part.Write(make([]byte, int(cfg.Limits.MaxUploadBytes)+tc.extra)); err != nil {
				t.Fatal(err)
			}
			if err := form.Close(); err != nil {
				t.Fatal(err)
			}
			var reader io.Reader = &body
			if tc.name == "slow" {
				// Pause after the multipart headers, beyond the ordinary read deadline.
				reader = io.MultiReader(bytes.NewReader(body.Next(1024)), &pausedUpload{Reader: &body, pause: 2 * cfg.HTTP.ReadTimeout})
			}
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			req, err := http.NewRequestWithContext(ctx, http.MethodPost, srv.URL+"/api/v1/workspaces/"+ws+"/files"+tc.query, reader)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Authorization", "Bearer "+token)
			req.Header.Set("Idempotency-Key", "upload-test-"+tc.name)
			req.Header.Set("Content-Type", form.FormDataContentType())
			resp, err := srv.Client().Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			raw, err := io.ReadAll(resp.Body)
			if err != nil || resp.StatusCode != tc.status {
				t.Fatalf("upload: %s %s (%v)", resp.Status, raw, err)
			}
			if files, err := filepath.Glob(filepath.Join(os.TempDir(), "multipart-*")); err != nil || len(files) != 0 {
				t.Fatalf("multipart leftovers: %v (%v)", files, err)
			}
		})
	}
}

type pausedUpload struct {
	io.Reader
	pause time.Duration
}

func (p *pausedUpload) Read(buf []byte) (int, error) {
	if p.pause != 0 {
		time.Sleep(p.pause)
		p.pause = 0
	}
	return p.Reader.Read(buf)
}
