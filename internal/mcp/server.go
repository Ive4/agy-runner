package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"agy-runner/internal/model"
)

const (
	defaultProtocolVersion = "2024-11-05"
	serverName             = "agy-runner"
	serverVersion          = "0.2.0"
)

var (
	validTriggerActions = map[string]struct{}{
		"start":             {},
		"stop":              {},
		"restart":           {},
		"build":             {},
		"release_and_start": {},
	}
	validScopeActions = map[string]struct{}{
		"start_visible":   {},
		"stop_visible":    {},
		"start_repos":     {},
		"stop_repos":      {},
		"restart_repos":   {},
		"stop_all_global": {},
	}
	stopOnlyScopeActions = map[string]struct{}{
		"stop_visible":    {},
		"stop_repos":      {},
		"stop_all_global": {},
	}
)

// Config configures the MCP server.
type Config struct {
	DataDir               string
	RegistryStore         model.RegistryStore
	UiPrefsStore          model.UiPrefsStore
	ProcessManagerFactory func(registryStore model.RegistryStore, dataDir string, uiPrefsStore model.UiPrefsStore) model.ProcessManager
	HTTPClient            *http.Client
}

// Server handles MCP JSON-RPC 2.0 requests against the running daemon or offline stores.
type Server struct {
	cfg Config
}

// NewServer creates a new MCP Server.
func NewServer(cfg Config) *Server {
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = &http.Client{}
	}
	return &Server{cfg: cfg}
}

func (s *Server) dataDir() string {
	if strings.TrimSpace(s.cfg.DataDir) != "" {
		return s.cfg.DataDir
	}
	if s.cfg.RegistryStore != nil {
		return s.cfg.RegistryStore.DataDir()
	}
	if s.cfg.UiPrefsStore != nil {
		return s.cfg.UiPrefsStore.DataDir()
	}
	return ""
}

// HandleMessage processes a single decoded JSON-RPC 2.0 message.
// Notifications (no id field) return nil.
func (s *Server) HandleMessage(ctx context.Context, msg map[string]any) map[string]any {
	if msg == nil {
		return makeJSONRPCError(nil, -32600, "Invalid Request")
	}
	id, hasID := msg["id"]
	method, _ := msg["method"].(string)
	if strings.TrimSpace(method) == "" {
		if !hasID {
			return nil
		}
		return makeJSONRPCError(id, -32600, "Invalid Request: missing method")
	}
	if !hasID {
		return nil
	}

	params, _ := msg["params"].(map[string]any)
	switch method {
	case "initialize":
		protoVer := defaultProtocolVersion
		if v, ok := params["protocolVersion"].(string); ok && strings.TrimSpace(v) != "" {
			protoVer = strings.TrimSpace(v)
		}
		return makeJSONRPCResult(id, map[string]any{
			"protocolVersion": protoVer,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": serverName, "version": serverVersion},
		})

	case "ping":
		return makeJSONRPCResult(id, map[string]any{})

	case "tools/list":
		return makeJSONRPCResult(id, map[string]any{"tools": MCPTools})

	case "tools/call":
		toolName, _ := params["name"].(string)
		toolName = strings.TrimSpace(toolName)
		if toolName == "" {
			return makeJSONRPCError(id, -32602, "Invalid params: missing tool name")
		}
		toolArgs, _ := params["arguments"].(map[string]any)
		payload, err := s.HandleToolCall(ctx, toolName, toolArgs)
		if err != nil {
			return makeJSONRPCResult(id, formatToolResult(map[string]any{
				"ok":    false,
				"error": err.Error(),
			}, true))
		}
		isErr := false
		if okVal, ok := payload["ok"].(bool); ok && !okVal {
			isErr = true
		}
		return makeJSONRPCResult(id, formatToolResult(payload, isErr))

	default:
		return makeJSONRPCError(id, -32601, "Method not found: "+method)
	}
}

