package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"agy-runner/internal/model"
)

type mockReg struct {
	dir      string
	projects map[string]*model.Project
}

func (m *mockReg) DataDir() string            { return m.dir }
func (m *mockReg) GetProject(ws string) *model.Project { return m.projects[ws] }
func (m *mockReg) RegisterProject(ws, name string, repos []model.RepoSpec, svcs []model.ServiceSpec, dels []model.DeliverySpec) (*model.Project, error) {
	p := &model.Project{ProjectID: "p1", WorkspacePath: ws, DisplayName: name, Repos: repos, Services: svcs, Deliveries: dels}
	p.EnsureNonNil()
	m.projects[ws] = p
	return p, nil
}
func (m *mockReg) UpsertService(ws string, spec model.ServiceSpec) (*model.Project, error) {
	p := m.projects[ws]
	if p == nil {
		p = &model.Project{ProjectID: "p1", WorkspacePath: ws, DisplayName: filepath.Base(ws)}
	}
	p.Services = append(p.Services, spec)
	p.EnsureNonNil()
	m.projects[ws] = p
	return p, nil
}
func (m *mockReg) UpsertDelivery(ws string, spec model.DeliverySpec) (*model.Project, error) {
	p := m.projects[ws]
	if p == nil {
		p = &model.Project{ProjectID: "p1", WorkspacePath: ws, DisplayName: filepath.Base(ws)}
	}
	p.Deliveries = append(p.Deliveries, spec)
	p.EnsureNonNil()
	m.projects[ws] = p
	return p, nil
}
func (m *mockReg) RemoveItem(ws, itemID string) (*model.Project, error) {
	p := m.projects[ws]
	if p == nil {
		return &model.Project{WorkspacePath: ws}, nil
	}
	out := p.Services[:0]
	for _, s := range p.Services {
		if s.ID != itemID {
			out = append(out, s)
		}
	}
	p.Services = out
	return p, nil
}
func (m *mockReg) ListProjects() []model.ProjectRecord { return nil }

type mockPrefs struct {
	dir   string
	prefs model.UiPrefs
}

func (m *mockPrefs) DataDir() string                               { return m.dir }
func (m *mockPrefs) GetPrefs(string, *model.Project) model.UiPrefs { return m.prefs }
func (m *mockPrefs) GetPrefsByProjectID(string, *model.Project) model.UiPrefs {
	return m.prefs
}
func (m *mockPrefs) UpdatePrefs(_ string, patch model.UiPrefsPatch, _ *model.Project) (model.UiPrefs, error) {
	if patch.HasPtFilter {
		m.prefs.PtFilter = patch.PtFilter
	}
	if patch.HasHideRepos {
		m.prefs.HiddenRepos = patch.HideRepos
	}
	return m.prefs, nil
}
func (m *mockPrefs) UpdatePrefsByProjectID(id string, patch model.UiPrefsPatch, p *model.Project) (model.UiPrefs, error) {
	return m.UpdatePrefs(id, patch, p)
}

type mockPM struct {
	disposeCalls atomic.Int32
}

