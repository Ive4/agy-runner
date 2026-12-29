package sidecar

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"agy-runner/internal/model"
)

// --- Mocks ---

type mockRegistry struct {
	dataDir  string
	projects map[string]*model.Project
}

func newMockRegistry(dir string) *mockRegistry {
	return &mockRegistry{dataDir: dir, projects: make(map[string]*model.Project)}
}
func (m *mockRegistry) DataDir() string { return m.dataDir }
func (m *mockRegistry) GetProject(ws string) *model.Project {
	return m.projects[ws]
}
func (m *mockRegistry) RegisterProject(ws, displayName string, repos []model.RepoSpec, services []model.ServiceSpec, deliveries []model.DeliverySpec) (*model.Project, error) {
	if displayName == "" {
		displayName = filepath.Base(ws)
	}
	p := &model.Project{
		ProjectID:     "proj-1",
		WorkspacePath: ws,
		DisplayName:   displayName,
		Repos:         repos,
		Services:      services,
		Deliveries:    deliveries,
		ConfigSource:  "workspace",
	}
	p.EnsureNonNil()
	m.projects[ws] = p
	return p, nil
}
func (m *mockRegistry) UpsertService(ws string, spec model.ServiceSpec) (*model.Project, error) {
	p := m.projects[ws]
	if p == nil {
		p = &model.Project{ProjectID: "proj-1", WorkspacePath: ws, DisplayName: filepath.Base(ws)}
	}
	replaced := false
	for i := range p.Services {
		if p.Services[i].ID == spec.ID {
			p.Services[i] = spec
			replaced = true
		}
	}
	if !replaced {
		p.Services = append(p.Services, spec)
	}
	p.EnsureNonNil()
	m.projects[ws] = p
	return p, nil
}
func (m *mockRegistry) UpsertDelivery(ws string, spec model.DeliverySpec) (*model.Project, error) {
	p := m.projects[ws]
	if p == nil {
		p = &model.Project{ProjectID: "proj-1", WorkspacePath: ws, DisplayName: filepath.Base(ws)}
	}
	replaced := false
	for i := range p.Deliveries {
		if p.Deliveries[i].ID == spec.ID {
			p.Deliveries[i] = spec
			replaced = true
		}
	}
	if !replaced {
		p.Deliveries = append(p.Deliveries, spec)
	}
	p.EnsureNonNil()
	m.projects[ws] = p
	return p, nil
}
func (m *mockRegistry) RemoveItem(ws, itemID string) (*model.Project, error) {
	p := m.projects[ws]
	if p == nil {
		return nil, errors.New("not found")
	}
	svcs := p.Services[:0]
	for _, s := range p.Services {
		if s.ID != itemID {
			svcs = append(svcs, s)
		}
	}
	p.Services = svcs
	dels := p.Deliveries[:0]
	for _, d := range p.Deliveries {
		if d.ID != itemID {
			dels = append(dels, d)
		}
	}
	p.Deliveries = dels
	return p, nil
}
func (m *mockRegistry) ListProjects() []model.ProjectRecord { return nil }

type mockUiPrefs struct {
	dataDir string
	prefs   model.UiPrefs
}

func newMockUiPrefs(dir string) *mockUiPrefs {
	return &mockUiPrefs{dataDir: dir, prefs: model.NewEmptyUiPrefs()}
}
func (m *mockUiPrefs) DataDir() string { return m.dataDir }
func (m *mockUiPrefs) GetPrefs(string, *model.Project) model.UiPrefs {
	return m.prefs
}
func (m *mockUiPrefs) GetPrefsByProjectID(string, *model.Project) model.UiPrefs {
	return m.prefs
}
func (m *mockUiPrefs) UpdatePrefs(_ string, patch model.UiPrefsPatch, _ *model.Project) (model.UiPrefs, error) {
	if patch.HasPtFilter {
		m.prefs.PtFilter = patch.PtFilter
	}
	if patch.HasHiddenRepos {
		m.prefs.HiddenRepos = patch.HiddenRepos
	}
	return m.prefs, nil
}
func (m *mockUiPrefs) UpdatePrefsByProjectID(_ string, patch model.UiPrefsPatch, _ *model.Project) (model.UiPrefs, error) {
	return m.UpdatePrefs("", patch, nil)
}

