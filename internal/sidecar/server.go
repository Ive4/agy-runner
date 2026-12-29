package sidecar

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var (
	allowedHostPattern     = regexp.MustCompile(`^(127\.0\.0\.1|localhost)(:\d+)?$`)
	applicationJSONPattern = regexp.MustCompile(`(?i)^application/json(?:\s*;|$)`)
)

type staticAssetMeta struct {
	file         string
	useLogoPath  bool
	contentType  string
}

var staticWhitelist = map[string]staticAssetMeta{
	"/":           {file: "index.html", contentType: "text/html; charset=utf-8"},
	"/styles.css": {file: "styles.css", contentType: "text/css; charset=utf-8"},
	"/app.js":     {file: "app.js", contentType: "text/javascript; charset=utf-8"},
	"/logo.svg":   {useLogoPath: true, contentType: "image/svg+xml"},
}

const standalonePreloadStub = `// Standalone mode preload stub
(function () {
  if (window.sidecar) return;
})();
`

// Server represents a running Sidecar or Standalone HTTP server wrapping Runtime.
type Server struct {
	Mode    string // "sidecar" | "standalone"
	Port    int
	URL     string
	Runtime *Runtime

	httpServer *http.Server
	listener   net.Listener
}

// Close shuts down the HTTP server and runtime cleanly.
func (s *Server) Close(ctx context.Context) error {
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
	}
	var err error
	if s.Runtime != nil {
		err = s.Runtime.Close(ctx)
	}
	if s.httpServer != nil {
		_ = s.httpServer.Shutdown(ctx)
		_ = s.httpServer.Close()
	}
	return err
}

// StartSidecarServer starts the native Go replacement for `sidecar_sdk` + `sidecars/runner/main.mjs`.
func StartSidecarServer(ctx context.Context, cfg RuntimeConfig) (*Server, error) {
	rt := NewRuntime(cfg)
	if _, err := rt.StartInternalServer(); err != nil {
		_ = rt.Close(ctx)
		return nil, err
	}

	portStr := strings.TrimSpace(cfg.SidecarPort)
	if portStr == "" {
		portStr = strings.TrimSpace(rt.env("ANTIGRAVITY_SIDECAR_WEB_PORT"))
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 0 || port > 65535 {
		_ = rt.Close(ctx)
		return nil, fmt.Errorf("invalid ANTIGRAVITY_SIDECAR_WEB_PORT: %q", portStr)
	}

	token := cfg.SidecarToken
	if token == "" {
		token = rt.env("ANTIGRAVITY_SIDECAR_UI_TOKEN")
	}

	preloadJS := loadPreloadJS(rt)
	mux := http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		pathname := req.URL.Path
		if req.Method != http.MethodGet && pathname != "/preload.js" && token != "" {
			provided := req.Header.Get("x-sidecar-token")
			if provided == "" {
				provided = req.URL.Query().Get("token")
			}
			if !subtleEqual(provided, token) {
				writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthorized"})
				return
			}
		}

		if req.Method == http.MethodGet {
			if pathname == "/preload.js" {
				w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
				w.Header().Set("Cache-Control", "no-store")
				w.Header().Set("X-Content-Type-Options", "nosniff")
				w.WriteHeader(http.StatusOK)
				_, _ = io.WriteString(w, preloadJS)
				return
			}
			if _, ok := staticWhitelist[pathname]; ok {
				serveStaticAsset(w, pathname, rt.cfg.PublicDir, rt.cfg.LogoSVGPath)
				return
			}
		}

		if strings.HasPrefix(pathname, "/_sidecar/") {
			handleSystemSidecarAPI(w, req, rt)
			return
		}

		if _, isPublic := publicAPIRouteSet[pathname]; isPublic {
			if req.Method != http.MethodPost {
				w.Header().Set("Allow", http.MethodPost)
				writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "Method Not Allowed"})
				return
			}
			body, status, readErr := readJSONBody(req, MaxAPIBodyBytes)
			if readErr != nil {
				writeJSON(w, status, map[string]any{"ok": false, "error": readErr.Error()})
				return
			}
			resp := rt.DispatchPublicAPI(req.Context(), pathname, body, DispatchContext{})
			writeJSON(w, resp.StatusCode, resp.Body)
			return
		}

		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, "Not found")
	})

	addr := fmt.Sprintf("127.0.0.1:%d", port)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		_ = rt.Close(ctx)
		return nil, err
	}
	boundPort := ln.Addr().(*net.TCPAddr).Port
	srv := &http.Server{Handler: mux}
	go func() {
		_ = srv.Serve(ln)
	}()

	// Emit the exact readiness line expected by Antigravity's sidecar host and flush immediately.
	line := fmt.Sprintf("[sidecar] listening on 127.0.0.1:%d\n", boundPort)
	_, _ = io.WriteString(rt.cfg.Stdout, line)
	if f, ok := rt.cfg.Stdout.(*os.File); ok {
		_ = f.Sync()
	}

	return &Server{
		Mode:       "sidecar",
		Port:       boundPort,
		URL:        fmt.Sprintf("http://127.0.0.1:%d", boundPort),
		Runtime:    rt,
		httpServer: srv,
		listener:   ln,
	}, nil
}

