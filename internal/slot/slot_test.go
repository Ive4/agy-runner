package slot

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"agy-runner/internal/model"
)

func strP(s string) *string { return &s }
func intP(i int) *int       { return &i }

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
	return m.prefs, nil
}
func (m *mockPrefs) UpdatePrefsByProjectID(id string, patch model.UiPrefsPatch, p *model.Project) (model.UiPrefs, error) {
	return m.UpdatePrefs(id, patch, p)
}

func TestSlotRenderStatesAndLanguages(t *testing.T) {
	var currentView model.ProjectView
	h := NewHandler(Config{
		GetProjectViewFn: func(context.Context, []string, string) (model.ProjectView, error) {
			return currentView, nil
		},
	})
	ctx := context.Background()

	// Non-overview hidden
	resp := h.Handle(ctx, model.SlotRequest{ID: 1, Op: "render", Slot: "other", WorkspacePath: "/ws"})
	if !resp.OK || resp.Hidden == nil || !*resp.Hidden {
		t.Fatalf("expected non-overview hidden, got %+v", resp)
	}

	// Empty workspace hidden
	resp = h.Handle(ctx, model.SlotRequest{ID: 2, Op: "render", Slot: "overview"})
	if !resp.OK || resp.Hidden == nil || !*resp.Hidden {
		t.Fatalf("expected empty workspace hidden, got %+v", resp)
	}

	// Unregistered (zh & en)
	currentView = model.NewEmptyProjectView("/ws", "WS")
	respZh := h.Handle(ctx, model.SlotRequest{ID: 3, Op: "render", Slot: "overview", Language: "zh-CN", WorkspacePath: "/ws"})
	if respZh.Badge != "未注册" || len(respZh.Rows) != 1 || respZh.Rows[0].ID != "ai-register" {
		t.Fatalf("unexpected unregistered zh: %+v", respZh)
	}
	respEn := h.Handle(ctx, model.SlotRequest{ID: 4, Op: "render", Slot: "overview", Language: "en-US", WorkspacePath: "/ws"})
	if respEn.Badge != "Setup" || respEn.Title != "Runner" {
		t.Fatalf("unexpected unregistered en: %+v", respEn)
	}

	// Multi-repo with hidden, unregistered, running service, delivered artifact
	currentView = model.ProjectView{
		Registered:    true,
		WorkspacePath: "/ws",
		DisplayName:   "Multi",
		Repos: []model.RepoSpec{
			{ID: "web", Name: "Web"},
			{ID: "api", Name: "API", Unregistered: true},
			{ID: "hidden-repo", Name: "Hidden"},
		},
		UiPrefs: model.UiPrefs{
			SchemaVersion:        1,
			CollapsedRepos:       []string{},
			HiddenRepos:          []string{"hidden-repo"},
			HiddenItems:          []string{},
			StartupExcludedItems: []string{},
		},
		Services: []model.ServiceView{
			{ID: "dev", Name: "Dev", Repo: strP("web"), Status: "running", ActivePort: intP(5173), ActiveURL: strP("http://127.0.0.1:5173")},
			{ID: "skip", Name: "Skip", Repo: strP("hidden-repo"), Status: "stopped"},
		},
		Deliveries: []model.DeliveryView{
			{ID: "dist", Name: "Dist", Repo: strP("web"), Status: "delivered", Artifact: &model.ArtifactInfo{Name: "app.zip", Path: "/ws/app.zip", SizeFormatted: "2MB"}, ArtifactPatterns: []string{}, PostActions: []model.PostActionSpec{}},
		},
		OtherRunning: []model.RunningService{},
	}

	resp = h.Handle(ctx, model.SlotRequest{ID: 5, Op: "render", Slot: "overview", Language: "zh-CN", WorkspacePath: "/ws"})
	if resp.Badge != "1/2" || resp.BadgeTone != "ok" {
		t.Fatalf("unexpected badge: %s %s", resp.Badge, resp.BadgeTone)
	}
	// Rows: [Web] Dev, [Web] Dist, +1 hidden, +1 unregistered
	if len(resp.Rows) != 4 {
		t.Fatalf("expected 4 rows, got %d: %+v", len(resp.Rows), resp.Rows)
	}
	if !strings.HasPrefix(resp.Rows[0].Title, "[Web] Dev :5173") {
		t.Fatalf("expected repo prefix on service row, got %q", resp.Rows[0].Title)
	}
	if !strings.HasPrefix(resp.Rows[1].Title, "[Web] Dist 2MB") {
		t.Fatalf("expected repo prefix on delivery row, got %q", resp.Rows[1].Title)
	}
	if resp.Rows[2].ID != "hidden-repos" || resp.Rows[2].Title != "+1 仓已隐藏" {
		t.Fatalf("unexpected hidden row: %+v", resp.Rows[2])
	}
	if resp.Rows[3].ID != "unregistered-repos" || resp.Rows[3].Title != "+1 仓未注册" {
		t.Fatalf("unexpected unregistered row: %+v", resp.Rows[3])
	}

	// Filter delivery only in English
	f := "delivery"
	currentView.UiPrefs.PtFilter = &f
	resp = h.Handle(ctx, model.SlotRequest{ID: 6, Op: "render", Slot: "overview", Language: "en-US", WorkspacePath: "/ws"})
	if len(resp.Rows) != 3 { // Dist + hidden + unreg
		t.Fatalf("expected 3 rows under delivery filter, got %d: %+v", len(resp.Rows), resp.Rows)
	}
	if resp.HeaderActions[1].Tone != "active" {
		t.Fatalf("expected filter:delivery active tone, got %+v", resp.HeaderActions)
	}
	if resp.Rows[1].Title != "+1 hidden" || resp.Rows[2].Title != "+1 unregistered" {
		t.Fatalf("unexpected en summary rows: %+v %+v", resp.Rows[1], resp.Rows[2])
	}
}