// HandleToolCall executes one of the 8 AGY Runner MCP tools.
func (s *Server) HandleToolCall(ctx context.Context, name string, args map[string]any) (map[string]any, error) {
	if args == nil {
		args = map[string]any{}
	}
	if ctx == nil {
		ctx = context.Background()
	}

	switch name {
	case "runner_get_project":
		ws, err := requireString(args, "workspacePath")
		if err != nil {
			return nil, err
		}
		dr := s.callDaemon(ctx, "get-project", map[string]any{"workspacePath": ws}, 4*time.Second)
		if dr.available {
			if okVal, exists := dr.data["ok"].(bool); exists && !okVal {
				return map[string]any{"ok": false, "error": strOr(dr.data, "error", "Daemon error"), "daemonOnline": true}, nil
			}
			return map[string]any{"ok": true, "view": dr.data["view"], "daemonOnline": true}, nil
		}
		var proj *model.Project
		if s.cfg.RegistryStore != nil {
			proj = s.cfg.RegistryStore.GetProject(ws)
		}
		return map[string]any{
			"ok":           true,
			"view":         s.buildOfflineView(proj, ws),
			"daemonOnline": false,
		}, nil

	case "runner_register_project":
		ws, err := requireString(args, "workspacePath")
		if err != nil {
			return nil, err
		}
		payload := map[string]any{"workspacePath": ws}
		for _, k := range []string{"displayName", "repos", "services", "deliveries"} {
			if v, ok := args[k]; ok {
				payload[k] = v
			}
		}
		dr := s.callDaemon(ctx, "register-project", payload, 5*time.Second)
		if dr.available {
			if okVal, exists := dr.data["ok"].(bool); exists && !okVal {
				return map[string]any{"ok": false, "error": strOr(dr.data, "error", "Daemon error"), "daemonOnline": true}, nil
			}
			return map[string]any{
				"ok":           true,
				"project":      dr.data["project"],
				"view":         dr.data["view"],
				"daemonOnline": true,
			}, nil
		}
		if s.cfg.RegistryStore == nil {
			return nil, errors.New("registry store unavailable")
		}
		var repos []model.RepoSpec
		var services []model.ServiceSpec
		var deliveries []model.DeliverySpec
		if err := decodeField(args, "repos", &repos); err != nil {
			return nil, err
		}
		if err := decodeField(args, "services", &services); err != nil {
			return nil, err
		}
		if err := decodeField(args, "deliveries", &deliveries); err != nil {
			return nil, err
		}
		proj, err := s.cfg.RegistryStore.RegisterProject(ws, strOr(args, "displayName", ""), repos, services, deliveries)
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"ok":           true,
			"project":      proj,
			"view":         s.buildOfflineView(proj, ws),
			"daemonOnline": false,
		}, nil

	case "runner_upsert_item":
		ws, err := requireString(args, "workspacePath")
		if err != nil {
			return nil, err
		}
		kind, err := requireString(args, "kind")
		if err != nil {
			return nil, err
		}
		if kind != "service" && kind != "delivery" {
			return nil, fmt.Errorf("Invalid kind: %s. Expected 'service' or 'delivery'.", kind)
		}
		rawItem, ok := args["item"].(map[string]any)
		if !ok {
			return nil, errors.New("Missing required argument: item (must be an object)")
		}
		payload := map[string]any{"workspacePath": ws, "kind": kind, "item": rawItem}
		dr := s.callDaemon(ctx, "upsert-item", payload, 5*time.Second)
		if dr.available {
			if okVal, exists := dr.data["ok"].(bool); exists && !okVal {
				return map[string]any{"ok": false, "error": strOr(dr.data, "error", "Daemon error"), "daemonOnline": true}, nil
			}
			return map[string]any{
				"ok":           true,
				"project":      dr.data["project"],
				"view":         dr.data["view"],
				"daemonOnline": true,
			}, nil
		}
		if s.cfg.RegistryStore == nil {
			return nil, errors.New("registry store unavailable")
		}
		var proj *model.Project
		itemBytes, err := json.Marshal(rawItem)
		if err != nil {
			return nil, err
		}
		if kind == "service" {
			var spec model.ServiceSpec
			if err := json.Unmarshal(itemBytes, &spec); err != nil {
				return nil, err
			}
			proj, err = s.cfg.RegistryStore.UpsertService(ws, spec)
		} else {
			var spec model.DeliverySpec
			if err := json.Unmarshal(itemBytes, &spec); err != nil {
				return nil, err
			}
			proj, err = s.cfg.RegistryStore.UpsertDelivery(ws, spec)
		}
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"ok":           true,
			"project":      proj,
			"view":         s.buildOfflineView(proj, ws),
			"daemonOnline": false,
		}, nil

	case "runner_remove_item":
		ws, err := requireString(args, "workspacePath")
		if err != nil {
			return nil, err
		}
		itemID, err := requireString(args, "itemId")
		if err != nil {
			return nil, err
		}
		payload := map[string]any{"workspacePath": ws, "itemId": itemID}
		dr := s.callDaemon(ctx, "remove-item", payload, 5*time.Second)
		if dr.available {
			if okVal, exists := dr.data["ok"].(bool); exists && !okVal {
				return map[string]any{"ok": false, "error": strOr(dr.data, "error", "Daemon error"), "daemonOnline": true}, nil
			}
			return map[string]any{
				"ok":           true,
				"project":      dr.data["project"],
				"view":         dr.data["view"],
				"daemonOnline": true,
			}, nil
		}
		if s.cfg.RegistryStore == nil {
			return nil, errors.New("registry store unavailable")
		}
		proj, err := s.cfg.RegistryStore.RemoveItem(ws, itemID)
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"ok":           true,
			"project":      proj,
			"view":         s.buildOfflineView(proj, ws),
			"daemonOnline": false,
		}, nil

	case "runner_trigger_item":
		ws, err := requireString(args, "workspacePath")
		if err != nil {
			return nil, err
		}
		itemID, err := requireString(args, "itemId")
		if err != nil {
			return nil, err
		}
		action, err := requireString(args, "action")
		if err != nil {
			return nil, err
		}
		if _, ok := validTriggerActions[action]; !ok {
			return nil, fmt.Errorf("Invalid action: %s", action)
		}
		timeout := 40 * time.Second
		if action == "build" {
			timeout = 120 * time.Second
		}
		dr := s.callDaemon(ctx, "trigger-item", map[string]any{"workspacePath": ws, "itemId": itemID, "action": action}, timeout)
		if dr.available {
			if okVal, exists := dr.data["ok"].(bool); exists && !okVal {
				return map[string]any{
					"ok":           false,
					"error":        strOr(dr.data, "error", "Daemon error"),
					"result":       dr.data["result"],
					"view":         dr.data["view"],
					"daemonOnline": true,
				}, nil
			}
			return map[string]any{
				"ok":           true,
				"result":       dr.data["result"],
				"view":         dr.data["view"],
				"daemonOnline": true,
			}, nil
		}

		if s.cfg.ProcessManagerFactory == nil {
			return nil, errors.New("daemon offline and no process manager factory configured")
		}
		pm := s.cfg.ProcessManagerFactory(s.cfg.RegistryStore, s.dataDir(), s.cfg.UiPrefsStore)
		shouldDispose := action == "build" || action == "stop"
		var result any
		var note string
		var execErr error
		switch action {
		case "build":
			var dv model.DeliveryView
			dv, execErr = pm.RunDelivery(ctx, ws, itemID)
			if execErr == nil {
				dv.EnsureNonNil()
				if dv.Status == "error" || dv.Status == "conflict" {
					dv.TailOutput = pm.GetTailLines(ws, itemID, 30)
				}
				result = dv
			}
		case "stop":
			var sv model.ServiceView
			sv, execErr = pm.StopService(ctx, ws, itemID)
			if execErr == nil {
				result = sv
			}
		case "restart":
			var sv model.ServiceView
			sv, execErr = pm.RestartService(ctx, ws, itemID)
			if execErr == nil {
				if sv.Status == "error" || sv.Status == "conflict" {
					sv.TailOutput = pm.GetTailLines(ws, itemID, 30)
				}
				result = sv
			}
			note = "Sidecar daemon offline; detached service left running without calling dispose()."
		case "release_and_start":
			var sv model.ServiceView
			sv, execErr = pm.StartService(ctx, ws, itemID, model.StartServiceOptions{ForceReleasePort: true})
			if execErr == nil {
				if sv.Status == "error" || sv.Status == "conflict" {
					sv.TailOutput = pm.GetTailLines(ws, itemID, 30)
				}
				result = sv
			}
			note = "Sidecar daemon offline; detached service left running without calling dispose()."
		default: // "start"
			var sv model.ServiceView
			sv, execErr = pm.StartService(ctx, ws, itemID, model.StartServiceOptions{})
			if execErr == nil {
				if sv.Status == "error" || sv.Status == "conflict" {
					sv.TailOutput = pm.GetTailLines(ws, itemID, 30)
				}
				result = sv
			}
			note = "Sidecar daemon offline; detached service left running without calling dispose()."
		}
		if execErr != nil {
			if shouldDispose {
				_ = pm.Dispose(ctx)
			}
			return nil, execErr
		}
		view, _ := pm.GetProjectView(ctx, ws)
		view.EnsureNonNil()
		// Never call Dispose() on start/restart/release_and_start when offline.
		if shouldDispose {
			_ = pm.Dispose(ctx)
		}
		resp := map[string]any{
			"ok":           true,
			"result":       result,
			"view":         view,
			"daemonOnline": false,
		}
		if note != "" {
			resp["note"] = note
		}
		return resp, nil

	case "runner_list_running":
		payload := map[string]any{}
		if ex := strOr(args, "excludeWorkspacePath", ""); ex != "" {
			payload["excludeWorkspacePath"] = ex
		}
		dr := s.callDaemon(ctx, "list-running", payload, 4*time.Second)
		if dr.available {
			if okVal, exists := dr.data["ok"].(bool); exists && !okVal {
				return map[string]any{"ok": false, "error": strOr(dr.data, "error", "Daemon error"), "daemonOnline": true}, nil
			}
			running := dr.data["running"]
			if running == nil {
				running = []model.RunningService{}
			}
			return map[string]any{"ok": true, "running": running, "daemonOnline": true}, nil
		}
		return map[string]any{
			"ok":           true,
			"running":      []model.RunningService{},
			"daemonOnline": false,
			"note":         "Sidecar daemon offline; no managed background services are tracked.",
		}, nil

	case "runner_control_scope":
		ws, err := requireString(args, "workspacePath")
		if err != nil {
			return nil, err
		}
		action, err := requireString(args, "action")
		if err != nil {
			return nil, err
		}
		if _, ok := validScopeActions[action]; !ok {
			return nil, fmt.Errorf("Invalid action: %s", action)
		}
		payload := map[string]any{"workspacePath": ws, "action": action}
		if v, ok := args["repoIds"]; ok {
			payload["repoIds"] = v
		}
		respectAutoStart := true
		if b, ok := args["respectAutoStart"].(bool); ok {
			respectAutoStart = b
			payload["respectAutoStart"] = b
		}
		forceRelease := false
		if b, ok := args["forceReleasePort"].(bool); ok {
			forceRelease = b
			payload["forceReleasePort"] = b
		}
		dr := s.callDaemon(ctx, "control-scope", payload, 60*time.Second)
		if dr.available {
			if okVal, exists := dr.data["ok"].(bool); exists && !okVal {
				return map[string]any{
					"ok":           false,
					"error":        strOr(dr.data, "error", "Daemon error"),
					"result":       dr.data["result"],
					"view":         dr.data["view"],
					"daemonOnline": true,
				}, nil
			}
			resOK := true
			if resMap, ok := dr.data["result"].(map[string]any); ok {
				if b, hasOK := resMap["ok"].(bool); hasOK && !b {
					resOK = false
				}
			}
			return map[string]any{
				"ok":           resOK,
				"result":       dr.data["result"],
				"view":         dr.data["view"],
				"daemonOnline": true,
			}, nil
		}

		if s.cfg.ProcessManagerFactory == nil {
			return nil, errors.New("daemon offline and no process manager factory configured")
		}
		var repoIDs []string
		_ = decodeField(args, "repoIds", &repoIDs)
		pm := s.cfg.ProcessManagerFactory(s.cfg.RegistryStore, s.dataDir(), s.cfg.UiPrefsStore)
		_, isStopOnly := stopOnlyScopeActions[action]
		sr, err := pm.ControlScope(ctx, ws, model.ControlScopeOptions{
			Action:           action,
			RepoIDs:          repoIDs,
			RespectAutoStart: &respectAutoStart,
			ForceReleasePort: forceRelease,
		})
		if err != nil {
			if isStopOnly {
				_ = pm.Dispose(ctx)
			}
			return nil, err
		}
		sr.EnsureNonNil()
		view, _ := pm.GetProjectView(ctx, ws)
		view.EnsureNonNil()
		// Never call Dispose() on start_visible/start_repos/restart_repos when offline.
		if isStopOnly {
			_ = pm.Dispose(ctx)
		}
		resp := map[string]any{
			"ok":           sr.OK,
			"result":       sr,
			"view":         view,
			"daemonOnline": false,
		}
		if !isStopOnly {
			resp["note"] = "Sidecar daemon offline; detached services left running without calling dispose()."
		}
		return resp, nil

	case "runner_set_view":
		ws, err := requireString(args, "workspacePath")
		if err != nil {
			return nil, err
		}
		patchMap := map[string]any{}
		for _, k := range []string{"onlyRepos", "showRepos", "hideRepos", "collapseRepos", "expandRepos", "setAutoStart", "reset"} {
			if v, ok := args[k]; ok {
				patchMap[k] = v
			}
		}
		dr := s.callDaemon(ctx, "set-view", map[string]any{"workspacePath": ws, "patch": patchMap}, 4*time.Second)
		if dr.available {
			if okVal, exists := dr.data["ok"].(bool); exists && !okVal {
				return map[string]any{
					"ok":           false,
					"error":        strOr(dr.data, "error", "Daemon error"),
					"uiPrefs":      dr.data["uiPrefs"],
					"view":         dr.data["view"],
					"daemonOnline": true,
				}, nil
			}
			return map[string]any{
				"ok":           true,
				"uiPrefs":      dr.data["uiPrefs"],
				"view":         dr.data["view"],
				"daemonOnline": true,
			}, nil
		}
		if s.cfg.UiPrefsStore == nil {
			return nil, errors.New("ui prefs store unavailable")
		}
		var proj *model.Project
		if s.cfg.RegistryStore != nil {
			proj = s.cfg.RegistryStore.GetProject(ws)
		}
		var patch model.UiPrefsPatch
		b, err := json.Marshal(patchMap)
		if err != nil {
			return nil, err
		}
		if err := json.Unmarshal(b, &patch); err != nil {
			return nil, err
		}
		uiPrefs, err := s.cfg.UiPrefsStore.UpdatePrefs(ws, patch, proj)
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"ok":           true,
			"uiPrefs":      uiPrefs,
			"view":         s.buildOfflineView(proj, ws),
			"daemonOnline": false,
		}, nil

	default:
		return nil, fmt.Errorf("Unknown tool: %s", name)
	}
}