type mockPM struct {
	viewCalls      atomic.Int32
	multiViewCalls atomic.Int32
	lastAction     string
	lastForce      bool
	tailText       string
	disposed       atomic.Int32
	running        []model.RunningService
	snap           *model.RuntimeSnapshot
}

func (m *mockPM) GetProjectView(_ context.Context, ws string) (model.ProjectView, error) {
	m.viewCalls.Add(1)
	v := model.NewEmptyProjectView(ws, "mock-proj")
	v.Registered = true
	return v, nil
}
func (m *mockPM) GetMultiRootProjectView(_ context.Context, wsList []string) (model.ProjectView, error) {
	m.multiViewCalls.Add(1)
	v := model.NewEmptyProjectView(wsList[0], "multi-proj")
	v.Registered = true
	v.MultiRoot = true
	v.WorkspacePaths = wsList
	return v, nil
}
func (m *mockPM) BuildMultiRootEntries(wsList []string) ([]string, []model.MultiRootEntry, map[string]int) {
	entries := make([]model.MultiRootEntry, 0, len(wsList))
	for _, ws := range wsList {
		entries = append(entries, model.MultiRootEntry{RepoID: filepath.Base(ws), Name: filepath.Base(ws), RootPath: ws, WorkspacePath: ws})
	}
	return wsList, entries, nil
}
func (m *mockPM) ResolveMultiRootTarget(wsList []string, itemID, _ string) *model.MultiRootTarget {
	return &model.MultiRootTarget{RootPath: wsList[0], RepoID: filepath.Base(wsList[0]), RawItemID: itemID, ScopedID: itemID, Kind: "service"}
}
func (m *mockPM) ControlScope(_ context.Context, _ string, opts model.ControlScopeOptions) (model.ScopeResult, error) {
	m.lastAction = opts.Action
	return model.ScopeResult{OK: true, Action: opts.Action, Affected: []model.ServiceView{}, SkippedCount: 1, StoppedCount: 2}, nil
}
func (m *mockPM) ControlMultiRootScope(_ context.Context, _ []string, opts model.ControlScopeOptions) (model.ScopeResult, error) {
	m.lastAction = opts.Action
	return model.ScopeResult{OK: true, Action: opts.Action, Affected: []model.ServiceView{}}, nil
}
func (m *mockPM) StartService(_ context.Context, _, id string, opts model.StartServiceOptions) (model.ServiceView, error) {
	m.lastAction = "start"
	m.lastForce = opts.ForceReleasePort
	status := "running"
	if id == "boom" {
		status = "error"
	}
	return model.ServiceView{ID: id, Name: id, Status: status}, nil
}
func (m *mockPM) StopService(_ context.Context, _, id string) (model.ServiceView, error) {
	m.lastAction = "stop"
	return model.ServiceView{ID: id, Name: id, Status: "stopped"}, nil
}
func (m *mockPM) RestartService(_ context.Context, _, id string) (model.ServiceView, error) {
	m.lastAction = "restart"
	return model.ServiceView{ID: id, Name: id, Status: "running"}, nil
}
func (m *mockPM) StartAllServices(_ context.Context, _ string) ([]model.ServiceView, error) {
	m.lastAction = "start_all"
	return []model.ServiceView{}, nil
}
func (m *mockPM) StopAllServices(_ context.Context, _ string) ([]model.ServiceView, error) {
	m.lastAction = "stop_all"
	return []model.ServiceView{}, nil
}
func (m *mockPM) RunDelivery(_ context.Context, _, id string) (model.DeliveryView, error) {
	m.lastAction = "build"
	return model.DeliveryView{ID: id, Name: id, Status: "delivered", ArtifactPatterns: []string{}, PostActions: []model.PostActionSpec{}}, nil
}
func (m *mockPM) RunDeliveryAction(_ context.Context, _, _ string, opts model.DeliveryActionOptions) (model.DeliveryActionResult, error) {
	m.lastAction = opts.Kind
	return model.DeliveryActionResult{OK: true, PreviewURL: "http://127.0.0.1:19999", Message: "ok"}, nil
}
func (m *mockPM) GetTailOutput(_, _ string) string        { return m.tailText }
func (m *mockPM) GetTailLines(_, _ string, _ int) string  { return m.tailText }
func (m *mockPM) GetRuntimeSnapshot(_, _ string) *model.RuntimeSnapshot { return m.snap }
func (m *mockPM) GetGlobalRunning(_ []string) []model.RunningService { return m.running }
func (m *mockPM) StopAllGlobal(_ context.Context, _ []string) (int, error) {
	m.lastAction = "stop_all_global"
	return 1, nil
}
func (m *mockPM) Dispose(_ context.Context) error {
	m.disposed.Add(1)
	return nil
}

