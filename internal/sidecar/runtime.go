package sidecar

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"agy-runner/internal/model"
)

// PublicAPIRoutes lists all public POST API endpoints served by sidecar and standalone servers.
var PublicAPIRoutes = []string{
	"/api/state",
	"/api/events",
	"/api/service/action",
	"/api/delivery/action",
	"/api/global/action",
	"/api/ui-prefs/update",
	"/api/item/update",
	"/api/ai/handoff",
	"/api/open-external",
	"/api/demo/action",
}

var publicAPIRouteSet = func() map[string]struct{} {
	m := make(map[string]struct{}, len(PublicAPIRoutes))
	for _, r := range PublicAPIRoutes {
		m[r] = struct{}{}
	}
	return m
}()

var scopeServiceActionMap = map[string]string{
	"start_visible": "start_visible",
	"stop_visible":  "stop_visible",
	"start_repo":    "start_repos",
	"stop_repo":     "stop_repos",
	"stop_hidden":   "stop_hidden",
}

var validScopeActions = map[string]struct{}{
	"start_visible":   {},
	"stop_visible":    {},
	"start_repos":     {},
	"stop_repos":      {},
	"restart_repos":   {},
	"stop_all_global": {},
	"stop_hidden":     {},
}

var runtimeOnlyItemFields = []string{
	"status",
	"activePort",
	"activeUrl",
	"driftedFromPort",
	"external",
	"externalPid",
	"conflictKind",
	"conflictOwner",
	"errorSummary",
	"durationMs",
	"durationText",
	"finishedAt",
	"artifact",
	"artifacts",
	"exitCode",
}

// RuntimeConfig configures the AGY Runner sidecar/standalone runtime.
type RuntimeConfig struct {
	RegistryStore  model.RegistryStore
	UiPrefsStore   model.UiPrefsStore
	StaticPreview  model.StaticPreviewer
	ProcessManager model.ProcessManager
	DemoController model.DemoController

	HandoffFn                func(ctx context.Context, req HandoffRequest) (map[string]any, error)
	BuildMultiRootEntriesFn  func(workspacePaths []string) ([]string, []model.MultiRootEntry, map[string]int)
	ResolveMultiRootTargetFn func(workspacePaths []string, itemID, repoIDHint string) *model.MultiRootTarget
	DiscoverChildGitReposFn  func(rootWs string) []model.ChildGitRepo
	NormalizePathFn          func(raw string) string
	NormalizePathsFn         func(paths []string, single string) []string
	ComputeMultiRootIDFn     func(workspacePaths []string) string
	OpenExternalFn           func(rawURL string) error
	AgentAPIExecFn           func(ctx context.Context, bin string, args []string, projectID string) ([]byte, error)

	DataDir               string
	DefaultDemo           bool
	DefaultScenario       string
	DefaultWorkspacePath  string
	PublicDir             string
	LogoSVGPath           string
	Port                  string
	SidecarPort           string
	SidecarToken          string
	DisableInternalServer bool
	Env                   map[string]string
	Stdout                io.Writer

	PollMinTimeoutMs     int
	PollMaxTimeoutMs     int
	PollDefaultTimeoutMs int
}

// DispatchContext carries per-request metadata for DispatchPublicAPI.
type DispatchContext struct {
	QueryDemo     bool
	QueryScenario string
}

// APIResponse represents a structured JSON HTTP response from Runtime.
type APIResponse struct {
	StatusCode int
	Body       map[string]any
}

// Runtime coordinates stores, process manager, demo controller, version long-polling,
// the authenticated internal loopback daemon, and public API dispatching.
type Runtime struct {
	cfg        RuntimeConfig
	dataDir    string
	daemonPath string
	daemonTok  string
	defaultWS  string

	mu             sync.Mutex
	version        int64
	waiters        map[chan struct{}]struct{}
	internalServer *http.Server
	internalLn     net.Listener
	daemonInfo     *model.DaemonInfo
	closed         bool
}

// NewRuntime creates a new Runtime using the supplied dependencies.
func NewRuntime(cfg RuntimeConfig) *Runtime {
	if cfg.PollMinTimeoutMs <= 0 {
		cfg.PollMinTimeoutMs = MinPollTimeoutMs
	}
	if cfg.PollMaxTimeoutMs <= 0 {
		cfg.PollMaxTimeoutMs = MaxPollTimeoutMs
	}
	if cfg.PollDefaultTimeoutMs <= 0 {
		cfg.PollDefaultTimeoutMs = DefaultPollTimeoutMs
	}
	if cfg.Stdout == nil {
		cfg.Stdout = os.Stdout
	}
	dataDir := strings.TrimSpace(cfg.DataDir)
	if dataDir == "" && cfg.RegistryStore != nil {
		dataDir = cfg.RegistryStore.DataDir()
	}
	if dataDir == "" && cfg.UiPrefsStore != nil {
		dataDir = cfg.UiPrefsStore.DataDir()
	}
	r := &Runtime{
		cfg:        cfg,
		dataDir:    dataDir,
		daemonPath: DaemonInfoPath(dataDir),
		daemonTok:  generateHexToken(24),
		version:    1,
		waiters:    make(map[chan struct{}]struct{}),
	}
	if strings.TrimSpace(cfg.DefaultWorkspacePath) != "" {
		r.defaultWS = r.normalizePath(cfg.DefaultWorkspacePath)
	}
	return r
}

func generateHexToken(numBytes int) string {
	b := make([]byte, numBytes)
	if _, err := rand.Read(b); err != nil {
		// Fallback to timestamp hex only if crypto/rand somehow fails.
		return fmt.Sprintf("%x", time.Now().UnixNano())
	}
	return hex.EncodeToString(b)
}

// DataDir returns the resolved plugin data directory.
func (r *Runtime) DataDir() string { return r.dataDir }

// DaemonPath returns the path to daemon.json.
func (r *Runtime) DaemonPath() string { return r.daemonPath }

// DaemonToken returns the bearer token expected by the internal daemon.
func (r *Runtime) DaemonToken() string { return r.daemonTok }

// DaemonInfo returns the active daemon metadata, or nil if not started.
func (r *Runtime) DaemonInfo() *model.DaemonInfo {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.daemonInfo == nil {
		return nil
	}
	cp := *r.daemonInfo
	return &cp
}

// Version returns the current monotonic state version.
func (r *Runtime) Version() int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.version
}

// BumpVersion increments the state version and wakes all active /api/events waiters.
func (r *Runtime) BumpVersion() int64 {
	r.mu.Lock()
	r.version++
	v := r.version
	if len(r.waiters) > 0 {
		for ch := range r.waiters {
			close(ch)
			delete(r.waiters, ch)
		}
	}
	r.mu.Unlock()
	return v
}

// WaitForVersion blocks until version > since, timeoutMs elapses, or ctx is canceled.
func (r *Runtime) WaitForVersion(ctx context.Context, since int64, timeoutMs int) (bool, int64) {
	r.mu.Lock()
	if r.version > since {
		v := r.version
		r.mu.Unlock()
		return true, v
	}
	if r.closed {
		v := r.version
		r.mu.Unlock()
		return false, v
	}
	ch := make(chan struct{})
	r.waiters[ch] = struct{}{}
	r.mu.Unlock()

	if timeoutMs <= 0 {
		timeoutMs = r.cfg.PollDefaultTimeoutMs
	}
	if timeoutMs < r.cfg.PollMinTimeoutMs {
		timeoutMs = r.cfg.PollMinTimeoutMs
	}
	if timeoutMs > r.cfg.PollMaxTimeoutMs {
		timeoutMs = r.cfg.PollMaxTimeoutMs
	}

	timer := time.NewTimer(time.Duration(timeoutMs) * time.Millisecond)
	defer timer.Stop()

	if ctx == nil {
		ctx = context.Background()
	}

	changed := false
	select {
	case <-ch:
		r.mu.Lock()
		changed = !r.closed && r.version > since
		v := r.version
		r.mu.Unlock()
		return changed, v
	case <-timer.C:
	case <-ctx.Done():
	}

	r.mu.Lock()
	if _, ok := r.waiters[ch]; ok {
		delete(r.waiters, ch)
		close(ch)
	}
	if r.version > since && !r.closed && ctx.Err() == nil {
		changed = true
	}
	v := r.version
	r.mu.Unlock()
	return changed, v
}