func (m *mockPM) GetProjectView(_ context.Context, ws string) (model.ProjectView, error) {
	return model.NewEmptyProjectView(ws, "proj"), nil
}
func (m *mockPM) GetMultiRootProjectView(_ context.Context, ws []string) (model.ProjectView, error) {
	return model.NewEmptyProjectView(ws[0], "multi"), nil
}
func (m *mockPM) BuildMultiRootEntries(ws []string) ([]string, []model.MultiRootEntry, map[string]int) {
	return ws, nil, nil
}
func (m *mockPM) ResolveMultiRootTarget([]string, string, string) *model.MultiRootTarget { return nil }
func (m *mockPM) ControlScope(_ context.Context, _ string, opts model.ControlScopeOptions) (model.ScopeResult, error) {
	return model.ScopeResult{OK: true, Action: opts.Action, Affected: []model.ServiceView{}}, nil
}
func (m *mockPM) ControlMultiRootScope(_ context.Context, _ []string, opts model.ControlScopeOptions) (model.ScopeResult, error) {
	return model.ScopeResult{OK: true, Action: opts.Action, Affected: []model.ServiceView{}}, nil
}
func (m *mockPM) StartService(_ context.Context, _, id string, _ model.StartServiceOptions) (model.ServiceView, error) {
	return model.ServiceView{ID: id, Status: "running"}, nil
}
func (m *mockPM) StopService(_ context.Context, _, id string) (model.ServiceView, error) {
	return model.ServiceView{ID: id, Status: "stopped"}, nil
}
func (m *mockPM) RestartService(_ context.Context, _, id string) (model.ServiceView, error) {
	return model.ServiceView{ID: id, Status: "running"}, nil
}
func (m *mockPM) StartAllServices(context.Context, string) ([]model.ServiceView, error) { return nil, nil }
func (m *mockPM) StopAllServices(context.Context, string) ([]model.ServiceView, error)  { return nil, nil }
func (m *mockPM) RunDelivery(_ context.Context, _, id string) (model.DeliveryView, error) {
	return model.DeliveryView{ID: id, Status: "delivered"}, nil
}
func (m *mockPM) RunDeliveryAction(context.Context, string, string, model.DeliveryActionOptions) (model.DeliveryActionResult, error) {
	return model.DeliveryActionResult{OK: true}, nil
}
func (m *mockPM) GetTailOutput(string, string) string                 { return "err tail" }
func (m *mockPM) GetTailLines(string, string, int) string             { return "err tail" }
func (m *mockPM) GetRuntimeSnapshot(string, string) *model.RuntimeSnapshot { return nil }
func (m *mockPM) GetGlobalRunning([]string) []model.RunningService    { return nil }
func (m *mockPM) StopAllGlobal(context.Context, []string) (int, error) { return 0, nil }
func (m *mockPM) Dispose(context.Context) error {
	m.disposeCalls.Add(1)
	return nil
}

func TestFramingContentLengthAndNDJSON(t *testing.T) {
	var got []struct {
		raw     string
		framing Framing
	}
	p := NewFrameParser(func(raw []byte, framing Framing) {
		got = append(got, struct {
			raw     string
			framing Framing
		}{string(raw), framing})
	})

	// Multi-byte UTF-8 Content-Length split byte-by-byte
	msg1 := `{"jsonrpc":"2.0","id":1,"method":"ping","note":"你好世界"}`
	frame1 := fmt.Sprintf("Content-Length: %d\r\n\r\n%s", len([]byte(msg1)), msg1)
	// LF-only Content-Length terminator
	msg2 := `{"jsonrpc":"2.0","id":2,"method":"ping"}`
	frame2 := fmt.Sprintf("Content-Length: %d\n\n%s", len([]byte(msg2)), msg2)
	// NDJSON
	msg3 := `{"jsonrpc":"2.0","id":3,"method":"ping"}`
	stream := frame1 + frame2 + "\r\n" + msg3 + "\n"

	for i := 0; i < len(stream); i++ {
		p.Push([]byte{stream[i]})
	}

	if len(got) != 3 {
		t.Fatalf("expected 3 frames, got %d: %+v", len(got), got)
	}
	if got[0].framing != FramingContentLength || got[0].raw != msg1 {
		t.Fatalf("frame 0 mismatch: %+v", got[0])
	}
	if got[1].framing != FramingContentLength || got[1].raw != msg2 {
		t.Fatalf("frame 1 mismatch: %+v", got[1])
	}
	if got[2].framing != FramingNDJSON || got[2].raw != msg3 {
		t.Fatalf("frame 2 mismatch: %+v", got[2])
	}
}