func TestSlotActionsAndDaemonBridge(t *testing.T) {
	dir := t.TempDir()
	called := make(map[string]int)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		op := strings.TrimPrefix(r.URL.Path, "/internal/")
		called[op]++
		w.Header().Set("Content-Type", "application/json")
		switch op {
		case "get-project":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"view": map[string]any{
					"registered":    true,
					"workspacePath": "/ws",
					"displayName":   "WS",
					"uiPrefs":       map[string]any{"schemaVersion": 1, "collapsedRepos": []string{}, "hiddenRepos": []string{}, "hiddenItems": []string{}, "startupExcludedItems": []string{}, "ptFilter": "service"},
					"services":      []any{map[string]any{"id": "web", "name": "Web", "status": "running", "activeUrl": "http://127.0.0.1:3000"}},
					"deliveries":    []any{map[string]any{"id": "dist", "name": "Dist", "status": "delivered", "artifact": map[string]any{"path": "/ws/dist/app.zip"}}},
				},
			})
		case "ai-handoff":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "dispatched": true, "mode": "current_conversation"})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		}
	}))
	defer ts.Close()
	u, _ := url.Parse(ts.URL)
	port, _ := strconv.Atoi(u.Port())
	daemonBytes, _ := json.Marshal(model.DaemonInfo{Port: port, Token: "tok", PID: 1})
	_ = os.WriteFile(filepath.Join(dir, "daemon.json"), daemonBytes, 0o600)

	var openedURL, revealedPath string
	h := NewHandler(Config{
		DataDir:      dir,
		HTTPClient:   ts.Client(),
		OpenURLFn:    func(s string) error { openedURL = s; return nil },
		RevealPathFn: func(s string) error { revealedPath = s; return nil },
	})
	ctx := context.Background()

	// open-panel & refresh
	r := h.Handle(ctx, model.SlotRequest{ID: 1, Op: "action", ActionID: "open-panel"})
	if !r.OK || r.OpenSidecar == nil || r.OpenSidecar.SidecarID != "runner" {
		t.Fatalf("open-panel failed: %+v", r)
	}
	r = h.Handle(ctx, model.SlotRequest{ID: 2, Op: "action", ActionID: "refresh"})
	if !r.OK || r.Refresh == nil || !*r.Refresh {
		t.Fatalf("refresh failed: %+v", r)
	}

	// filter toggle calls set-view
	r = h.Handle(ctx, model.SlotRequest{ID: 3, Op: "action", ActionID: "filter:service", WorkspacePath: "/ws"})
	if !r.OK || called["set-view"] != 1 {
		t.Fatalf("filter toggle failed: %+v called=%+v", r, called)
	}

	// start, stop, takeover, build call trigger-item
	for _, act := range []string{"start:web", "stop:web", "takeover:web", "build:dist"} {
		r = h.Handle(ctx, model.SlotRequest{ID: 4, Op: "action", ActionID: act, WorkspacePath: "/ws"})
		if !r.OK {
			t.Fatalf("action %s failed: %+v", act, r)
		}
	}
	if called["trigger-item"] != 4 {
		t.Fatalf("expected 4 trigger-item calls, got %d", called["trigger-item"])
	}

	// open-url & reveal
	r = h.Handle(ctx, model.SlotRequest{ID: 5, Op: "action", ActionID: "open-url:web", WorkspacePath: "/ws"})
	if !r.OK || openedURL != "http://127.0.0.1:3000" {
		t.Fatalf("open-url failed: %+v url=%q", r, openedURL)
	}
	r = h.Handle(ctx, model.SlotRequest{ID: 6, Op: "action", ActionID: "reveal:dist", WorkspacePath: "/ws"})
	if !r.OK || revealedPath != "/ws/dist/app.zip" {
		t.Fatalf("reveal failed: %+v path=%q", r, revealedPath)
	}

	// ai-register & ai-fix hit daemon ai-handoff
	r = h.Handle(ctx, model.SlotRequest{ID: 7, Op: "action", ActionID: "ai-register", WorkspacePath: "/ws"})
	if !r.OK || r.Message != "已发给当前对话" {
		t.Fatalf("ai-register failed: %+v", r)
	}
	r = h.Handle(ctx, model.SlotRequest{ID: 8, Op: "action", ActionID: "ai-fix:web", WorkspacePath: "/ws"})
	if !r.OK || called["ai-handoff"] != 2 {
		t.Fatalf("ai-fix failed: %+v called=%+v", r, called)
	}
}