// StartInternalServer binds an authenticated loopback daemon on 127.0.0.1:0 and writes daemon.json (0600).
func (r *Runtime) StartInternalServer() (*model.DaemonInfo, error) {
	if r.cfg.DisableInternalServer {
		return nil, nil
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	addr := ln.Addr().(*net.TCPAddr)
	srv := &http.Server{
		Handler: http.HandlerFunc(r.serveInternalHTTP),
	}
	info := &model.DaemonInfo{
		Port:      addr.Port,
		Token:     r.daemonTok,
		PID:       os.Getpid(),
		StartedAt: time.Now().UTC().Format(time.RFC3339Nano),
	}
	if r.dataDir != "" {
		if err := WriteJSONAtomic(r.daemonPath, info, 0o600); err != nil {
			_ = ln.Close()
			return nil, err
		}
	}
	r.mu.Lock()
	r.internalLn = ln
	r.internalServer = srv
	r.daemonInfo = info
	r.mu.Unlock()

	go func() {
		_ = srv.Serve(ln)
	}()
	cp := *info
	return &cp, nil
}

// Close wakes all waiters, removes owned daemon.json, closes the internal server,
// and disposes ProcessManager / StaticPreview / DemoController.
func (r *Runtime) Close(ctx context.Context) error {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return nil
	}
	r.closed = true
	for ch := range r.waiters {
		close(ch)
		delete(r.waiters, ch)
	}
	srv := r.internalServer
	hadDaemon := r.daemonInfo != nil
	r.internalServer = nil
	r.internalLn = nil
	r.daemonInfo = nil
	r.mu.Unlock()

	if r.cfg.DemoController != nil {
		r.cfg.DemoController.Dispose()
	}
	if hadDaemon && r.daemonPath != "" {
		RemoveDaemonInfoIfOwned(r.daemonPath, os.Getpid())
	}
	if srv != nil {
		if ctx == nil {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
		}
		_ = srv.Shutdown(ctx)
		_ = srv.Close()
	}
	if r.cfg.ProcessManager != nil {
		_ = r.cfg.ProcessManager.Dispose(ctx)
	}
	if r.cfg.StaticPreview != nil {
		_ = r.cfg.StaticPreview.CloseAll()
	}
	return nil
}