type mockDemo struct {
	scenario string
	disposed atomic.Int32
}

func (d *mockDemo) ListScenarios() []model.DemoScenarioInfo {
	return []model.DemoScenarioInfo{{ID: "fullstack", Label: "Fullstack"}}
}
func (d *mockDemo) GetScenarioID() string {
	if d.scenario == "" {
		return "fullstack"
	}
	return d.scenario
}
func (d *mockDemo) SelectScenario(id string) model.ProjectView {
	d.scenario = id
	return d.GetProjectView(id)
}
func (d *mockDemo) Reset(id string) model.ProjectView {
	d.scenario = id
	return d.GetProjectView(id)
}
func (d *mockDemo) GetProjectView(_ string) model.ProjectView {
	v := model.NewEmptyProjectView("/demo", "Demo")
	v.Registered = true
	return v
}
func (d *mockDemo) UpdateUiPrefs(_ model.UiPrefsPatch, id string) model.ProjectView {
	return d.GetProjectView(id)
}
func (d *mockDemo) UpdateItem(opts model.DemoUpdateItemOptions) model.DemoActionResult {
	return model.DemoActionResult{OK: true, View: d.GetProjectView(opts.ScenarioID)}
}
func (d *mockDemo) PerformServiceAction(opts model.DemoServiceActionOptions) model.DemoActionResult {
	return model.DemoActionResult{OK: true, SkippedCount: 1, StoppedCount: 2, View: d.GetProjectView(opts.ScenarioID)}
}
func (d *mockDemo) PerformDeliveryAction(opts model.DemoDeliveryActionOptions) model.DemoActionResult {
	return model.DemoActionResult{OK: true, PreviewURL: "http://127.0.0.1:18888", View: d.GetProjectView(opts.ScenarioID)}
}
func (d *mockDemo) PerformGlobalAction(opts model.DemoGlobalActionOptions) model.DemoActionResult {
	return model.DemoActionResult{OK: true, View: d.GetProjectView(opts.ScenarioID)}
}
func (d *mockDemo) SimulateRegister(id string) model.ProjectView { return d.GetProjectView(id) }
func (d *mockDemo) SimulateAIFix(_, _, id string) model.ProjectView {
	return d.GetProjectView(id)
}
func (d *mockDemo) GetTailOutput(_ string) string { return "demo tail" }
func (d *mockDemo) BuildHandoff(opts model.DemoBuildHandoffOptions) (string, string) {
	return "Demo Title", "Demo Prompt: " + opts.Mode
}
func (d *mockDemo) Dispose() { d.disposed.Add(1) }

type mockPreview struct{ closed atomic.Int32 }

func (p *mockPreview) EnsurePreviewServer(rootDir string) (model.PreviewInfo, error) {
	return model.PreviewInfo{URL: "http://127.0.0.1:19000", Port: 19000, RootDir: rootDir}, nil
}
func (p *mockPreview) ListPreviews() []model.PreviewInfo { return nil }
func (p *mockPreview) CloseAll() error                 { p.closed.Add(1); return nil }

func TestParseCLIOptions(t *testing.T) {
	opts := ParseCLIOptions([]string{"--demo", "--port=18000", "--scenario", "multi-repo", "./my-proj"})
	if !opts.Demo || opts.Port != "18000" || opts.Scenario != "multi-repo" {
		t.Fatalf("unexpected opts: %+v", opts)
	}
	if len(opts.Positional) != 1 || opts.Positional[0] != "./my-proj" {
		t.Fatalf("unexpected positional: %+v", opts.Positional)
	}
	if ResolveStandalonePort("") != DefaultStandalonePort {
		t.Fatalf("expected default port")
	}
	if ResolveStandalonePort("99999") != DefaultStandalonePort {
		t.Fatalf("expected default port for invalid")
	}
	if ResolveStandalonePort("8080") != 8080 {
		t.Fatalf("expected 8080")
	}
}