// StartStandaloneServer starts the strict loopback HTTP server for browser/proto standalone mode.
func StartStandaloneServer(ctx context.Context, cfg RuntimeConfig) (*Server, error) {
	rt := NewRuntime(cfg)
	if _, err := rt.StartInternalServer(); err != nil {
		_ = rt.Close(ctx)
		return nil, err
	}

	rawPort := strings.TrimSpace(cfg.Port)
	if rawPort == "" {
		rawPort = strings.TrimSpace(rt.env("AGY_RUNNER_PORT"))
	}
	port := ResolveStandalonePort(rawPort)

	handler := http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		host := req.Host
		if !allowedHostPattern.MatchString(host) {
			writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "Forbidden Host header."})
			return
		}

		pathname := req.URL.Path
		if pathname == "/preload.js" {
			if req.Method != http.MethodGet {
				w.Header().Set("Allow", http.MethodGet)
				writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "Method Not Allowed."})
				return
			}
			w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, standalonePreloadStub)
			return
		}

		if strings.HasPrefix(pathname, "/api/") {
			if _, ok := publicAPIRouteSet[pathname]; !ok {
				writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "API route not found: " + pathname})
				return
			}
			if req.Method != http.MethodPost {
				w.Header().Set("Allow", http.MethodPost)
				writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "API endpoints only accept POST."})
				return
			}
			origin := req.Header.Get("Origin")
			expectedOrigin := "http://" + host
			if origin != expectedOrigin {
				writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "Forbidden cross-origin or missing Origin header."})
				return
			}
			ct := req.Header.Get("Content-Type")
			if !applicationJSONPattern.MatchString(ct) {
				writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "Content-Type must start with application/json."})
				return
			}
			body, status, readErr := readJSONBody(req, MaxAPIBodyBytes)
			if readErr != nil {
				writeJSON(w, status, map[string]any{"ok": false, "error": readErr.Error()})
				return
			}

			queryDemo := req.URL.Query().Get("demo") == "1"
			queryScenario := req.URL.Query().Get("scenario")
			if referer := req.Header.Get("Referer"); referer != "" {
				if refURL, err := url.Parse(referer); err == nil {
					if refURL.Scheme+"://"+refURL.Host == expectedOrigin {
						if !queryDemo && refURL.Query().Get("demo") == "1" {
							queryDemo = true
						}
						if queryScenario == "" && refURL.Query().Get("scenario") != "" {
							queryScenario = refURL.Query().Get("scenario")
						}
					}
				}
			}

			resp := rt.DispatchPublicAPI(req.Context(), pathname, body, DispatchContext{
				QueryDemo:     queryDemo,
				QueryScenario: queryScenario,
			})
			writeJSON(w, resp.StatusCode, resp.Body)
			return
		}

		if req.Method == http.MethodGet {
			if _, ok := staticWhitelist[pathname]; ok {
				serveStaticAsset(w, pathname, rt.cfg.PublicDir, rt.cfg.LogoSVGPath)
				return
			}
		}

		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, "Not found")
	})

	addr := fmt.Sprintf("127.0.0.1:%d", port)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		_ = rt.Close(ctx)
		return nil, err
	}
	boundPort := ln.Addr().(*net.TCPAddr).Port
	srv := &http.Server{Handler: handler}
	go func() {
		_ = srv.Serve(ln)
	}()

	return &Server{
		Mode:       "standalone",
		Port:       boundPort,
		URL:        fmt.Sprintf("http://127.0.0.1:%d", boundPort),
		Runtime:    rt,
		httpServer: srv,
		listener:   ln,
	}, nil
}