func (r *Runtime) serveInternalHTTP(w http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "Method Not Allowed"})
		return
	}
	if !safeCompareBearer(req.Header.Get("Authorization"), r.daemonTok) {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "Unauthorized"})
		return
	}
	body, status, err := readJSONBody(req, MaxAPIBodyBytes)
	if err != nil {
		writeJSON(w, status, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	resp := r.HandleInternalRoute(req.Context(), req.URL.Path, body)
	writeJSON(w, resp.StatusCode, resp.Body)
}

// HandleInternalRoute handles authenticated `/internal/*` daemon calls.
func (r *Runtime) HandleInternalRoute(ctx context.Context, pathname string, body map[string]any) APIResponse {
	switch pathname {
	case "/internal/ping":
		return APIResponse{StatusCode: http.StatusOK, Body: map[string]any{"ok": true, "pid": os.Getpid()}}

	case "/internal/get-project":
		wsList := r.resolveWSList(body)
		if len(wsList) == 0 {
			return errResp(http.StatusBadRequest, "workspacePath is required")
		}
		view, err := r.getProjectViewSafe(ctx, wsList)
		if err != nil {
			return errResp(http.StatusInternalServerError, err.Error())
		}
		return okResp(map[string]any{"ok": true, "view": view})

	case "/internal/register-project":
		ws := r.resolveWS(getString(body, "workspacePath"))
		if ws == "" {
			return errResp(http.StatusBadRequest, "workspacePath is required")
		}
		if r.cfg.RegistryStore == nil {
			return errResp(http.StatusInternalServerError, "registry store unavailable")
		}
		var repos []model.RepoSpec
		var services []model.ServiceSpec
		var deliveries []model.DeliverySpec
		if err := decodeField(body, "repos", &repos); err != nil {
			return errResp(http.StatusBadRequest, "invalid repos: "+err.Error())
		}
		if err := decodeField(body, "services", &services); err != nil {
			return errResp(http.StatusBadRequest, "invalid services: "+err.Error())
		}
		if err := decodeField(body, "deliveries", &deliveries); err != nil {
			return errResp(http.StatusBadRequest, "invalid deliveries: "+err.Error())
		}
		project, err := r.cfg.RegistryStore.RegisterProject(ws, getString(body, "displayName"), repos, services, deliveries)
		if err != nil {
			return errResp(http.StatusInternalServerError, err.Error())
		}
		r.BumpVersion()
		view, err := r.getProjectViewSafe(ctx, []string{ws})
		if err != nil {
			return errResp(http.StatusInternalServerError, err.Error())
		}
		return okResp(map[string]any{"ok": true, "project": project, "view": view})

	case "/internal/upsert-item":
		ws := r.resolveWS(getString(body, "workspacePath"))
		kind := getString(body, "kind")
		rawItem, hasItem := body["item"].(map[string]any)
		if ws == "" || kind == "" || !hasItem {
			return errResp(http.StatusBadRequest, "workspacePath, kind, and item are required")
		}
		project, err := r.upsertItem(ws, kind, rawItem)
		if err != nil {
			return errResp(http.StatusBadRequest, err.Error())
		}
		r.BumpVersion()
		view, err := r.getProjectViewSafe(ctx, []string{ws})
		if err != nil {
			return errResp(http.StatusInternalServerError, err.Error())
		}
		return okResp(map[string]any{"ok": true, "project": project, "view": view})

	case "/internal/remove-item":
		ws := r.resolveWS(getString(body, "workspacePath"))
		itemID := getString(body, "itemId")
		if ws == "" || itemID == "" {
			return errResp(http.StatusBadRequest, "workspacePath and itemId are required")
		}
		if r.cfg.RegistryStore == nil {
			return errResp(http.StatusInternalServerError, "registry store unavailable")
		}
		project, err := r.cfg.RegistryStore.RemoveItem(ws, itemID)
		if err != nil {
			return errResp(http.StatusInternalServerError, err.Error())
		}
		r.BumpVersion()
		view, err := r.getProjectViewSafe(ctx, []string{ws})
		if err != nil {
			return errResp(http.StatusInternalServerError, err.Error())
		}
		return okResp(map[string]any{"ok": true, "project": project, "view": view})

	case "/internal/trigger-item":
		wsList := r.resolveWSList(body)
		itemID := getString(body, "itemId")
		action := getString(body, "action")
		if len(wsList) == 0 || itemID == "" || action == "" {
			return errResp(http.StatusBadRequest, "workspacePath, itemId, and action are required")
		}
		if r.cfg.ProcessManager == nil {
			return errResp(http.StatusInternalServerError, "process manager unavailable")
		}
		targetWS := wsList[0]
		targetItemID := itemID
		if len(wsList) >= 2 {
			resolved := r.resolveMultiRootTarget(wsList, itemID, getString(body, "repoId"))
			if resolved == nil {
				return errResp(http.StatusNotFound, "Item not found: "+itemID)
			}
			targetWS = resolved.RootPath
			targetItemID = resolved.RawItemID
		}
		result, statusCode, err := r.executeTriggerItem(ctx, targetWS, targetItemID, action)
		if err != nil {
			return errResp(statusCode, err.Error())
		}
		r.BumpVersion()
		view, viewErr := r.getProjectViewSafe(ctx, wsList)
		if viewErr != nil {
			return errResp(http.StatusInternalServerError, viewErr.Error())
		}
		return okResp(map[string]any{"ok": true, "result": result, "view": view})

	case "/internal/control-scope":
		wsList := r.resolveWSList(body)
		action := getString(body, "action")
		if len(wsList) == 0 || action == "" {
			return errResp(http.StatusBadRequest, "workspacePath and action are required")
		}
		if _, ok := validScopeActions[action]; !ok {
			return errResp(http.StatusBadRequest, "Unsupported action: "+action)
		}
		if r.cfg.ProcessManager == nil {
			return errResp(http.StatusInternalServerError, "process manager unavailable")
		}
		respectAutoStart := true
		if b, ok := getBool(body, "respectAutoStart"); ok {
			respectAutoStart = b
		}
		scopeOpts := model.ControlScopeOptions{
			Action:           action,
			RepoIDs:          extractRepoIDs(body),
			RespectAutoStart: &respectAutoStart,
			ForceReleasePort: getBoolDefault(body, "forceReleasePort", false),
		}
		var result model.ScopeResult
		var err error
		if len(wsList) >= 2 {
			result, err = r.cfg.ProcessManager.ControlMultiRootScope(ctx, wsList, scopeOpts)
		} else {
			result, err = r.cfg.ProcessManager.ControlScope(ctx, wsList[0], scopeOpts)
		}
		if err != nil {
			return errResp(http.StatusInternalServerError, err.Error())
		}
		result.EnsureNonNil()
		r.BumpVersion()
		view, viewErr := r.getProjectViewSafe(ctx, wsList)
		if viewErr != nil {
			return errResp(http.StatusInternalServerError, viewErr.Error())
		}
		return okResp(map[string]any{"ok": true, "result": result, "view": view})

	case "/internal/set-view":
		wsList := r.resolveWSList(body)
		if len(wsList) == 0 {
			return errResp(http.StatusBadRequest, "workspacePath is required")
		}
		if r.cfg.UiPrefsStore == nil {
			return errResp(http.StatusInternalServerError, "ui prefs store unavailable")
		}
		patch, err := extractUiPrefsPatch(body)
		if err != nil {
			return errResp(http.StatusBadRequest, err.Error())
		}
		uiPrefs, err := r.updateUiPrefs(ctx, wsList, patch)
		if err != nil {
			return errResp(http.StatusInternalServerError, err.Error())
		}
		r.BumpVersion()
		view, err := r.getProjectViewSafe(ctx, wsList)
		if err != nil {
			return errResp(http.StatusInternalServerError, err.Error())
		}
		return okResp(map[string]any{"ok": true, "uiPrefs": uiPrefs, "view": view})

	case "/internal/list-running":
		var exclude []string
		if raw := getString(body, "excludeWorkspacePath"); raw != "" {
			exclude = []string{r.normalizePath(raw)}
		}
		var running []model.RunningService
		if r.cfg.ProcessManager != nil {
			running = r.cfg.ProcessManager.GetGlobalRunning(exclude)
		}
		if running == nil {
			running = []model.RunningService{}
		}
		return okResp(map[string]any{"ok": true, "running": running})

	case "/internal/ai-handoff":
		wsList := r.resolveWSList(body)
		if len(wsList) == 0 {
			return errResp(http.StatusBadRequest, "workspacePath is required")
		}
		return r.runAIHandoff(ctx, HandoffRequest{
			WorkspacePath:       wsList[0],
			WorkspacePaths:      wsList,
			TargetWorkspacePath: getString(body, "targetWorkspacePath"),
			Mode:                getString(body, "mode"),
			Kind:                getString(body, "kind"),
			ItemID:              getString(body, "itemId"),
			RepoID:              getString(body, "repoId"),
			ConversationID:      getString(body, "conversationId"),
		})

	default:
		return errResp(http.StatusNotFound, "Internal route not found: "+pathname)
	}
}

// DispatchPublicAPI dispatches one of the PublicAPIRoutes.
func (r *Runtime) DispatchPublicAPI(ctx context.Context, pathname string, body map[string]any, dctx DispatchContext) APIResponse {
	if body == nil {
		body = map[string]any{}
	}
	demo := r.isDemoRequest(body, dctx)
	requestedScenario := getString(body, "scenario")
	if requestedScenario == "" {
		requestedScenario = dctx.QueryScenario
	}

	switch pathname {
	case "/api/open-external":
		rawURL := getString(body, "url")
		href, err := ValidateExternalURL(rawURL)
		if err != nil {
			return APIResponse{StatusCode: http.StatusBadRequest, Body: map[string]any{"ok": false, "error": err.Error(), "statusCode": 400}}
		}
		opener := r.cfg.OpenExternalFn
		if opener == nil {
			opener = OpenExternalURL
		}
		if err := opener(href); err != nil {
			return APIResponse{StatusCode: http.StatusInternalServerError, Body: map[string]any{"ok": false, "error": err.Error(), "statusCode": 500}}
		}
		return okResp(map[string]any{"ok": true, "url": href})

	case "/api/demo/action":
		if r.cfg.DemoController == nil {
			return errResp(http.StatusInternalServerError, "demo controller unavailable")
		}
		action := getString(body, "action")
		var view model.ProjectView
		switch action {
		case "select_scenario":
			view = r.cfg.DemoController.SelectScenario(getString(body, "scenario"))
		case "reset":
			view = r.cfg.DemoController.Reset(getString(body, "scenario"))
		case "simulate_register":
			view = r.cfg.DemoController.SimulateRegister(getString(body, "scenario"))
		case "simulate_ai_fix":
			view = r.cfg.DemoController.SimulateAIFix(getString(body, "itemId"), getString(body, "kind"), getString(body, "scenario"))
		default:
			return errResp(http.StatusBadRequest, "Unsupported demo action: "+action)
		}
		view.EnsureNonNil()
		return okResp(map[string]any{
			"ok":             true,
			"version":        r.Version(),
			"demo":           true,
			"activeScenario": r.cfg.DemoController.GetScenarioID(),
			"scenarios":      r.cfg.DemoController.ListScenarios(),
			"view":           view,
		})

	case "/api/state":
		if demo && r.cfg.DemoController != nil {
			scenarioID := requestedScenario
			if scenarioID == "" {
				scenarioID = r.cfg.DemoController.GetScenarioID()
			}
			view := r.cfg.DemoController.GetProjectView(scenarioID)
			view.EnsureNonNil()
			return okResp(map[string]any{
				"ok":             true,
				"version":        r.Version(),
				"demo":           true,
				"activeScenario": scenarioID,
				"scenarios":      r.cfg.DemoController.ListScenarios(),
				"view":           view,
			})
		}
		wsList := r.resolveWSList(body)
		view, err := r.getProjectViewSafe(ctx, wsList)
		if err != nil {
			return errResp(http.StatusInternalServerError, err.Error())
		}
		return okResp(map[string]any{
			"ok":      true,
			"version": r.Version(),
			"demo":    false,
			"view":    view,
		})

	case "/api/events":
		since := getInt64(body, "since", 0)
		timeoutMs := int(getInt64(body, "timeoutMs", int64(r.cfg.PollDefaultTimeoutMs)))
		changed, ver := r.WaitForVersion(ctx, since, timeoutMs)

		// Critical performance fix: when nothing changed (timeout or abort),
		// return immediately without calling GetProjectView / GetMultiRootProjectView.
		if !changed {
			resp := map[string]any{
				"ok":      true,
				"changed": false,
				"version": ver,
				"demo":    demo && r.cfg.DemoController != nil,
			}
			if demo && r.cfg.DemoController != nil {
				scenarioID := requestedScenario
				if scenarioID == "" {
					scenarioID = r.cfg.DemoController.GetScenarioID()
				}
				resp["activeScenario"] = scenarioID
				resp["scenarios"] = r.cfg.DemoController.ListScenarios()
			}
			return okResp(resp)
		}

		if demo && r.cfg.DemoController != nil {
			scenarioID := requestedScenario
			if scenarioID == "" {
				scenarioID = r.cfg.DemoController.GetScenarioID()
			}
			view := r.cfg.DemoController.GetProjectView(scenarioID)
			view.EnsureNonNil()
			return okResp(map[string]any{
				"ok":             true,
				"changed":        true,
				"version":        ver,
				"demo":           true,
				"activeScenario": scenarioID,
				"scenarios":      r.cfg.DemoController.ListScenarios(),
				"view":           view,
			})
		}
		wsList := r.resolveWSList(body)
		view, err := r.getProjectViewSafe(ctx, wsList)
		if err != nil {
			return errResp(http.StatusInternalServerError, err.Error())
		}
		return okResp(map[string]any{
			"ok":      true,
			"changed": true,
			"version": ver,
			"demo":    false,
			"view":    view,
		})

	case "/api/service/action":
		action := getString(body, "action")
		itemID := getString(body, "itemId")
		mappedScope, isMappedScope := scopeServiceActionMap[action]
		repoIDs := extractRepoIDs(body)
		if demo && r.cfg.DemoController != nil {
			res := r.cfg.DemoController.PerformServiceAction(model.DemoServiceActionOptions{
				ItemID:     itemID,
				Action:     action,
				RepoID:     getString(body, "repoId"),
				RepoIDs:    repoIDs,
				ScenarioID: requestedScenario,
			})
			res.View.EnsureNonNil()
			status := http.StatusOK
			if !res.OK {
				status = http.StatusBadRequest
			}
			payload := map[string]any{
				"ok":             res.OK,
				"view":           res.View,
				"version":        r.Version(),
				"demo":           true,
				"activeScenario": r.cfg.DemoController.GetScenarioID(),
				"scenarios":      r.cfg.DemoController.ListScenarios(),
			}
			if res.Error != "" {
				payload["error"] = res.Error
			}
			if res.Message != "" {
				payload["message"] = res.Message
			}
			if isMappedScope {
				payload["skippedCount"] = res.SkippedCount
				payload["stoppedCount"] = res.StoppedCount
			}
			if res.StartedCount > 0 {
				payload["startedCount"] = res.StartedCount
			}
			return APIResponse{StatusCode: status, Body: payload}
		}

		wsList := r.resolveWSList(body)
		if len(wsList) == 0 {
			return errResp(http.StatusBadRequest, "workspacePath is required")
		}
		if r.cfg.ProcessManager == nil {
			return errResp(http.StatusInternalServerError, "process manager unavailable")
		}
		isMultiRoot := len(wsList) >= 2
		var result any
		var resultOK = true
		var skippedCount, stoppedCount int
		switch {
		case isMappedScope:
			respectAutoStart := true
			if b, ok := getBool(body, "respectAutoStart"); ok {
				respectAutoStart = b
			}
			scopeOpts := model.ControlScopeOptions{
				Action:           mappedScope,
				RepoIDs:          repoIDs,
				RespectAutoStart: &respectAutoStart,
				ForceReleasePort: getBoolDefault(body, "forceReleasePort", false),
			}
			var sr model.ScopeResult
			var err error
			if isMultiRoot {
				sr, err = r.cfg.ProcessManager.ControlMultiRootScope(ctx, wsList, scopeOpts)
			} else {
				sr, err = r.cfg.ProcessManager.ControlScope(ctx, wsList[0], scopeOpts)
			}
			if err != nil {
				return errResp(http.StatusInternalServerError, err.Error())
			}
			sr.EnsureNonNil()
			result = sr
			resultOK = sr.OK
			skippedCount = sr.SkippedCount
			stoppedCount = sr.StoppedCount

		case action == "start_all" || action == "stop_all":
			if isMultiRoot {
				sr, err := r.cfg.ProcessManager.ControlMultiRootScope(ctx, wsList, model.ControlScopeOptions{Action: action})
				if err != nil {
					return errResp(http.StatusInternalServerError, err.Error())
				}
				sr.EnsureNonNil()
				result = sr
				resultOK = sr.OK
			} else if action == "start_all" {
				svcs, err := r.cfg.ProcessManager.StartAllServices(ctx, wsList[0])
				if err != nil {
					return errResp(http.StatusInternalServerError, err.Error())
				}
				result = svcs
			} else {
				svcs, err := r.cfg.ProcessManager.StopAllServices(ctx, wsList[0])
				if err != nil {
					return errResp(http.StatusInternalServerError, err.Error())
				}
				result = svcs
			}

		case action == "start" || action == "release_and_start" || action == "stop" || action == "restart":
			targetWS := wsList[0]
			targetItemID := itemID
			if isMultiRoot {
				resolved := r.resolveMultiRootTarget(wsList, itemID, getString(body, "repoId"))
				if resolved == nil {
					return errResp(http.StatusNotFound, "Service not found: "+itemID)
				}
				targetWS = resolved.RootPath
				targetItemID = resolved.RawItemID
			}
			res, statusCode, err := r.executeTriggerItem(ctx, targetWS, targetItemID, action)
			if err != nil {
				return errResp(statusCode, err.Error())
			}
			result = res

		default:
			return errResp(http.StatusBadRequest, "Unsupported action: "+action)
		}

		r.BumpVersion()
		view, err := r.getProjectViewSafe(ctx, wsList)
		if err != nil {
			return errResp(http.StatusInternalServerError, err.Error())
		}
		payload := map[string]any{
			"ok":      resultOK,
			"result":  result,
			"version": r.Version(),
			"demo":    false,
			"view":    view,
		}
		if isMappedScope {
			payload["skippedCount"] = skippedCount
			payload["stoppedCount"] = stoppedCount
		}
		return okResp(payload)

	case "/api/ui-prefs/update":
		patch, err := extractUiPrefsPatch(body)
		if err != nil {
			return errResp(http.StatusBadRequest, err.Error())
		}
		if demo && r.cfg.DemoController != nil {
			view := r.cfg.DemoController.UpdateUiPrefs(patch, requestedScenario)
			view.EnsureNonNil()
			return okResp(map[string]any{
				"ok":             true,
				"version":        r.Version(),
				"demo":           true,
				"activeScenario": r.cfg.DemoController.GetScenarioID(),
				"scenarios":      r.cfg.DemoController.ListScenarios(),
				"uiPrefs":        view.UiPrefs,
				"view":           view,
			})
		}
		wsList := r.resolveWSList(body)
		if len(wsList) == 0 {
			return errResp(http.StatusBadRequest, "workspacePath is required")
		}
		if r.cfg.UiPrefsStore == nil {
			return errResp(http.StatusInternalServerError, "ui prefs store unavailable")
		}
		uiPrefs, err := r.updateUiPrefs(ctx, wsList, patch)
		if err != nil {
			return errResp(http.StatusInternalServerError, err.Error())
		}
		r.BumpVersion()
		view, err := r.getProjectViewSafe(ctx, wsList)
		if err != nil {
			return errResp(http.StatusInternalServerError, err.Error())
		}
		return okResp(map[string]any{
			"ok":      true,
			"version": r.Version(),
			"demo":    false,
			"uiPrefs": uiPrefs,
			"view":    view,
		})

	case "/api/item/update":
		kind := getString(body, "kind")
		if kind != "service" && kind != "delivery" {
			return errResp(http.StatusBadRequest, "kind must be service or delivery")
		}
		rawItem, ok := body["item"].(map[string]any)
		if !ok {
			return errResp(http.StatusBadRequest, "item must be an object")
		}
		itemID := getString(rawItem, "id")
		itemName := getString(rawItem, "name")
		itemCmd := getString(rawItem, "command")
		if itemID == "" || itemName == "" || itemCmd == "" {
			return errResp(http.StatusBadRequest, "item.id, item.name, and item.command must be non-empty strings")
		}
		cleaned := make(map[string]any, len(rawItem))
		for k, v := range rawItem {
			cleaned[k] = v
		}
		cleaned["id"] = itemID
		cleaned["name"] = itemName
		cleaned["command"] = itemCmd
		for _, field := range runtimeOnlyItemFields {
			delete(cleaned, field)
		}
		autoStartVal, hasAutoStart := getBool(body, "autoStart")
		shouldRestart := getBoolDefault(body, "restart", false)

		if demo && r.cfg.DemoController != nil {
			itemJSON, err := json.Marshal(cleaned)
			if err != nil {
				return errResp(http.StatusBadRequest, err.Error())
			}
			var autoStartPtr *bool
			if hasAutoStart {
				v := autoStartVal
				autoStartPtr = &v
			}
			res := r.cfg.DemoController.UpdateItem(model.DemoUpdateItemOptions{
				Kind:       kind,
				Item:       itemJSON,
				AutoStart:  autoStartPtr,
				Restart:    shouldRestart,
				ScenarioID: requestedScenario,
			})
			res.View.EnsureNonNil()
			status := http.StatusOK
			if !res.OK {
				status = http.StatusBadRequest
			}
			payload := map[string]any{
				"ok":             res.OK,
				"version":        r.Version(),
				"demo":           true,
				"activeScenario": r.cfg.DemoController.GetScenarioID(),
				"scenarios":      r.cfg.DemoController.ListScenarios(),
				"view":           res.View,
			}
			if res.Error != "" {
				payload["error"] = res.Error
			}
			return APIResponse{StatusCode: status, Body: payload}
		}

		wsList := r.resolveWSList(body)
		if len(wsList) == 0 {
			return errResp(http.StatusBadRequest, "workspacePath is required")
		}
		var project *model.Project
		var err error
		if len(wsList) >= 2 {
			resolved := r.resolveMultiRootTarget(wsList, itemID, getString(cleaned, "repo"))
			if resolved == nil {
				return errResp(http.StatusNotFound, "Item not found: "+itemID)
			}
			childItem := make(map[string]any, len(cleaned))
			for k, v := range cleaned {
				childItem[k] = v
			}
			childItem["id"] = resolved.RawItemID
			delete(childItem, "rawId")
			delete(childItem, "workspacePath")
			if resolved.Project == nil || resolved.Project.ConfigSource != "multi-repo-discovered" {
				delete(childItem, "repo")
			}
			project, err = r.upsertItem(resolved.RootPath, kind, childItem)
			if err != nil {
				return errResp(http.StatusBadRequest, err.Error())
			}
			if hasAutoStart && r.cfg.UiPrefsStore != nil && r.cfg.ProcessManager != nil {
				prefKey := MakeItemPrefKey(resolved.RepoID, resolved.RawItemID)
				multiView, mvErr := r.cfg.ProcessManager.GetMultiRootProjectView(ctx, wsList)
				if mvErr == nil {
					projPtr := &model.Project{
						WorkspacePath: multiView.WorkspacePath,
						DisplayName:   multiView.DisplayName,
						Repos:         multiView.Repos,
					}
					_, _ = r.cfg.UiPrefsStore.UpdatePrefsByProjectID(
						r.computeMultiRootID(wsList),
						model.UiPrefsPatch{SetAutoStart: map[string]bool{prefKey: autoStartVal}},
						projPtr,
					)
				}
			}
			if shouldRestart && kind == "service" && r.cfg.ProcessManager != nil {
				snap := r.cfg.ProcessManager.GetRuntimeSnapshot(resolved.RootPath, resolved.RawItemID)
				if snap != nil && (snap.Status == "running" || snap.Status == "starting") {
					_, _ = r.cfg.ProcessManager.RestartService(ctx, resolved.RootPath, resolved.RawItemID)
				}
			}
		} else {
			ws := wsList[0]
			project, err = r.upsertItem(ws, kind, cleaned)
			if err != nil {
				return errResp(http.StatusBadRequest, err.Error())
			}
			if hasAutoStart && r.cfg.UiPrefsStore != nil {
				repo := getString(cleaned, "repo")
				prefKey := MakeItemPrefKey(repo, itemID)
				_, _ = r.cfg.UiPrefsStore.UpdatePrefs(
					ws,
					model.UiPrefsPatch{SetAutoStart: map[string]bool{prefKey: autoStartVal}},
					project,
				)
			}
			if shouldRestart && kind == "service" && r.cfg.ProcessManager != nil {
				snap := r.cfg.ProcessManager.GetRuntimeSnapshot(ws, itemID)
				if snap != nil && (snap.Status == "running" || snap.Status == "starting") {
					_, _ = r.cfg.ProcessManager.RestartService(ctx, ws, itemID)
				}
			}
		}
		r.BumpVersion()
		view, err := r.getProjectViewSafe(ctx, wsList)
		if err != nil {
			return errResp(http.StatusInternalServerError, err.Error())
		}
		return okResp(map[string]any{
			"ok":      true,
			"version": r.Version(),
			"demo":    false,
			"project": project,
			"view":    view,
		})

	case "/api/delivery/action":
		action := getString(body, "action")
		itemID := getString(body, "itemId")
		postActionID := getString(body, "postActionId")
		if demo && r.cfg.DemoController != nil {
			res := r.cfg.DemoController.PerformDeliveryAction(model.DemoDeliveryActionOptions{
				ItemID:       itemID,
				Action:       action,
				PostActionID: postActionID,
				ScenarioID:   requestedScenario,
			})
			res.View.EnsureNonNil()
			status := http.StatusOK
			if !res.OK {
				status = http.StatusBadRequest
			}
			payload := map[string]any{
				"ok":             res.OK,
				"view":           res.View,
				"version":        r.Version(),
				"demo":           true,
				"activeScenario": r.cfg.DemoController.GetScenarioID(),
				"scenarios":      r.cfg.DemoController.ListScenarios(),
			}
			if res.Error != "" {
				payload["error"] = res.Error
			}
			if res.Message != "" {
				payload["message"] = res.Message
			}
			if res.PreviewURL != "" {
				payload["previewUrl"] = res.PreviewURL
			}
			return APIResponse{StatusCode: status, Body: payload}
		}

		wsList := r.resolveWSList(body)
		if len(wsList) == 0 || itemID == "" {
			return errResp(http.StatusBadRequest, "workspacePath and itemId are required")
		}
		if r.cfg.ProcessManager == nil {
			return errResp(http.StatusInternalServerError, "process manager unavailable")
		}
		targetWS := wsList[0]
		targetItemID := itemID
		if len(wsList) >= 2 {
			resolved := r.resolveMultiRootTarget(wsList, itemID, getString(body, "repoId"))
			if resolved == nil {
				return errResp(http.StatusNotFound, "Delivery not found: "+itemID)
			}
			targetWS = resolved.RootPath
			targetItemID = resolved.RawItemID
		}
		var result any
		resultOK := true
		var previewURL, message, errText string
		switch action {
		case "build":
			dv, err := r.cfg.ProcessManager.RunDelivery(ctx, targetWS, targetItemID)
			if err != nil {
				return errResp(http.StatusInternalServerError, err.Error())
			}
			dv.EnsureNonNil()
			result = dv
		case "reveal_in_finder", "open_file", "install_macos_app", "preview_static", "post_action":
			dr, err := r.cfg.ProcessManager.RunDeliveryAction(ctx, targetWS, targetItemID, model.DeliveryActionOptions{
				Kind:         action,
				PostActionID: postActionID,
			})
			if err != nil {
				return errResp(http.StatusInternalServerError, err.Error())
			}
			result = dr
			resultOK = dr.OK
			previewURL = dr.PreviewURL
			message = dr.Message
			errText = dr.Error
		default:
			return errResp(http.StatusBadRequest, "Unsupported action: "+action)
		}
		r.BumpVersion()
		view, err := r.getProjectViewSafe(ctx, wsList)
		if err != nil {
			return errResp(http.StatusInternalServerError, err.Error())
		}
		payload := map[string]any{
			"ok":      resultOK,
			"result":  result,
			"version": r.Version(),
			"demo":    false,
			"view":    view,
		}
		if previewURL != "" {
			payload["previewUrl"] = previewURL
		}
		if message != "" {
			payload["message"] = message
		}
		if errText != "" {
			payload["error"] = errText
		}
		return okResp(payload)

	case "/api/global/action":
		action := getString(body, "action")
		if demo && r.cfg.DemoController != nil {
			res := r.cfg.DemoController.PerformGlobalAction(model.DemoGlobalActionOptions{
				Action:              action,
				TargetWorkspacePath: getString(body, "targetWorkspacePath"),
				ServiceID:           getString(body, "serviceId"),
				ScenarioID:          requestedScenario,
			})
			res.View.EnsureNonNil()
			status := http.StatusOK
			if !res.OK {
				status = http.StatusBadRequest
			}
			payload := map[string]any{
				"ok":             res.OK,
				"view":           res.View,
				"version":        r.Version(),
				"demo":           true,
				"activeScenario": r.cfg.DemoController.GetScenarioID(),
				"scenarios":      r.cfg.DemoController.ListScenarios(),
			}
			if res.Error != "" {
				payload["error"] = res.Error
			}
			return APIResponse{StatusCode: status, Body: payload}
		}

		wsList := r.resolveWSList(body)
		if r.cfg.ProcessManager == nil {
			return errResp(http.StatusInternalServerError, "process manager unavailable")
		}
		switch action {
		case "stop_all":
			if _, err := r.cfg.ProcessManager.StopAllGlobal(ctx, wsList); err != nil {
				return errResp(http.StatusInternalServerError, err.Error())
			}
		case "stop_one":
			targetWS := getString(body, "targetWorkspacePath")
			serviceID := getString(body, "serviceId")
			if targetWS == "" || serviceID == "" {
				return errResp(http.StatusBadRequest, "targetWorkspacePath and serviceId are required")
			}
			if _, err := r.cfg.ProcessManager.StopService(ctx, r.normalizePath(targetWS), serviceID); err != nil {
				return errResp(http.StatusInternalServerError, err.Error())
			}
		default:
			return errResp(http.StatusBadRequest, "Unsupported action: "+action)
		}
		r.BumpVersion()
		view, err := r.getProjectViewSafe(ctx, wsList)
		if err != nil {
			return errResp(http.StatusInternalServerError, err.Error())
		}
		return okResp(map[string]any{
			"ok":      true,
			"version": r.Version(),
			"demo":    false,
			"view":    view,
		})

	case "/api/ai/handoff":
		mode := getString(body, "mode")
		kind := getString(body, "kind")
		if kind != "delivery" {
			kind = "service"
		}
		itemID := getString(body, "itemId")
		if demo && r.cfg.DemoController != nil {
			title, prompt := r.cfg.DemoController.BuildHandoff(model.DemoBuildHandoffOptions{
				Mode:       mode,
				Kind:       kind,
				ItemID:     itemID,
				ScenarioID: requestedScenario,
			})
			return okResp(map[string]any{
				"ok":         true,
				"dispatched": false,
				"demo":       true,
				"mode":       mode,
				"kind":       kind,
				"itemId":     itemID,
				"title":      title,
				"prompt":     prompt,
			})
		}
		wsList := r.resolveWSList(body)
		if len(wsList) == 0 {
			return errResp(http.StatusBadRequest, "workspacePath is required")
		}
		return r.runAIHandoff(ctx, HandoffRequest{
			WorkspacePath:       wsList[0],
			WorkspacePaths:      wsList,
			TargetWorkspacePath: getString(body, "targetWorkspacePath"),
			Mode:                mode,
			Kind:                kind,
			ItemID:              itemID,
			RepoID:              getString(body, "repoId"),
			ConversationID:      getString(body, "conversationId"),
		})

	default:
		return errResp(http.StatusNotFound, "API route not found: "+pathname)
	}
}

func (r *Runtime) executeTriggerItem(ctx context.Context, targetWS, targetItemID, action string) (any, int, error) {
	switch action {
	case "start":
		sv, err := r.cfg.ProcessManager.StartService(ctx, targetWS, targetItemID, model.StartServiceOptions{})
		if err != nil {
			return nil, http.StatusInternalServerError, err
		}
		return r.attachServiceTailIfNeeded(targetWS, targetItemID, sv), http.StatusOK, nil
	case "release_and_start":
		sv, err := r.cfg.ProcessManager.StartService(ctx, targetWS, targetItemID, model.StartServiceOptions{ForceReleasePort: true})
		if err != nil {
			return nil, http.StatusInternalServerError, err
		}
		return r.attachServiceTailIfNeeded(targetWS, targetItemID, sv), http.StatusOK, nil
	case "stop":
		sv, err := r.cfg.ProcessManager.StopService(ctx, targetWS, targetItemID)
		if err != nil {
			return nil, http.StatusInternalServerError, err
		}
		return sv, http.StatusOK, nil
	case "restart":
		sv, err := r.cfg.ProcessManager.RestartService(ctx, targetWS, targetItemID)
		if err != nil {
			return nil, http.StatusInternalServerError, err
		}
		return r.attachServiceTailIfNeeded(targetWS, targetItemID, sv), http.StatusOK, nil
	case "build":
		dv, err := r.cfg.ProcessManager.RunDelivery(ctx, targetWS, targetItemID)
		if err != nil {
			return nil, http.StatusInternalServerError, err
		}
		dv.EnsureNonNil()
		if dv.Status == "error" || dv.Status == "conflict" {
			dv.TailOutput = r.cfg.ProcessManager.GetTailLines(targetWS, targetItemID, 30)
		}
		return dv, http.StatusOK, nil
	default:
		return nil, http.StatusBadRequest, fmt.Errorf("Unsupported action: %s", action)
	}
}

func (r *Runtime) attachServiceTailIfNeeded(ws, itemID string, sv model.ServiceView) model.ServiceView {
	if sv.Status == "error" || sv.Status == "conflict" {
		sv.TailOutput = r.cfg.ProcessManager.GetTailLines(ws, itemID, 30)
	}
	return sv
}

func (r *Runtime) runAIHandoff(ctx context.Context, req HandoffRequest) APIResponse {
	if req.Kind != "delivery" {
		req.Kind = "service"
	}
	if r.cfg.HandoffFn != nil {
		data, err := r.cfg.HandoffFn(ctx, req)
		if err != nil {
			return errResp(http.StatusInternalServerError, err.Error())
		}
		if data == nil {
			data = map[string]any{"ok": true}
		}
		return okResp(data)
	}

	wsList := r.normalizePaths(req.WorkspacePaths, req.WorkspacePath)
	primaryWS := ""
	if len(wsList) > 0 {
		primaryWS = wsList[0]
	}
	focusedTarget := ""
	if req.TargetWorkspacePath != "" {
		focusedTarget = r.normalizePath(req.TargetWorkspacePath)
	}
	isMultiRoot := focusedTarget == "" && len(wsList) >= 2

	var prompt, title string
	switch req.Mode {
	case "register":
		if isMultiRoot {
			_, entries, _ := r.buildMultiRootEntries(wsList)
			displayName := strings.TrimSpace(r.env("ANTIGRAVITY_PROJECT_NAME"))
			if displayName == "" && len(entries) > 0 {
				displayName = fmt.Sprintf("%s +%d", entries[0].Name, len(entries)-1)
			}
			prompt = buildRegisterPrompt(model.BuildRegisterPromptOptions{
				WorkspacePath:  primaryWS,
				WorkspacePaths: wsList,
				DisplayName:    displayName,
				RootEntries:    entries,
			})
			title = "AI 注册 · " + displayName
		} else {
			targetWS := focusedTarget
			if targetWS == "" {
				targetWS = primaryWS
			}
			var proj *model.Project
			if r.cfg.RegistryStore != nil {
				proj = r.cfg.RegistryStore.GetProject(targetWS)
			}
			displayName := filepath.Base(targetWS)
			if proj != nil && proj.DisplayName != "" {
				displayName = proj.DisplayName
			}
			childRepos := r.buildAnnotatedChildGitRepos(targetWS, proj)
			if len(childRepos) < 2 {
				childRepos = nil
			}
			prompt = buildRegisterPrompt(model.BuildRegisterPromptOptions{
				WorkspacePath:      targetWS,
				DisplayName:        displayName,
				DiscoveredGitRepos: childRepos,
			})
			title = "AI 注册 · " + displayName
		}

	case "sync":
		if isMultiRoot {
			_, entries, _ := r.buildMultiRootEntries(wsList)
			var viewPtr *model.ProjectView
			displayName := ""
			if r.cfg.ProcessManager != nil {
				if mv, err := r.cfg.ProcessManager.GetMultiRootProjectView(ctx, wsList); err == nil {
					mv.EnsureNonNil()
					viewPtr = &mv
					displayName = mv.DisplayName
				}
			}
			if displayName == "" && len(entries) > 0 {
				displayName = fmt.Sprintf("%s +%d", entries[0].Name, len(entries)-1)
			}
			prompt = buildSyncPrompt(model.BuildSyncPromptOptions{
				WorkspacePath:  primaryWS,
				WorkspacePaths: wsList,
				DisplayName:    displayName,
				CurrentView:    viewPtr,
				RootEntries:    entries,
			})
			title = "AI 同步 · " + displayName
		} else {
			targetWS := focusedTarget
			if targetWS == "" {
				targetWS = primaryWS
			}
			var proj *model.Project
			if r.cfg.RegistryStore != nil {
				proj = r.cfg.RegistryStore.GetProject(targetWS)
			}
			displayName := filepath.Base(targetWS)
			if proj != nil && proj.DisplayName != "" {
				displayName = proj.DisplayName
			}
			childRepos := r.buildAnnotatedChildGitRepos(targetWS, proj)
			if len(childRepos) < 2 {
				childRepos = nil
			}
			prompt = buildSyncPrompt(model.BuildSyncPromptOptions{
				WorkspacePath:      targetWS,
				DisplayName:        displayName,
				CurrentProject:     proj,
				DiscoveredGitRepos: childRepos,
			})
			title = "AI 同步 · " + displayName
		}

	case "fix":
		if isMultiRoot {
			if target := r.resolveMultiRootTarget(wsList, req.ItemID, req.RepoID); target != nil {
				var snap *model.RuntimeSnapshot
				var tail string
				if r.cfg.ProcessManager != nil {
					snap = r.cfg.ProcessManager.GetRuntimeSnapshot(target.RootPath, target.RawItemID)
					tail = r.cfg.ProcessManager.GetTailOutput(target.RootPath, target.RawItemID)
				}
				itemName := target.RawItemID
				itemCmd := ""
				if target.Kind == "delivery" && target.Delivery != nil {
					itemName = target.Delivery.Name
					itemCmd = target.Delivery.Command
				} else if target.Service != nil {
					itemName = target.Service.Name
					itemCmd = target.Service.Command
				}
				prompt = buildFixPrompt(model.BuildFixPromptOptions{
					WorkspacePath: target.RootPath,
					Kind:          target.Kind,
					ItemID:        target.RawItemID,
					ItemName:      itemName,
					Command:       itemCmd,
					RuntimeState:  snap,
					TailOutput:    tail,
				})
				title = "AI 修复 · " + itemName
			}
		}
		if prompt == "" {
			targetWS := focusedTarget
			if targetWS == "" {
				targetWS = primaryWS
			}
			var proj *model.Project
			if r.cfg.RegistryStore != nil {
				proj = r.cfg.RegistryStore.GetProject(targetWS)
			}
			itemName := req.ItemID
			itemCmd := ""
			if proj != nil {
				if req.Kind == "delivery" {
					for _, d := range proj.Deliveries {
						if d.ID == req.ItemID {
							itemName = d.Name
							itemCmd = d.Command
							break
						}
					}
				} else {
					for _, s := range proj.Services {
						if s.ID == req.ItemID {
							itemName = s.Name
							itemCmd = s.Command
							break
						}
					}
				}
			}
			var snap *model.RuntimeSnapshot
			var tail string
			if r.cfg.ProcessManager != nil {
				snap = r.cfg.ProcessManager.GetRuntimeSnapshot(targetWS, req.ItemID)
				tail = r.cfg.ProcessManager.GetTailOutput(targetWS, req.ItemID)
			}
			prompt = buildFixPrompt(model.BuildFixPromptOptions{
				WorkspacePath: targetWS,
				Kind:          req.Kind,
				ItemID:        req.ItemID,
				ItemName:      itemName,
				Command:       itemCmd,
				RuntimeState:  snap,
				TailOutput:    tail,
			})
			title = "AI 修复 · " + itemName
		}

	default:
		return errResp(http.StatusBadRequest, "Unsupported handoff mode: "+req.Mode)
	}

	dispatched := r.dispatchAITask(ctx, model.DispatchAITaskOptions{
		Prompt:         prompt,
		Title:          title,
		ConversationID: req.ConversationID,
		ProjectID:      strings.TrimSpace(r.env("ANTIGRAVITY_PROJECT_ID")),
	})
	resp := map[string]any{
		"ok":          true,
		"demo":        false,
		"handoffMode": req.Mode,
		"kind":        req.Kind,
		"itemId":      req.ItemID,
		"dispatched":  dispatched.Dispatched,
		"mode":        dispatched.Mode,
		"prompt":      dispatched.Prompt,
		"title":       dispatched.Title,
	}
	if dispatched.ConversationID != "" {
		resp["conversationId"] = dispatched.ConversationID
	}
	return okResp(resp)
}

func (r *Runtime) upsertItem(ws, kind string, rawItem map[string]any) (*model.Project, error) {
	if r.cfg.RegistryStore == nil {
		return nil, errors.New("registry store unavailable")
	}
	b, err := json.Marshal(rawItem)
	if err != nil {
		return nil, err
	}
	switch kind {
	case "service":
		var spec model.ServiceSpec
		if err := json.Unmarshal(b, &spec); err != nil {
			return nil, err
		}
		return r.cfg.RegistryStore.UpsertService(ws, spec)
	case "delivery":
		var spec model.DeliverySpec
		if err := json.Unmarshal(b, &spec); err != nil {
			return nil, err
		}
		return r.cfg.RegistryStore.UpsertDelivery(ws, spec)
	default:
		return nil, fmt.Errorf("invalid kind: %s", kind)
	}
}

func (r *Runtime) updateUiPrefs(ctx context.Context, wsList []string, patch model.UiPrefsPatch) (model.UiPrefs, error) {
	if len(wsList) >= 2 {
		var projPtr *model.Project
		if r.cfg.ProcessManager != nil {
			if mv, err := r.cfg.ProcessManager.GetMultiRootProjectView(ctx, wsList); err == nil {
				projPtr = &model.Project{
					WorkspacePath: mv.WorkspacePath,
					DisplayName:   mv.DisplayName,
					Repos:         mv.Repos,
				}
			}
		}
		return r.cfg.UiPrefsStore.UpdatePrefsByProjectID(r.computeMultiRootID(wsList), patch, projPtr)
	}
	var proj *model.Project
	if r.cfg.RegistryStore != nil {
		proj = r.cfg.RegistryStore.GetProject(wsList[0])
	}
	return r.cfg.UiPrefsStore.UpdatePrefs(wsList[0], patch, proj)
}

func (r *Runtime) getProjectViewSafe(ctx context.Context, wsList []string) (model.ProjectView, error) {
	norm := r.normalizePaths(wsList, "")
	if len(norm) == 0 {
		return model.NewEmptyProjectView("", "AGY Runner"), nil
	}
	if r.cfg.ProcessManager == nil {
		name := filepath.Base(norm[0])
		if name == "" {
			name = "AGY Runner"
		}
		return model.NewEmptyProjectView(norm[0], name), nil
	}
	var view model.ProjectView
	var err error
	if len(norm) >= 2 {
		view, err = r.cfg.ProcessManager.GetMultiRootProjectView(ctx, norm)
	} else {
		view, err = r.cfg.ProcessManager.GetProjectView(ctx, norm[0])
	}
	if err != nil {
		return view, err
	}
	view.EnsureNonNil()
	return view, nil
}

func (r *Runtime) buildMultiRootEntries(wsList []string) ([]string, []model.MultiRootEntry, map[string]int) {
	if r.cfg.BuildMultiRootEntriesFn != nil {
		return r.cfg.BuildMultiRootEntriesFn(wsList)
	}
	if r.cfg.ProcessManager != nil {
		return r.cfg.ProcessManager.BuildMultiRootEntries(wsList)
	}
	return wsList, nil, nil
}

func (r *Runtime) resolveMultiRootTarget(wsList []string, itemID, repoIDHint string) *model.MultiRootTarget {
	if r.cfg.ResolveMultiRootTargetFn != nil {
		return r.cfg.ResolveMultiRootTargetFn(wsList, itemID, repoIDHint)
	}
	if r.cfg.ProcessManager != nil {
		return r.cfg.ProcessManager.ResolveMultiRootTarget(wsList, itemID, repoIDHint)
	}
	return nil
}

func (r *Runtime) buildAnnotatedChildGitRepos(rootWs string, rootProj *model.Project) []model.ChildGitRepo {
	if r.cfg.DiscoverChildGitReposFn == nil {
		return nil
	}
	children := r.cfg.DiscoverChildGitReposFn(rootWs)
	if len(children) == 0 {
		return nil
	}
	rootRepoIDs := make(map[string]struct{})
	if rootProj != nil {
		for _, repo := range rootProj.Repos {
			rootRepoIDs[repo.ID] = struct{}{}
		}
	}
	out := make([]model.ChildGitRepo, len(children))
	for i, c := range children {
		_, hasID := rootRepoIDs[c.ID]
		registered := (rootProj != nil && rootProj.ConfigSource == "workspace" && hasID)
		if !registered && r.cfg.RegistryStore != nil && c.WorkspacePath != "" {
			if r.cfg.RegistryStore.GetProject(c.WorkspacePath) != nil {
				registered = true
			}
		}
		c.Registered = registered
		out[i] = c
	}
	return out
}

func (r *Runtime) isDemoRequest(body map[string]any, dctx DispatchContext) bool {
	if r.cfg.DefaultDemo {
		return true
	}
	if b, ok := getBool(body, "demo"); ok && b {
		return true
	}
	return dctx.QueryDemo
}

func (r *Runtime) resolveWS(raw string) string {
	if strings.TrimSpace(raw) != "" {
		return r.normalizePath(raw)
	}
	return r.defaultWS
}

func (r *Runtime) resolveWSList(body map[string]any) []string {
	var paths []string
	if rawArr, ok := body["workspacePaths"].([]any); ok {
		for _, v := range rawArr {
			if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
				paths = append(paths, s)
			}
		}
	}
	single := getString(body, "workspacePath")
	norm := r.normalizePaths(paths, single)
	if len(norm) > 0 {
		return norm
	}
	if r.defaultWS != "" {
		return []string{r.defaultWS}
	}
	return nil
}