// RunStdio serves MCP JSON-RPC 2.0 over in/out, automatically preserving Content-Length or NDJSON framing per message.
func (s *Server) RunStdio(ctx context.Context, in io.Reader, out io.Writer) error {
	if ctx == nil {
		ctx = context.Background()
	}
	var writeMu sync.Mutex
	var wg sync.WaitGroup

	writeFrame := func(payload map[string]any, framing Framing) {
		if payload == nil {
			return
		}
		encoded, err := EncodeMessage(payload, framing)
		if err != nil {
			return
		}
		writeMu.Lock()
		_, _ = out.Write(encoded)
		writeMu.Unlock()
	}

	parser := NewFrameParser(func(raw []byte, framing Framing) {
		var parsed map[string]any
		if err := json.Unmarshal(raw, &parsed); err != nil {
			writeFrame(makeJSONRPCError(nil, -32700, "Parse error"), framing)
			return
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			resp := s.HandleMessage(ctx, parsed)
			writeFrame(resp, framing)
		}()
	})

	buf := make([]byte, 32*1024)
	for {
		n, err := in.Read(buf)
		if n > 0 {
			parser.Push(buf[:n])
		}
		if err != nil {
			wg.Wait()
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
	}
}

func (s *Server) buildOfflineView(project *model.Project, workspacePath string) model.ProjectView {
	uiPrefs := model.NewEmptyUiPrefs()
	if s.cfg.UiPrefsStore != nil {
		uiPrefs = s.cfg.UiPrefsStore.GetPrefs(workspacePath, project)
		uiPrefs.EnsureNonNil()
	}
	if project == nil {
		name := filepath.Base(workspacePath)
		if name == "" || name == "." {
			name = "project"
		}
		v := model.NewEmptyProjectView(workspacePath, name)
		v.UiPrefs = uiPrefs
		return v
	}
	ws := project.WorkspacePath
	if ws == "" {
		ws = workspacePath
	}
	name := project.DisplayName
	if name == "" {
		name = filepath.Base(ws)
	}
	if name == "" || name == "." {
		name = "project"
	}
	v := model.ProjectView{
		Registered:    true,
		WorkspacePath: ws,
		DisplayName:   name,
		GitBranch:     project.GitBranch,
		IsWorktree:    project.IsWorktree,
		InheritedFrom: project.InheritedFrom,
		InheritedName: project.InheritedName,
		Repos:         project.Repos,
		UiPrefs:       uiPrefs,
		Services:      make([]model.ServiceView, 0, len(project.Services)),
		Deliveries:    make([]model.DeliveryView, 0, len(project.Deliveries)),
		OtherRunning:  []model.RunningService{},
	}
	for _, svc := range project.Services {
		autoStart := true
		if svc.AutoStart != nil {
			autoStart = *svc.AutoStart
		}
		v.Services = append(v.Services, model.ServiceView{
			ID:           svc.ID,
			Name:         svc.Name,
			Command:      svc.Command,
			Cwd:          strPtrOrNil(svc.Cwd),
			Protocol:     strPtrOrNil(svc.Protocol),
			StopCommand:  strPtrOrNil(svc.StopCommand),
			Repo:         strPtrOrNil(svc.Repo),
			AutoStart:    autoStart,
			ExpectedPort: svc.ExpectedPort,
			Status:       "stopped",
		})
	}
	for _, del := range project.Deliveries {
		dv := model.DeliveryView{
			ID:               del.ID,
			Name:             del.Name,
			Command:          del.Command,
			Cwd:              strPtrOrNil(del.Cwd),
			ArtifactPatterns: del.ArtifactPatterns,
			Repo:             strPtrOrNil(del.Repo),
			Status:           "idle",
			PostActions:      del.PostActions,
		}
		dv.EnsureNonNil()
		v.Deliveries = append(v.Deliveries, dv)
	}
	v.EnsureNonNil()
	return v
}

type daemonResp struct {
	available bool
	data      map[string]any
}

func (s *Server) callDaemon(ctx context.Context, op string, payload any, timeout time.Duration) daemonResp {
	dir := s.dataDir()
	if dir == "" {
		return daemonResp{available: false}
	}
	raw, err := os.ReadFile(filepath.Join(dir, "daemon.json"))
	if err != nil {
		return daemonResp{available: false}
	}
	var info model.DaemonInfo
	if err := json.Unmarshal(raw, &info); err != nil {
		return daemonResp{available: false}
	}
	if info.Port <= 0 || info.Port > 65535 || strings.TrimSpace(info.Token) == "" {
		return daemonResp{available: false}
	}
	if timeout <= 0 {
		timeout = 4 * time.Second
	}
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return daemonResp{available: false}
	}
	url := fmt.Sprintf("http://127.0.0.1:%d/internal/%s", info.Port, op)
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, url, bytes.NewReader(bodyBytes))
	if err != nil {
		return daemonResp{available: false}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+info.Token)

	resp, err := s.cfg.HTTPClient.Do(req)
	if err != nil {
		return daemonResp{available: false}
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return daemonResp{available: false}
	}
	dataBytes, err := io.ReadAll(io.LimitReader(resp.Body, 16*1024*1024))
	if err != nil || len(bytes.TrimSpace(dataBytes)) == 0 {
		return daemonResp{available: false}
	}
	var data map[string]any
	if err := json.Unmarshal(dataBytes, &data); err != nil || data == nil {
		return daemonResp{available: false}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if okVal, exists := data["ok"].(bool); exists && !okVal {
			return daemonResp{available: true, data: data}
		}
		return daemonResp{available: false}
	}
	return daemonResp{available: true, data: data}
}

func makeJSONRPCResult(id any, result any) map[string]any {
	return map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"result":  result,
	}
}

func makeJSONRPCError(id any, code int, message string) map[string]any {
	return map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"error":   map[string]any{"code": code, "message": message},
	}
}

func formatToolResult(payload map[string]any, isError bool) map[string]any {
	textBytes, _ := json.MarshalIndent(payload, "", "  ")
	res := map[string]any{
		"content":           []map[string]any{{"type": "text", "text": string(textBytes)}},
		"structuredContent": payload,
	}
	if isError {
		res["isError"] = true
	}
	return res
}

func requireString(args map[string]any, key string) (string, error) {
	v, ok := args[key].(string)
	v = strings.TrimSpace(v)
	if !ok || v == "" {
		return "", fmt.Errorf("Missing required argument: %s", key)
	}
	return v, nil
}

func strOr(m map[string]any, key, def string) string {
	if m == nil {
		return def
	}
	if s, ok := m[key].(string); ok && strings.TrimSpace(s) != "" {
		return strings.TrimSpace(s)
	}
	return def
}

func strPtrOrNil(s string) *string {
	if s == "" {
		return nil
	}
	cp := s
	return &cp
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