func TestSlotOfflineFilterToggleAndStdioLoop(t *testing.T) {
	dir := t.TempDir()
	prefs := &mockPrefs{dir: dir, prefs: model.NewEmptyUiPrefs()}
	h := NewHandler(Config{DataDir: dir, UiPrefsStore: prefs})

	input := strings.Join([]string{
		"",
		"not json",
		`{"id":1,"op":"action","actionId":"filter:delivery","workspacePath":"/ws"}`,
		`{"id":2,"op":"action","actionId":"refresh"}`,
	}, "\n") + "\n"

	var out bytes.Buffer
	if err := h.RunStdio(context.Background(), strings.NewReader(input), &out); err != nil {
		t.Fatalf("RunStdio: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 NDJSON responses, got %d: %q", len(lines), out.String())
	}
	if prefs.prefs.PtFilter == nil || *prefs.prefs.PtFilter != "delivery" {
		t.Fatalf("expected offline ptFilter updated to delivery, got %+v", prefs.prefs.PtFilter)
	}
}

func TestSlotEmptyRenderEmitsEmptyRowsArray(t *testing.T) {
	dir := t.TempDir()
	h := NewHandler(Config{
		DataDir: dir,
		GetProjectViewFn: func(context.Context, []string, string) (model.ProjectView, error) {
			v := model.ProjectView{
				Registered:    true,
				WorkspacePath: "/empty",
				DisplayName:   "Empty",
				UiPrefs:       model.NewEmptyUiPrefs(),
			}
			v.EnsureNonNil()
			return v, nil
		},
	})

	// 1. Registered project with 0 items must emit "rows":[]
	renderResp := h.Handle(context.Background(), model.SlotRequest{
		ID:            1,
		Op:            "render",
		Slot:          "overview",
		WorkspacePath: "/empty",
		Language:      "zh-CN",
	})
	rawRender, err := json.Marshal(renderResp)
	if err != nil {
		t.Fatalf("marshal render: %v", err)
	}
	var renderMap map[string]any
	if err := json.Unmarshal(rawRender, &renderMap); err != nil {
		t.Fatalf("unmarshal render: %v", err)
	}
	rowsVal, hasRows := renderMap["rows"]
	if !hasRows {
		t.Fatalf("expected rows key in empty render JSON, got %s", string(rawRender))
	}
	rowsSlice, ok := rowsVal.([]any)
	if !ok || len(rowsSlice) != 0 {
		t.Fatalf("expected rows to be empty array [], got %#v", rowsVal)
	}

	// 2. Hidden render response keeps rows/headerActions omitted
	hiddenResp := h.Handle(context.Background(), model.SlotRequest{
		ID:   2,
		Op:   "render",
		Slot: "unknown-slot",
	})
	rawHidden, err := json.Marshal(hiddenResp)
	if err != nil {
		t.Fatalf("marshal hidden: %v", err)
	}
	var hiddenMap map[string]any
	if err := json.Unmarshal(rawHidden, &hiddenMap); err != nil {
		t.Fatalf("unmarshal hidden: %v", err)
	}
	if _, hasRows := hiddenMap["rows"]; hasRows {
		t.Fatalf("expected rows omitted on hidden response, got %s", string(rawHidden))
	}
	if _, hasHA := hiddenMap["headerActions"]; hasHA {
		t.Fatalf("expected headerActions omitted on hidden response, got %s", string(rawHidden))
	}
}