func (r *Runtime) normalizePath(raw string) string {
	if r.cfg.NormalizePathFn != nil {
		return r.cfg.NormalizePathFn(raw)
	}
	return defaultNormalizePath(raw)
}

func (r *Runtime) normalizePaths(paths []string, single string) []string {
	if r.cfg.NormalizePathsFn != nil {
		return r.cfg.NormalizePathsFn(paths, single)
	}
	return defaultNormalizePaths(paths, single)
}

func (r *Runtime) computeMultiRootID(paths []string) string {
	if r.cfg.ComputeMultiRootIDFn != nil {
		return r.cfg.ComputeMultiRootIDFn(paths)
	}
	return defaultComputeMultiRootID(paths)
}

func (r *Runtime) env(key string) string {
	if r.cfg.Env != nil {
		if v, ok := r.cfg.Env[key]; ok {
			return v
		}
		return ""
	}
	return os.Getenv(key)
}

func (r *Runtime) environSlice() []string {
	if r.cfg.Env == nil {
		return os.Environ()
	}
	out := make([]string, 0, len(r.cfg.Env))
	for k, v := range r.cfg.Env {
		out = append(out, k+"="+v)
	}
	return out
}

func setEnvVar(env []string, key, val string) []string {
	prefix := key + "="
	for i, entry := range env {
		if strings.HasPrefix(entry, prefix) {
			env[i] = prefix + val
			return env
		}
	}
	return append(env, prefix+val)
}