func TestEventsTimeoutSkipsGetProjectView(t *testing.T) {
	dir := t.TempDir()
	pm := &mockPM{}
	rt := NewRuntime(RuntimeConfig{
		DataDir:               dir,
		RegistryStore:         newMockRegistry(dir),
		UiPrefsStore:          newMockUiPrefs(dir),
		ProcessManager:        pm,
		DisableInternalServer: true,
		PollMinTimeoutMs:      10,
		PollMaxTimeoutMs:      500,
		PollDefaultTimeoutMs:  50,
	})
	defer rt.Close(context.Background())

	curVer := rt.Version()
	resp := rt.DispatchPublicAPI(context.Background(), "/api/events", map[string]any{
		"workspacePath": "/ws/a",
		"since":         curVer,
		"timeoutMs":     30,
	}, DispatchContext{})

	if resp.StatusCode != 200 || resp.Body["changed"] != false {
		t.Fatalf("expected changed=false 200, got %+v", resp)
	}
	if _, hasView := resp.Body["view"]; hasView {
		t.Fatalf("expected view to be omitted when changed=false, got %+v", resp.Body)
	}
	if got := pm.viewCalls.Load(); got != 0 {
		t.Fatalf("expected GetProjectView NOT called on timeout, got %d calls", got)
	}

	// Now bump version and verify view IS computed and returned.
	rt.BumpVersion()
	resp2 := rt.DispatchPublicAPI(context.Background(), "/api/events", map[string]any{
		"workspacePath": "/ws/a",
		"since":         curVer,
		"timeoutMs":     30,
	}, DispatchContext{})
	if resp2.StatusCode != 200 || resp2.Body["changed"] != true {
		t.Fatalf("expected changed=true 200, got %+v", resp2)
	}
	if _, hasView := resp2.Body["view"]; !hasView {
		t.Fatalf("expected view when changed=true")
	}
	if got := pm.viewCalls.Load(); got != 1 {
		t.Fatalf("expected GetProjectView called once, got %d", got)
	}
}