func TestSlotRowsAreSingleLineCompactWithAllowedIcons(t *testing.T) {
	allowedIcons := map[string]bool{
		"folder":   true,
		"worktree": true,
		"branch":   true,
		"git":      true,
		"refresh":  true,
		"pull":     true,
		"push":     true,
		"commit":   true,
		"check":    true,
		"alert":    true,
		"sparkles": true,
		"panel":    true,
		"play":     true,
		"stop":     true,
		"external": true,
		"package":  true,
		"bolt":     true,
		"server":   true,
		"terminal": true,
		"download": true,
		"eye":      true,
		"eye-off":  true,
		"settings": true,
		"sliders":  true,
		"link":     true,
	}

	assertCompactRows := func(label string, rows []model.SlotRow) {
		t.Helper()
		for _, row := range rows {
			if len(row.Badges) != 0 {
				t.Errorf("%s row %q: expected 0 badges for single-line compact mode, got %+v", label, row.ID, row.Badges)
			}
			for _, act := range row.Actions {
				if act.Label != "" {
					t.Errorf("%s row %q action %q: expected empty Label for single-line compact mode, got %q", label, row.ID, act.ID, act.Label)
				}
				if !allowedIcons[act.Icon] {
					t.Errorf("%s row %q action %q: icon %q is not in SLOT_ALLOWED_ICONS", label, row.ID, act.ID, act.Icon)
				}
				if strings.TrimSpace(act.Tooltip) == "" {
					t.Errorf("%s row %q action %q: expected non-empty Tooltip", label, row.ID, act.ID)
				}
			}
		}
	}

	var currentView model.ProjectView
	h := NewHandler(Config{
		GetProjectViewFn: func(context.Context, []string, string) (model.ProjectView, error) {
			return currentView, nil
		},
	})
	ctx := context.Background()

	// 1. Unregistered state
	currentView = model.NewEmptyProjectView("/ws", "WS")
	unregResp := h.Handle(ctx, model.SlotRequest{ID: 1, Op: "render", Slot: "overview", Language: "zh-CN", WorkspacePath: "/ws"})
	if !unregResp.OK || len(unregResp.Rows) != 1 {
		t.Fatalf("unexpected unregistered response: %+v", unregResp)
	}
	assertCompactRows("unregistered", unregResp.Rows)

	// 2. Registered multi-root covering all service states, delivery states, and summary rows
	currentView = model.ProjectView{
		Registered:    true,
		WorkspacePath: "/ws",
		DisplayName:   "Multi",
		Repos: []model.RepoSpec{
			{ID: "web", Name: "Web"},
			{ID: "api", Name: "API", Unregistered: true},
			{ID: "hidden-repo", Name: "Hidden"},
		},
		UiPrefs: model.UiPrefs{
			SchemaVersion:        1,
			CollapsedRepos:       []string{},
			HiddenRepos:          []string{"hidden-repo"},
			HiddenItems:          []string{},
			StartupExcludedItems: []string{},
		},
		Services: []model.ServiceView{
			{ID: "svc-running", Name: "Running", Repo: strP("web"), Status: "running", ActivePort: intP(3000), ActiveURL: strP("http://127.0.0.1:3000")},
			{ID: "svc-starting", Name: "Starting", Repo: strP("web"), Status: "starting", ExpectedPort: intP(3001)},
			{ID: "svc-conflict", Name: "Conflict", Repo: strP("web"), Status: "conflict", ExpectedPort: intP(3002), ConflictOwner: strP("node")},
			{ID: "svc-error", Name: "Error", Repo: strP("web"), Status: "error", ErrorSummary: strP("boom")},
			{ID: "svc-stopped", Name: "Stopped", Repo: strP("web"), Status: "stopped", ExpectedPort: intP(3004)},
		},
		Deliveries: []model.DeliveryView{
			{ID: "del-building", Name: "Building", Repo: strP("web"), Status: "building", ArtifactPatterns: []string{}, PostActions: []model.PostActionSpec{}},
			{ID: "del-delivered", Name: "Delivered", Repo: strP("web"), Status: "delivered", Artifact: &model.ArtifactInfo{Name: "app.zip", Path: "/ws/app.zip", SizeFormatted: "2MB"}, ArtifactPatterns: []string{}, PostActions: []model.PostActionSpec{}},
			{ID: "del-error", Name: "Error", Repo: strP("web"), Status: "error", ErrorSummary: strP("failed"), ArtifactPatterns: []string{}, PostActions: []model.PostActionSpec{}},
			{ID: "del-idle", Name: "Idle", Repo: strP("web"), Status: "idle", ArtifactPatterns: []string{}, PostActions: []model.PostActionSpec{}},
		},
		OtherRunning: []model.RunningService{},
	}

	regResp := h.Handle(ctx, model.SlotRequest{ID: 2, Op: "render", Slot: "overview", Language: "zh-CN", WorkspacePath: "/ws"})
	if !regResp.OK || len(regResp.Rows) != 11 { // 5 services + 4 deliveries + hidden + unregistered
		t.Fatalf("expected 11 rows, got %d: %+v", len(regResp.Rows), regResp.Rows)
	}
	assertCompactRows("registered-zh", regResp.Rows)

	wantRowIcons := map[string]string{
		"svc-running":   "check",
		"svc-starting":  "refresh",
		"svc-conflict":  "alert",
		"svc-error":     "alert",
		"svc-stopped":   "server",
		"del-building":  "refresh",
		"del-delivered": "check",
		"del-error":     "alert",
		"del-idle":      "package",
	}
	wantActionIcons := map[string][]string{
		"svc-running":   {"external", "stop"},
		"svc-starting":  {"stop"},
		"svc-conflict":  {"bolt"},
		"svc-error":     {"sparkles", "refresh"},
		"svc-stopped":   {"play"},
		"del-building":  {},
		"del-delivered": {"folder", "refresh"},
		"del-error":     {"sparkles", "refresh"},
		"del-idle":      {"package"},
	}
	for _, row := range regResp.Rows {
		if wantIcon, ok := wantRowIcons[row.ID]; ok && row.Icon != wantIcon {
			t.Errorf("row %q icon = %q, want %q", row.ID, row.Icon, wantIcon)
		}
		if wantActs, ok := wantActionIcons[row.ID]; ok {
			if len(row.Actions) != len(wantActs) {
				t.Errorf("row %q action count = %d, want %d", row.ID, len(row.Actions), len(wantActs))
				continue
			}
			for i, want := range wantActs {
				if row.Actions[i].Icon != want {
					t.Errorf("row %q action[%d] icon = %q, want %q", row.ID, i, row.Actions[i].Icon, want)
				}
			}
		}
	}

	regRespEn := h.Handle(ctx, model.SlotRequest{ID: 3, Op: "render", Slot: "overview", Language: "en-US", WorkspacePath: "/ws"})
	if !regRespEn.OK || len(regRespEn.Rows) != 11 {
		t.Fatalf("expected 11 en rows, got %d: %+v", len(regRespEn.Rows), regRespEn.Rows)
	}
	assertCompactRows("registered-en", regRespEn.Rows)
}
