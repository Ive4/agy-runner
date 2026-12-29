package preview

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"agy-runner/internal/model"
)

var mimeTypes = map[string]string{
	".html":  "text/html; charset=utf-8",
	".htm":   "text/html; charset=utf-8",
	".js":    "text/javascript; charset=utf-8",
	".mjs":   "text/javascript; charset=utf-8",
	".cjs":   "text/javascript; charset=utf-8",
	".css":   "text/css; charset=utf-8",
	".json":  "application/json; charset=utf-8",
	".map":   "application/json; charset=utf-8",
	".svg":   "image/svg+xml",
	".png":   "image/png",
	".jpg":   "image/jpeg",
	".jpeg":  "image/jpeg",
	".gif":   "image/gif",
	".webp":  "image/webp",
	".ico":   "image/x-icon",
	".woff":  "font/woff",
	".woff2": "font/woff2",
	".ttf":   "font/ttf",
	".otf":   "font/otf",
	".txt":   "text/plain; charset=utf-8",
	".xml":   "application/xml; charset=utf-8",
	".pdf":   "application/pdf",
	".wasm":  "application/wasm",
	".mp4":   "video/mp4",
	".webm":  "video/webm",
	".mp3":   "audio/mpeg",
	".wav":   "audio/wav",
}

func getMimeType(filePath string) string {
	ext := strings.ToLower(filepath.Ext(filePath))
	if ct, ok := mimeTypes[ext]; ok {
		return ct
	}
	return "application/octet-stream"
}