func TestStandaloneSecurityAndRoutes(t *testing.T) {
	dir := t.TempDir()
	pubDir := filepath.Join(dir, "public")
	_ = os.MkdirAll(pubDir, 0o755)
	_ = os.WriteFile(filepath.Join(pubDir, "index.html"), []byte("<h1>hello</h1>"), 0o644)
	logoPath := filepath.Join(dir, "logo.svg")
	_ = os.WriteFile(logoPath, []byte("<svg></svg>"), 0o644)

	pm := &mockPM{}
	demo := &mockDemo{}
	reg := newMockRegistry(dir)
	prefs := newMockUiPrefs(dir)
	srv, err := StartStandaloneServer(context.Background(), RuntimeConfig{
		DataDir:        dir,
		RegistryStore:  reg,
		UiPrefsStore:   prefs,
		ProcessManager: pm,
		DemoController: demo,
		StaticPreview:  &mockPreview{},
		PublicDir:      pubDir,
		LogoSVGPath:    logoPath,
		Port:           "0",
		Env:            map[string]string{},
		OpenExternalFn: func(string) error { return nil },
	})
	if err != nil {
		t.Fatalf("StartStandaloneServer: %v", err)
	}
	defer srv.Close(context.Background())

	client := &http.Client{}

	// 1. Forbidden Host
	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/", nil)
	req.Host = "evil.example.com"
	res, err := client.Do(req)
	if err != nil || res.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for bad Host, got %v %v", err, res)
	}
	res.Body.Close()

	// 2. Missing Origin on /api/*
	req, _ = http.NewRequest(http.MethodPost, srv.URL+"/api/state", strings.NewReader("{}"))
	req.Header.Set("Content-Type", "application/json")
	res, _ = client.Do(req)
	if res.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for missing Origin, got %d", res.StatusCode)
	}
	res.Body.Close()

	// 3. Bad Content-Type
	req, _ = http.NewRequest(http.MethodPost, srv.URL+"/api/state", strings.NewReader("{}"))
	req.Header.Set("Origin", srv.URL)
	req.Header.Set("Content-Type", "text/plain")
	res, _ = client.Do(req)
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for bad Content-Type, got %d", res.StatusCode)
	}
	res.Body.Close()

	// 4. Body > 1MB -> 413
	huge := `{"pad":"` + strings.Repeat("x", MaxAPIBodyBytes+10) + `"}`
	req, _ = http.NewRequest(http.MethodPost, srv.URL+"/api/state", strings.NewReader(huge))
	req.Header.Set("Origin", srv.URL)
	req.Header.Set("Content-Type", "application/json")
	res, _ = client.Do(req)
	if res.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 for >1MB body, got %d", res.StatusCode)
	}
	res.Body.Close()

	// 5. Referer demo=1 fallback
	req, _ = http.NewRequest(http.MethodPost, srv.URL+"/api/state", strings.NewReader("{}"))
	req.Header.Set("Origin", srv.URL)
	req.Header.Set("Referer", srv.URL+"/?demo=1&scenario=fullstack")
	req.Header.Set("Content-Type", "application/json")
	res, _ = client.Do(req)
	var body map[string]any
	_ = json.NewDecoder(res.Body).Decode(&body)
	res.Body.Close()
	if res.StatusCode != 200 || body["demo"] != true {
		t.Fatalf("expected demo=true via Referer, got %d %+v", res.StatusCode, body)
	}

	// 6. /preload.js stub and static whitelist
	res, _ = client.Get(srv.URL + "/preload.js")
	if res.StatusCode != 200 {
		t.Fatalf("expected 200 for /preload.js, got %d", res.StatusCode)
	}
	res.Body.Close()
	res, _ = client.Get(srv.URL + "/logo.svg")
	if res.StatusCode != 200 {
		t.Fatalf("expected 200 for /logo.svg, got %d", res.StatusCode)
	}
	res.Body.Close()
	res, _ = client.Get(srv.URL + "/secret.txt")
	if res.StatusCode != 404 {
		t.Fatalf("expected 404 for non-whitelisted static, got %d", res.StatusCode)
	}
	res.Body.Close()

	// 7. /api/open-external rejects javascript: and allows https:
	postAPI := func(path, payload string) (int, map[string]any) {
		r, _ := http.NewRequest(http.MethodPost, srv.URL+path, strings.NewReader(payload))
		r.Header.Set("Origin", srv.URL)
		r.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(r)
		if err != nil {
			t.Fatalf("POST %s: %v", path, err)
		}
		defer resp.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return resp.StatusCode, out
	}

	st, _ := postAPI("/api/open-external", `{"url":"javascript:alert(1)"}`)
	if st != 400 {
		t.Fatalf("expected 400 for javascript URL, got %d", st)
	}
	st, _ = postAPI("/api/open-external", `{"url":"https://example.com"}`)
	if st != 200 {
		t.Fatalf("expected 200 for https URL, got %d", st)
	}

	// 8. /api/item/update strips runtime-only fields
	st, out := postAPI("/api/item/update", `{"workspacePath":"/ws/a","kind":"service","item":{"id":"web","name":"Web","command":"npm dev","status":"running","activePort":3000}}`)
	if st != 200 || out["ok"] != true {
		t.Fatalf("item/update failed: %d %+v", st, out)
	}
	wsKey := defaultNormalizePath("/ws/a")
	if reg.projects[wsKey] == nil || len(reg.projects[wsKey].Services) != 1 || reg.projects[wsKey].Services[0].Command != "npm dev" {
		t.Fatalf("service not persisted: %+v", reg.projects)
	}

	// 9. /api/service/action, /api/delivery/action, /api/global/action, /api/ui-prefs/update, /api/ai/handoff, /api/demo/action
	st, out = postAPI("/api/service/action", `{"workspacePath":"/ws/a","action":"start","itemId":"web"}`)
	if st != 200 || out["ok"] != true {
		t.Fatalf("service/action failed: %d %+v", st, out)
	}
	st, out = postAPI("/api/delivery/action", `{"workspacePath":"/ws/a","action":"preview_static","itemId":"dist"}`)
	if st != 200 || out["previewUrl"] != "http://127.0.0.1:19999" {
		t.Fatalf("delivery/action failed: %d %+v", st, out)
	}
	st, out = postAPI("/api/global/action", `{"workspacePath":"/ws/a","action":"stop_all"}`)
	if st != 200 || out["ok"] != true {
		t.Fatalf("global/action failed: %d %+v", st, out)
	}
	st, out = postAPI("/api/ui-prefs/update", `{"workspacePath":"/ws/a","patch":{"ptFilter":"service"}}`)
	if st != 200 || out["ok"] != true {
		t.Fatalf("ui-prefs/update failed: %d %+v", st, out)
	}
	st, out = postAPI("/api/ai/handoff", `{"workspacePath":"/ws/a","mode":"register"}`)
	if st != 200 || out["mode"] != "modal" {
		t.Fatalf("ai/handoff failed: %d %+v", st, out)
	}
	st, out = postAPI("/api/demo/action", `{"action":"select_scenario","scenario":"fullstack"}`)
	if st != 200 || out["demo"] != true {
		t.Fatalf("demo/action failed: %d %+v", st, out)
	}
}