func TestRunStdioPreservesFramingAndIgnoresNotifications(t *testing.T) {
	srv := NewServer(Config{DataDir: t.TempDir()})
	initMsg := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05"}}`
	notifMsg := `{"jsonrpc":"2.0","method":"notifications/initialized"}`
	listMsg := `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`

	inStr := fmt.Sprintf("Content-Length: %d\r\n\r\n%s", len(initMsg), initMsg) + notifMsg + "\n" + listMsg + "\n"
	var out bytes.Buffer
	if err := srv.RunStdio(context.Background(), strings.NewReader(inStr), &out); err != nil {
		t.Fatalf("RunStdio: %v", err)
	}
	resStr := out.String()
	if !strings.Contains(resStr, "Content-Length: ") {
		t.Fatalf("expected Content-Length reply for framed request, got %q", resStr)
	}
	if !strings.Contains(resStr, `"runner_get_project"`) || !strings.Contains(resStr, `"runner_set_view"`) {
		t.Fatalf("expected tools/list output, got %q", resStr)
	}
	// Parse emitted frames back and ensure exactly 2 responses (notification ignored)
	count := 0
	parser := NewFrameParser(func(_ []byte, _ Framing) { count++ })
	parser.Push(out.Bytes())
	if count != 2 {
		t.Fatalf("expected exactly 2 responses, got %d in %q", count, resStr)
	}
}

func TestAll8ToolsLiveDaemon(t *testing.T) {
	dir := t.TempDir()
	called := make(map[string]int)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok-123" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		op := strings.TrimPrefix(r.URL.Path, "/internal/")
		called[op]++
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok":      true,
			"project": map[string]any{"projectId": "p1"},
			"view":    map[string]any{"registered": true},
			"result":  map[string]any{"ok": true},
			"running": []any{map[string]any{"serviceId": "api"}},
			"uiPrefs": map[string]any{"ptFilter": "service"},
		})
	}))
	defer ts.Close()
	u, _ := url.Parse(ts.URL)
	port, _ := strconv.Atoi(u.Port())
	daemonBytes, _ := json.Marshal(model.DaemonInfo{Port: port, Token: "tok-123", PID: 1})
	_ = os.WriteFile(filepath.Join(dir, "daemon.json"), daemonBytes, 0o600)

	srv := NewServer(Config{DataDir: dir, HTTPClient: ts.Client()})
	ctx := context.Background()

	cases := []struct {
		tool string
		op   string
		args map[string]any
	}{
		{"runner_get_project", "get-project", map[string]any{"workspacePath": "/ws"}},
		{"runner_register_project", "register-project", map[string]any{"workspacePath": "/ws", "displayName": "WS"}},
		{"runner_upsert_item", "upsert-item", map[string]any{"workspacePath": "/ws", "kind": "service", "item": map[string]any{"id": "web", "name": "Web", "command": "dev"}}},
		{"runner_remove_item", "remove-item", map[string]any{"workspacePath": "/ws", "itemId": "web"}},
		{"runner_trigger_item", "trigger-item", map[string]any{"workspacePath": "/ws", "itemId": "web", "action": "start"}},
		{"runner_list_running", "list-running", map[string]any{}},
		{"runner_control_scope", "control-scope", map[string]any{"workspacePath": "/ws", "action": "start_visible"}},
		{"runner_set_view", "set-view", map[string]any{"workspacePath": "/ws", "hideRepos": []string{"docs"}}},
	}

	for _, tc := range cases {
		res, err := srv.HandleToolCall(ctx, tc.tool, tc.args)
		if err != nil {
			t.Fatalf("%s error: %v", tc.tool, err)
		}
		if res["ok"] != true || res["daemonOnline"] != true {
			t.Fatalf("%s unexpected result: %+v", tc.tool, res)
		}
		if called[tc.op] != 1 {
			t.Fatalf("expected daemon op %s called once, got %d", tc.op, called[tc.op])
		}
	}
}