func stripTrailingSeps(p string) string {
	if p == "" {
		return ""
	}
	if runtime.GOOS == "windows" {
		if len(p) >= 2 && p[1] == ':' {
			rest := strings.Trim(p[2:], `\/`)
			if rest == "" {
				return strings.ToUpper(p[:1]) + `:\`
			}
		}
		return strings.TrimRight(p, `\/`)
	}
	if len(p) > 1 {
		trimmed := strings.TrimRight(p, "/")
		if trimmed == "" {
			return "/"
		}
		return trimmed
	}
	return p
}

func normalizeRoot(raw string) string {
	target := strings.TrimSpace(raw)
	if target == "" {
		return ""
	}
	if abs, err := filepath.Abs(target); err == nil {
		target = abs
	} else {
		target = filepath.Clean(target)
	}
	if real, err := filepath.EvalSymlinks(target); err == nil {
		target = real
	}
	if runtime.GOOS == "windows" && len(target) >= 2 && target[1] == ':' {
		c := target[0]
		if c >= 'a' && c <= 'z' {
			target = string(c-'a'+'A') + target[1:]
		}
	}
	return stripTrailingSeps(target)
}

func rootKey(normalizedRoot string) string {
	if runtime.GOOS == "windows" {
		return strings.ToLower(normalizedRoot)
	}
	return normalizedRoot
}

func isInsideRoot(rootDir, targetPath string) bool {
	if rootDir == "" || targetPath == "" {
		return false
	}
	left := stripTrailingSeps(filepath.Clean(rootDir))
	right := stripTrailingSeps(filepath.Clean(targetPath))
	if runtime.GOOS == "windows" {
		left = strings.ToLower(left)
		right = strings.ToLower(right)
	}
	if left == right {
		return true
	}
	sep := string(filepath.Separator)
	prefix := left
	if !strings.HasSuffix(prefix, sep) {
		prefix += sep
	}
	return strings.HasPrefix(right, prefix)
}

type previewEntry struct {
	server   *http.Server
	listener net.Listener
	info     model.PreviewInfo
}

// Manager implements model.StaticPreviewer with one loopback HTTP server per root directory.
type Manager struct {
	mu      sync.Mutex
	servers map[string]*previewEntry
}

var _ model.StaticPreviewer = (*Manager)(nil)

// New creates a new StaticPreviewer Manager.
func New() *Manager {
	return &Manager{
		servers: make(map[string]*previewEntry),
	}
}

func writePlainError(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(code)
	_, _ = io.WriteString(w, msg)
}

func buildHandler(normalizedRoot string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			writePlainError(w, http.StatusMethodNotAllowed, "Method Not Allowed")
			return
		}

		// Use the raw request target on the wire before any URL dot-segment collapsing.
		rawTarget := r.RequestURI
		if rawTarget == "" {
			rawTarget = r.URL.RequestURI()
		}
		if rawTarget == "" {
			rawTarget = "/"
		}
		rawPath := rawTarget
		if qIdx := strings.IndexByte(rawPath, '?'); qIdx >= 0 {
			rawPath = rawPath[:qIdx]
		}
		if hIdx := strings.IndexByte(rawPath, '#'); hIdx >= 0 {
			rawPath = rawPath[:hIdx]
		}

		decodedPath, err := url.PathUnescape(rawPath)
		if err != nil {
			writePlainError(w, http.StatusBadRequest, "Bad Request")
			return
		}

		if strings.ContainsRune(decodedPath, '\x00') {
			writePlainError(w, http.StatusForbidden, "Forbidden")
			return
		}

		relRequest := strings.TrimLeft(decodedPath, `/\`)
		// Normalize both forward and backslashes so traversal checks work identically on all OSes.
		relFS := filepath.FromSlash(strings.ReplaceAll(relRequest, `\`, "/"))
		candidate := filepath.Clean(filepath.Join(normalizedRoot, relFS))

		if !isInsideRoot(normalizedRoot, candidate) {
			writePlainError(w, http.StatusForbidden, "Forbidden")
			return
		}

		var fileToServe string
		if _, err := os.Lstat(candidate); err == nil {
			realCandidate, err := filepath.EvalSymlinks(candidate)
			if err != nil {
				// Broken symlink: treat as missing unless it could escape root.
				fileToServe = ""
			} else if !isInsideRoot(normalizedRoot, realCandidate) {
				writePlainError(w, http.StatusForbidden, "Forbidden")
				return
			} else if st, err := os.Stat(realCandidate); err == nil {
				if st.IsDir() {
					idxCandidate := filepath.Join(realCandidate, "index.html")
					if realIdx, err := filepath.EvalSymlinks(idxCandidate); err == nil && isInsideRoot(normalizedRoot, realIdx) {
						if idxStat, err := os.Stat(realIdx); err == nil && idxStat.Mode().IsRegular() {
							fileToServe = realIdx
						}
					}
				} else if st.Mode().IsRegular() {
					fileToServe = realCandidate
				}
			}
		}

		if fileToServe == "" && filepath.Ext(decodedPath) == "" {
			spaIndex := filepath.Join(normalizedRoot, "index.html")
			if realIndex, err := filepath.EvalSymlinks(spaIndex); err == nil && isInsideRoot(normalizedRoot, realIndex) {
				if idxStat, err := os.Stat(realIndex); err == nil && idxStat.Mode().IsRegular() {
					fileToServe = realIndex
				}
			}
		}

		if fileToServe == "" {
			writePlainError(w, http.StatusNotFound, "Not Found")
			return
		}

		f, err := os.Open(fileToServe)
		if err != nil {
			writePlainError(w, http.StatusInternalServerError, "Internal Server Error")
			return
		}
		defer func() { _ = f.Close() }()

		st, err := f.Stat()
		if err != nil {
			writePlainError(w, http.StatusInternalServerError, "Internal Server Error")
			return
		}

		w.Header().Set("Content-Type", getMimeType(fileToServe))
		w.Header().Set("Content-Length", fmt.Sprintf("%d", st.Size()))
		w.Header().Set("Cache-Control", "no-cache")
		w.WriteHeader(http.StatusOK)

		if r.Method == http.MethodHead {
			return
		}
		_, _ = io.Copy(w, f)
	})
}

// EnsurePreviewServer starts or reuses a loopback HTTP static file server for rootDir.
func (m *Manager) EnsurePreviewServer(rootDir string) (model.PreviewInfo, error) {
	normalized := normalizeRoot(rootDir)
	if normalized == "" {
		return model.PreviewInfo{}, fmt.Errorf("Preview root does not exist: %s", rootDir)
	}
	stat, err := os.Stat(normalized)
	if err != nil {
		return model.PreviewInfo{}, fmt.Errorf("Preview root does not exist: %s", rootDir)
	}
	if !stat.IsDir() {
		return model.PreviewInfo{}, fmt.Errorf("Preview root is not a directory: %s", normalized)
	}

	key := rootKey(normalized)
	m.mu.Lock()
	defer m.mu.Unlock()

	if existing, ok := m.servers[key]; ok {
		return existing.info, nil
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return model.PreviewInfo{}, err
	}
	port := ln.Addr().(*net.TCPAddr).Port
	urlStr := fmt.Sprintf("http://127.0.0.1:%d", port)
	info := model.PreviewInfo{
		URL:     urlStr,
		Port:    port,
		RootDir: normalized,
	}

	srv := &http.Server{
		Handler: buildHandler(normalized),
	}
	entry := &previewEntry{
		server:   srv,
		listener: ln,
		info:     info,
	}
	m.servers[key] = entry

	go func() {
		_ = srv.Serve(ln)
	}()

	return info, nil
}

// ListPreviews returns all active static preview servers.
func (m *Manager) ListPreviews() []model.PreviewInfo {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]model.PreviewInfo, 0, len(m.servers))
	for _, entry := range m.servers {
		out = append(out, entry.info)
	}
	return out
}

// CloseAll shuts down all active static preview servers.
func (m *Manager) CloseAll() error {
	m.mu.Lock()
	entries := make([]*previewEntry, 0, len(m.servers))
	for _, entry := range m.servers {
		entries = append(entries, entry)
	}
	m.servers = make(map[string]*previewEntry)
	m.mu.Unlock()

	var firstErr error
	for _, entry := range entries {
		if err := entry.server.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}