func TestSidecarServerTokenPreloadAndSystemAPIs(t *testing.T) {
	dir := t.TempDir()
	preloadFile := filepath.Join(dir, "custom-preload.js")
	_ = os.WriteFile(preloadFile, []byte("// custom preload"), 0o644)

	var stdout bytes.Buffer
	var gotArgs []string
	srv, err := StartSidecarServer(context.Background(), RuntimeConfig{
		DataDir:        dir,
		RegistryStore:  newMockRegistry(dir),
		UiPrefsStore:   newMockUiPrefs(dir),
		ProcessManager: &mockPM{},
		SidecarPort:    "0",
		SidecarToken:   "secret-tok",
		Stdout:         &stdout,
		Env: map[string]string{
			"ANTIGRAVITY_SIDECAR_PRELOAD_PATH": preloadFile,
			"ANTIGRAVITY_AGENTAPI_EXE":         "/bin/agy",
		},
		AgentAPIExecFn: func(_ context.Context, bin string, args []string, _ string) ([]byte, error) {
			gotArgs = append([]string{bin}, args...)
			return []byte(`{"ok":true,"id":"conv-1"}`), nil
		},
	})
	if err != nil {
		t.Fatalf("StartSidecarServer: %v", err)
	}
	defer srv.Close(context.Background())

	if !strings.Contains(stdout.String(), "[sidecar] listening on 127.0.0.1:") {
		t.Fatalf("missing readiness stdout line, got %q", stdout.String())
	}

	// /preload.js served without token and uses env override
	res, err := http.Get(srv.URL + "/preload.js")
	if err != nil || res.StatusCode != 200 {
		t.Fatalf("preload failed: %v %v", err, res)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if string(body) != "// custom preload" {
		t.Fatalf("unexpected preload content: %q", string(body))
	}

	// Non-GET without token -> 401
	res, _ = http.Post(srv.URL+"/api/state", "application/json", strings.NewReader("{}"))
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", res.StatusCode)
	}
	res.Body.Close()

	// Header token works
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/state", strings.NewReader(`{"workspacePath":"/ws/a"}`))
	req.Header.Set("x-sidecar-token", "secret-tok")
	res, _ = http.DefaultClient.Do(req)
	if res.StatusCode != 200 {
		t.Fatalf("expected 200 with header token, got %d", res.StatusCode)
	}
	res.Body.Close()

	// Query ?token= works on /_sidecar/send-message
	res, _ = http.Post(srv.URL+"/_sidecar/send-message?token=secret-tok", "application/json", strings.NewReader(`{"conversationId":"c1","message":"hi","title":"T"}`))
	if res.StatusCode != 200 {
		t.Fatalf("expected 200 on _sidecar/send-message, got %d", res.StatusCode)
	}
	res.Body.Close()
	if len(gotArgs) < 4 || gotArgs[0] != "/bin/agy" || gotArgs[1] != "agentapi" || gotArgs[2] != "send-message" {
		t.Fatalf("unexpected agentapi args: %+v", gotArgs)
	}

	// /_sidecar/new-conversation and get-conversation-metadata
	res, _ = http.Post(srv.URL+"/_sidecar/new-conversation?token=secret-tok", "application/json", strings.NewReader(`{"message":"hello"}`))
	if res.StatusCode != 200 {
		t.Fatalf("expected 200 on new-conversation, got %d", res.StatusCode)
	}
	res.Body.Close()
	res, _ = http.Post(srv.URL+"/_sidecar/get-conversation-metadata?token=secret-tok", "application/json", strings.NewReader(`{"conversationId":"c1"}`))
	if res.StatusCode != 200 {
		t.Fatalf("expected 200 on get-conversation-metadata, got %d", res.StatusCode)
	}
	res.Body.Close()
}