func TestOfflineFallbackAndNoDisposeOnStart(t *testing.T) {
	dir := t.TempDir()
	reg := &mockReg{dir: dir, projects: make(map[string]*model.Project)}
	prefs := &mockPrefs{dir: dir, prefs: model.NewEmptyUiPrefs()}
	pm := &mockPM{}
	srv := NewServer(Config{
		DataDir:       dir,
		RegistryStore: reg,
		UiPrefsStore:  prefs,
		ProcessManagerFactory: func(model.RegistryStore, string, model.UiPrefsStore) model.ProcessManager {
			return pm
		},
	})
	ctx := context.Background()

	// Offline register, upsert, get, remove, set_view, list_running
	if _, err := srv.HandleToolCall(ctx, "runner_register_project", map[string]any{"workspacePath": "/ws", "displayName": "WS"}); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.HandleToolCall(ctx, "runner_upsert_item", map[string]any{"workspacePath": "/ws", "kind": "service", "item": map[string]any{"id": "web", "name": "Web", "command": "dev"}}); err != nil {
		t.Fatal(err)
	}
	res, err := srv.HandleToolCall(ctx, "runner_get_project", map[string]any{"workspacePath": "/ws"})
	if err != nil || res["daemonOnline"] != false {
		t.Fatalf("get offline failed: %v %+v", err, res)
	}
	if _, err := srv.HandleToolCall(ctx, "runner_set_view", map[string]any{"workspacePath": "/ws", "hideRepos": []string{"r1"}}); err != nil {
		t.Fatal(err)
	}
	res, err = srv.HandleToolCall(ctx, "runner_list_running", map[string]any{})
	if err != nil || res["daemonOnline"] != false {
		t.Fatalf("list_running offline failed: %v %+v", err, res)
	}

	// Start/restart/release_and_start/start_visible/start_repos/restart_repos must NOT call Dispose()
	for _, action := range []string{"start", "restart", "release_and_start"} {
		pm.disposeCalls.Store(0)
		if _, err := srv.HandleToolCall(ctx, "runner_trigger_item", map[string]any{"workspacePath": "/ws", "itemId": "web", "action": action}); err != nil {
			t.Fatalf("trigger %s: %v", action, err)
		}
		if pm.disposeCalls.Load() != 0 {
			t.Fatalf("action %s MUST NOT call Dispose when offline", action)
		}
	}
	for _, action := range []string{"start_visible", "start_repos", "restart_repos"} {
		pm.disposeCalls.Store(0)
		if _, err := srv.HandleToolCall(ctx, "runner_control_scope", map[string]any{"workspacePath": "/ws", "action": action}); err != nil {
			t.Fatalf("scope %s: %v", action, err)
		}
		if pm.disposeCalls.Load() != 0 {
			t.Fatalf("scope %s MUST NOT call Dispose when offline", action)
		}
	}

	// build/stop/stop_visible/stop_repos/stop_all_global DO call Dispose()
	for _, action := range []string{"build", "stop"} {
		pm.disposeCalls.Store(0)
		if _, err := srv.HandleToolCall(ctx, "runner_trigger_item", map[string]any{"workspacePath": "/ws", "itemId": "web", "action": action}); err != nil {
			t.Fatalf("trigger %s: %v", action, err)
		}
		if pm.disposeCalls.Load() != 1 {
			t.Fatalf("action %s should call Dispose once when offline", action)
		}
	}
	for _, action := range []string{"stop_visible", "stop_repos", "stop_all_global"} {
		pm.disposeCalls.Store(0)
		if _, err := srv.HandleToolCall(ctx, "runner_control_scope", map[string]any{"workspacePath": "/ws", "action": action}); err != nil {
			t.Fatalf("scope %s: %v", action, err)
		}
		if pm.disposeCalls.Load() != 1 {
			t.Fatalf("scope %s should call Dispose once when offline", action)
		}
	}

	// Error formatting via tools/call
	resp := srv.HandleMessage(ctx, map[string]any{
		"jsonrpc": "2.0",
		"id":      99,
		"method":  "tools/call",
		"params":  map[string]any{"name": "no_such_tool"},
	})
	resultMap := resp["result"].(map[string]any)
	if resultMap["isError"] != true {
		t.Fatalf("expected isError=true for unknown tool, got %+v", resp)
	}
}