// BootRunnerServer automatically selects Sidecar or Standalone mode based on ANTIGRAVITY_SIDECAR_WEB_PORT.
func BootRunnerServer(ctx context.Context, args []string, cfg RuntimeConfig) (*Server, error) {
	opts := ParseCLIOptions(args)
	if opts.Demo {
		cfg.DefaultDemo = true
	}
	if opts.Scenario != "" {
		cfg.DefaultScenario = opts.Scenario
	}
	if opts.Port != "" {
		cfg.Port = opts.Port
	}
	if len(opts.Positional) > 0 && cfg.DefaultWorkspacePath == "" {
		ws := opts.Positional[0]
		if !filepath.IsAbs(ws) {
			if cwd, err := os.Getwd(); err == nil {
				ws = filepath.Join(cwd, ws)
			}
		}
		cfg.DefaultWorkspacePath = ws
	}

	sidecarPort := strings.TrimSpace(cfg.SidecarPort)
	if sidecarPort == "" {
		if cfg.Env != nil {
			sidecarPort = strings.TrimSpace(cfg.Env["ANTIGRAVITY_SIDECAR_WEB_PORT"])
		} else {
			sidecarPort = strings.TrimSpace(os.Getenv("ANTIGRAVITY_SIDECAR_WEB_PORT"))
		}
	}

	if sidecarPort != "" {
		// Release plugin directory handle on Windows in sidecar mode.
		_ = os.Chdir(os.TempDir())
		return StartSidecarServer(ctx, cfg)
	}

	srv, err := StartStandaloneServer(ctx, cfg)
	if err != nil {
		return nil, err
	}
	suffix := ""
	if cfg.DefaultDemo {
		suffix = "/?demo=1"
	}
	_, _ = fmt.Fprintf(srv.Runtime.cfg.Stdout, "[agy-runner] Standalone server listening at %s%s\n", srv.URL, suffix)
	return srv, nil
}

func loadPreloadJS(rt *Runtime) string {
	candidates := []string{}
	if p := strings.TrimSpace(rt.env("ANTIGRAVITY_SIDECAR_PRELOAD_PATH")); p != "" {
		candidates = append(candidates, p)
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		candidates = append(candidates, filepath.Join(home, ".gemini", "antigravity", "lib", "node_modules", "sidecar_sdk", "preload.js"))
	}
	for _, path := range candidates {
		if data, err := os.ReadFile(path); err == nil && len(data) > 0 {
			return string(data)
		}
	}
	return standalonePreloadStub
}

func handleSystemSidecarAPI(w http.ResponseWriter, req *http.Request, rt *Runtime) {
	if req.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "Method Not Allowed"})
		return
	}
	body, status, err := readJSONBody(req, MaxAPIBodyBytes)
	if err != nil {
		writeJSON(w, status, map[string]any{"error": err.Error()})
		return
	}
	exe := strings.TrimSpace(rt.env("ANTIGRAVITY_AGENTAPI_EXE"))
	var subArgs []string
	var projectID string
	switch req.URL.Path {
	case "/_sidecar/send-message":
		subArgs = append(subArgs, "send-message")
		if title := getString(body, "title"); title != "" {
			subArgs = append(subArgs, "--title", title)
		}
		subArgs = append(subArgs, getString(body, "conversationId"), getString(body, "message"))
		projectID = getString(body, "projectId")
	case "/_sidecar/new-conversation":
		modelName := getString(body, "model")
		if modelName == "" {
			modelName = "flash"
		}
		subArgs = append(subArgs, "new-conversation", "--model", modelName, getString(body, "message"))
		projectID = getString(body, "projectId")
	case "/_sidecar/get-conversation-metadata":
		subArgs = append(subArgs, "get-conversation-metadata", getString(body, "conversationId"))
	default:
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "Not found"})
		return
	}

	var bin string
	var args []string
	if exe != "" {
		bin = exe
		args = append([]string{"agentapi"}, subArgs...)
	} else {
		bin = "agentapi"
		args = subArgs
	}
	out, execErr := rt.execAgentAPI(req.Context(), bin, args, projectID)
	if execErr != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": execErr.Error()})
		return
	}
	trimmed := strings.TrimSpace(string(out))
	if trimmed == "" {
		writeJSON(w, http.StatusOK, map[string]any{})
		return
	}
	var parsed any
	if err := json.Unmarshal([]byte(trimmed), &parsed); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, parsed)
}

func serveStaticAsset(w http.ResponseWriter, pathname, publicDir, logoSVGPath string) {
	meta, ok := staticWhitelist[pathname]
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, "Not found")
		return
	}
	var target string
	if meta.useLogoPath {
		target = logoSVGPath
	} else if publicDir != "" {
		target = filepath.Join(publicDir, meta.file)
	}
	if target == "" {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, "Not found")
		return
	}
	data, err := os.ReadFile(target)
	if err != nil {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if errors.Is(err, os.ErrNotExist) {
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, "Not found")
		} else {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = io.WriteString(w, "Internal asset error")
		}
		return
	}
	w.Header().Set("Content-Type", meta.contentType)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func subtleEqual(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}