func safeCompareBearer(headerValue, expectedToken string) bool {
	if !strings.HasPrefix(headerValue, "Bearer ") || expectedToken == "" {
		return false
	}
	actual := strings.TrimSpace(strings.TrimPrefix(headerValue, "Bearer "))
	if len(actual) != len(expectedToken) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(actual), []byte(expectedToken)) == 1
}

func readJSONBody(req *http.Request, maxBytes int64) (map[string]any, int, error) {
	defer req.Body.Close()
	limited := io.LimitReader(req.Body, maxBytes+1)
	raw, err := io.ReadAll(limited)
	if err != nil {
		return nil, http.StatusBadRequest, errors.New("Failed to read request body.")
	}
	if int64(len(raw)) > maxBytes {
		return nil, http.StatusRequestEntityTooLarge, fmt.Errorf("Request body exceeds %d bytes limit.", maxBytes)
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return map[string]any{}, http.StatusOK, nil
	}
	var parsed map[string]any
	if err := json.Unmarshal(trimmed, &parsed); err != nil || parsed == nil {
		return nil, http.StatusBadRequest, errors.New("Request body must be valid UTF-8 JSON.")
	}
	return parsed, http.StatusOK, nil
}

func writeJSON(w http.ResponseWriter, statusCode int, payload any) {
	data, err := json.Marshal(payload)
	if err != nil {
		statusCode = http.StatusInternalServerError
		data = []byte(`{"ok":false,"error":"json marshal error"}`)
	}
	h := w.Header()
	h.Set("Content-Type", "application/json; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(statusCode)
	_, _ = w.Write(data)
}

func okResp(body map[string]any) APIResponse {
	return APIResponse{StatusCode: http.StatusOK, Body: body}
}

func errResp(status int, message string) APIResponse {
	return APIResponse{StatusCode: status, Body: map[string]any{"ok": false, "error": message}}
}

func getString(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	v, ok := m[key]
	if !ok || v == nil {
		return ""
	}
	s, ok := v.(string)
	if !ok {
		return ""
	}
	return strings.TrimSpace(s)
}

func getBool(m map[string]any, key string) (bool, bool) {
	if m == nil {
		return false, false
	}
	v, ok := m[key]
	if !ok || v == nil {
		return false, false
	}
	b, ok := v.(bool)
	return b, ok
}

func getBoolDefault(m map[string]any, key string, def bool) bool {
	if b, ok := getBool(m, key); ok {
		return b
	}
	return def
}

func getInt64(m map[string]any, key string, def int64) int64 {
	if m == nil {
		return def
	}
	v, ok := m[key]
	if !ok || v == nil {
		return def
	}
	switch n := v.(type) {
	case float64:
		return int64(n)
	case int64:
		return n
	case int:
		return int64(n)
	case json.Number:
		if i, err := n.Int64(); err == nil {
			return i
		}
	}
	return def
}

func extractRepoIDs(body map[string]any) []string {
	if rawArr, ok := body["repoIds"].([]any); ok {
		out := make([]string, 0, len(rawArr))
		for _, v := range rawArr {
			if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
				out = append(out, strings.TrimSpace(s))
			}
		}
		return out
	}
	if single := getString(body, "repoId"); single != "" {
		return []string{single}
	}
	return nil
}

func extractUiPrefsPatch(body map[string]any) (model.UiPrefsPatch, error) {
	var patch model.UiPrefsPatch
	var src map[string]any
	if p, ok := body["patch"].(map[string]any); ok {
		src = p
	} else {
		src = make(map[string]any, len(body))
		for k, v := range body {
			switch k {
			case "workspacePath", "workspacePaths", "demo", "scenario", "patch":
				continue
			default:
				src[k] = v
			}
		}
	}
	b, err := json.Marshal(src)
	if err != nil {
		return patch, err
	}
	if err := json.Unmarshal(b, &patch); err != nil {
		return patch, err
	}
	return patch, nil
}

func decodeField(m map[string]any, key string, dst any) error {
	v, ok := m[key]
	if !ok || v == nil {
		return nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, dst)
}
