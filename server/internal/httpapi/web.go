package httpapi

import (
	"net/http"
	"os"
	"path"
	"path/filepath"
)

// spaHandler serves the web build output (Vite's dist directory).
//
// Hosting and self-deployment use the same build output: the console and the API are same-origin, so no CORS config is needed.
// Routing rules:
//   - Existing files are served as-is; hashed assets under /assets/ get long-lived caching;
//   - Extensionless paths fall back to index.html (frontend routing);
//   - Paths with an extension whose file is missing return 404, so missing assets are not served as pages.
//
// The handler is not registered when http.web_dir is unset: the console can run as an API only.
type spaHandler struct {
	dir   string
	files http.Handler
}

func newSPAHandler(dir string) *spaHandler {
	return &spaHandler{dir: dir, files: http.FileServer(http.Dir(dir))}
}

func (h *spaHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	clean := path.Clean("/" + r.URL.Path)
	if clean == "/" || clean == "/index.html" {
		h.serveIndex(w, r)
		return
	}
	full := filepath.Join(h.dir, filepath.FromSlash(clean))
	if info, err := os.Stat(full); err == nil && !info.IsDir() {
		if isHashedAsset(clean) {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		h.files.ServeHTTP(w, r)
		return
	}
	if path.Ext(clean) != "" {
		http.NotFound(w, r)
		return
	}
	h.serveIndex(w, r)
}

const webCSP = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; font-src 'self' data:; connect-src 'self' ws: wss:; worker-src 'self' blob:; object-src 'none'; base-uri 'self'; frame-ancestors 'none'; form-action 'self'"

func (h *spaHandler) serveIndex(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Content-Security-Policy", webCSP)
	http.ServeFile(w, r, filepath.Join(h.dir, "index.html"))
}

// isHashedAsset reports whether the path is a content-hashed static asset from the build output.
func isHashedAsset(cleanPath string) bool {
	for _, prefix := range []string{"/assets/", "/static/"} {
		if len(cleanPath) > len(prefix) && cleanPath[:len(prefix)] == prefix {
			return true
		}
	}
	return false
}