func TestInternalDaemonAuthLifecycleAndRoutes(t *testing.T) {
	dir := t.TempDir()
	pm := &mockPM{tailText: "boom line\n", running: []model.RunningService{{ServiceID: "api"}}}
	rt := NewRuntime(RuntimeConfig{
		DataDir:        dir,
		RegistryStore:  newMockRegistry(dir),
		UiPrefsStore:   newMockUiPrefs(dir),
		ProcessManager: pm,
		Env:            map[string]string{},
	})
	info, err := rt.StartInternalServer()
	if err != nil {
		t.Fatalf("StartInternalServer: %v", err)
	}

	// daemon.json exists with valid port/token/pid
	readInfo, ok := ReadDaemonInfo(dir)
	if !ok || readInfo.Port != info.Port || readInfo.Token != info.Token {
		t.Fatalf("daemon.json mismatch: %+v vs %+v", readInfo, info)
	}

	// Wrong token rejected
	res := CallDaemon(context.Background(), nil, dir, "ping", map[string]any{}, 2*time.Second)
	if !res.Available || res.Data["ok"] != true {
		t.Fatalf("ping failed: %+v", res)
	}
	req, _ := http.NewRequest(http.MethodPost, "http://127.0.0.1:"+itoa(info.Port)+"/internal/ping", strings.NewReader("{}"))
	req.Header.Set("Authorization", "Bearer wrong")
	rawResp, _ := http.DefaultClient.Do(req)
	if rawResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for wrong bearer token, got %d", rawResp.StatusCode)
	}
	rawResp.Body.Close()

	// Exercise all internal routes
	routes := []struct {
		op      string
		payload map[string]any
	}{
		{"get-project", map[string]any{"workspacePath": "/ws/a"}},
		{"register-project", map[string]any{"workspacePath": "/ws/a", "displayName": "A", "services": []any{map[string]any{"id": "web", "name": "Web", "command": "dev"}}}},
		{"upsert-item", map[string]any{"workspacePath": "/ws/a", "kind": "delivery", "item": map[string]any{"id": "dist", "name": "Dist", "command": "build", "artifactPatterns": []string{"dist/*"}}}},
		{"trigger-item", map[string]any{"workspacePath": "/ws/a", "itemId": "boom", "action": "start"}},
		{"control-scope", map[string]any{"workspacePath": "/ws/a", "action": "start_visible"}},
		{"set-view", map[string]any{"workspacePath": "/ws/a", "patch": map[string]any{"ptFilter": "service"}}},
		{"list-running", map[string]any{}},
		{"ai-handoff", map[string]any{"workspacePath": "/ws/a", "mode": "fix", "kind": "service", "itemId": "boom"}},
		{"remove-item", map[string]any{"workspacePath": "/ws/a", "itemId": "dist"}},
	}
	for _, tc := range routes {
		dr := CallDaemon(context.Background(), nil, dir, tc.op, tc.payload, 2*time.Second)
		if !dr.Available || dr.Data["ok"] != true {
			t.Fatalf("internal/%s failed: %+v", tc.op, dr)
		}
		if tc.op == "trigger-item" {
			rm, _ := dr.Data["result"].(map[string]any)
			if rm["tailOutput"] != "boom line\n" {
				t.Fatalf("expected tailOutput attached on error, got %+v", rm)
			}
		}
	}

	// Ownership guard: do NOT remove if PID doesn't match
	if RemoveDaemonInfoIfOwned(rt.DaemonPath(), os.Getpid()+9999) {
		t.Fatalf("must not remove daemon.json owned by another PID")
	}
	if _, err := os.Stat(rt.DaemonPath()); err != nil {
		t.Fatalf("daemon.json should still exist")
	}

	// Close removes owned daemon.json
	_ = rt.Close(context.Background())
	if _, err := os.Stat(rt.DaemonPath()); !os.IsNotExist(err) {
		t.Fatalf("expected daemon.json removed on close")
	}
}

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}
