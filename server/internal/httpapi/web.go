package httpapi

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
)

// spaHandler serves the web build output (Vite's dist directory) from an in-memory static index.
//
// Routing and caching rules:
//   - Existing files are served from memory (or disk fallback for very large files) without per-request os.Stat;
//   - Pre-compressed .br and .gz sibling files are negotiated via Accept-Encoding with zero compression CPU;
//   - ETag and If-None-Match return 304 Not Modified; hashed assets under /assets/ and /static/ are immutable;
//   - Extensionless paths fall back to index.html; missing paths with extensions return 404.

const (
	// spaMaxMemoryAssetBytes caps per-file in-memory caching; larger files fall back to disk serving.
	spaMaxMemoryAssetBytes = 8 << 20
	webCSP                 = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; font-src 'self' data:; connect-src 'self' ws: wss:; worker-src 'self' blob:; object-src 'none'; base-uri 'self'; frame-ancestors 'none'; form-action 'self'"
)

type spaVariant struct {
	data     []byte
	lenStr   string
	etag     string
	encoding string
}

type spaAsset struct {
	filePath         string
	contentType      string
	cacheControl     string
	raw              *spaVariant
	br               *spaVariant
	gz               *spaVariant
	hasPrecompressed bool
}

type spaHandler struct {
	dir    string
	index  *spaAsset
	assets map[string]*spaAsset
}

func newSPAHandler(dir string) *spaHandler {
	h := &spaHandler{
		dir:    dir,
		assets: make(map[string]*spaAsset),
	}
	h.buildIndex()
	return h
}

func (h *spaHandler) buildIndex() {
	cleanDir := filepath.Clean(h.dir)
	// Resolve symlinks on the root directory because filepath.WalkDir does not follow them.
	if resolved, err := filepath.EvalSymlinks(cleanDir); err == nil {
		cleanDir = resolved
	}
	var allFiles []string
	fileSet := make(map[string]struct{})
	_ = filepath.WalkDir(cleanDir, func(full string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		rel, relErr := filepath.Rel(cleanDir, full)
		if relErr != nil {
			return nil
		}
		clean := "/" + filepath.ToSlash(rel)
		fileSet[clean] = struct{}{}
		allFiles = append(allFiles, clean)
		return nil
	})

	for _, clean := range allFiles {
		// Skip .br/.gz sidecars that belong to a real uncompressed asset; they are attached below.
		if base, ok := strings.CutSuffix(clean, ".br"); ok {
			if _, hasBase := fileSet[base]; hasBase {
				continue
			}
		}
		if base, ok := strings.CutSuffix(clean, ".gz"); ok {
			if _, hasBase := fileSet[base]; hasBase {
				continue
			}
		}
		full := filepath.Join(cleanDir, filepath.FromSlash(clean))
		asset := loadSPAAsset(clean, full, fileSet)
		if asset == nil {
			continue
		}
		h.assets[clean] = asset
		if clean == "/index.html" {
			h.index = asset
		}
	}
}

func loadSPAAsset(clean, full string, fileSet map[string]struct{}) *spaAsset {
	info, err := os.Stat(full)
	if err != nil || info.IsDir() {
		return nil
	}
	cacheControl := "no-cache"
	if isHashedAsset(clean) {
		cacheControl = "public, max-age=31536000, immutable"
	}
	asset := &spaAsset{
		filePath:     full,
		contentType:  mime.TypeByExtension(filepath.Ext(clean)),
		cacheControl: cacheControl,
	}
	if info.Size() <= spaMaxMemoryAssetBytes {
		if data, readErr := os.ReadFile(full); readErr == nil {
			if asset.contentType == "" {
				asset.contentType = http.DetectContentType(data)
			}
			hash := shortSHA256Hex(data)
			asset.raw = &spaVariant{
				data:   data,
				lenStr: strconv.Itoa(len(data)),
				etag:   `"` + hash + `"`,
			}
			if _, ok := fileSet[clean+".br"]; ok {
				if br := loadPrecompressedVariant(full+".br", "br", hash); br != nil {
					asset.br = br
					asset.hasPrecompressed = true
				}
			}
			if _, ok := fileSet[clean+".gz"]; ok {
				if gz := loadPrecompressedVariant(full+".gz", "gzip", hash); gz != nil {
					asset.gz = gz
					asset.hasPrecompressed = true
				}
			}
		}
	}
	if asset.contentType == "" {
		asset.contentType = "application/octet-stream"
	}
	return asset
}

func loadPrecompressedVariant(full, encoding, baseHash string) *spaVariant {
	info, err := os.Stat(full)
	if err != nil || info.IsDir() || info.Size() > spaMaxMemoryAssetBytes {
		return nil
	}
	data, err := os.ReadFile(full)
	if err != nil {
		return nil
	}
	return &spaVariant{
		data:     data,
		lenStr:   strconv.Itoa(len(data)),
		etag:     `"` + baseHash + "-" + encoding + `"`,
		encoding: encoding,
	}
}

func shortSHA256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:12])
}

func (h *spaHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	urlPath := r.URL.Path
	if urlPath == "/" || urlPath == "/index.html" {
		h.serveAsset(w, r, h.index, true)
		return
	}
	clean := path.Clean("/" + urlPath)
	if clean == "/" || clean == "/index.html" {
		h.serveAsset(w, r, h.index, true)
		return
	}
	if asset, ok := h.assets[clean]; ok {
		h.serveAsset(w, r, asset, false)
		return
	}
	if path.Ext(clean) != "" {
		http.NotFound(w, r)
		return
	}
	h.serveAsset(w, r, h.index, true)
}

func (h *spaHandler) serveAsset(w http.ResponseWriter, r *http.Request, asset *spaAsset, isIndex bool) {
	if asset == nil {
		http.NotFound(w, r)
		return
	}
	header := w.Header()
	header.Set("Cache-Control", asset.cacheControl)
	if isIndex {
		header.Set("Content-Security-Policy", webCSP)
	}
	if asset.raw == nil {
		http.ServeFile(w, r, asset.filePath)
		return
	}

	variant := asset.raw
	if asset.hasPrecompressed {
		addVaryAcceptEncoding(header)
		accept := r.Header.Get("Accept-Encoding")
		if asset.br != nil && acceptsEncoding(accept, "br") {
			variant = asset.br
		} else if asset.gz != nil && acceptsEncoding(accept, "gzip") {
			variant = asset.gz
		}
	}

	header.Set("ETag", variant.etag)
	if etagMatches(r.Header.Get("If-None-Match"), variant.etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}

	header.Set("Content-Type", asset.contentType)
	if variant.encoding != "" {
		header.Set("Content-Encoding", variant.encoding)
	}
	header.Set("Content-Length", variant.lenStr)
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(variant.data)
}

// etagMatches checks whether an If-None-Match header matches the given entity tag (supporting weak comparison and "*").
func etagMatches(header, target string) bool {
	if header == "" || target == "" {
		return false
	}
	targetOpaque := strings.TrimPrefix(target, "W/")
	for rest := header; rest != ""; {
		var item string
		if idx := strings.IndexByte(rest, ','); idx >= 0 {
			item = rest[:idx]
			rest = rest[idx+1:]
		} else {
			item = rest
			rest = ""
		}
		item = strings.TrimSpace(item)
		if item == "*" {
			return true
		}
		if strings.TrimPrefix(item, "W/") == targetOpaque {
			return true
		}
	}
	return false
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
