package procman

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"agy-runner/internal/model"
)

// TestHelperProcess acts as a cross-platform child process for real HTTP/exit/delivery tests.
func TestHelperProcess(t *testing.T) {
	mode := os.Getenv("PROCMAN_TEST_HELPER")
	if mode == "" {
		return
	}
	switch mode {
	case "http":
		portStr := os.Getenv("PORT")
		if portStr == "" {
			portStr = "0"
		}
		ln, err := net.Listen("tcp", "127.0.0.1:"+portStr)
		if err != nil {
			fmt.Fprintf(os.Stderr, "listen failed: %v\n", err)
			os.Exit(2)
		}
		addr := ln.Addr().(*net.TCPAddr)
		fmt.Printf("Local: http://127.0.0.1:%d/\n", addr.Port)
		mux := http.NewServeMux()
		mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			cwd, _ := os.Getwd()
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("ok:" + cwd))
		})
		_ = http.Serve(ln, mux)
	case "fail":
		code, _ := strconv.Atoi(os.Getenv("PROCMAN_EXIT_CODE"))
		if code == 0 {
			code = 3
		}
		if msg := os.Getenv("PROCMAN_STDERR"); msg != "" {
			fmt.Fprintln(os.Stderr, msg)
		}
		os.Exit(code)
	case "hang":
		time.Sleep(30 * time.Second)
	case "touch":
		target := os.Getenv("PROCMAN_TOUCH_FILE")
		if target != "" {
			_ = os.MkdirAll(filepath.Dir(target), 0o755)
			_ = os.WriteFile(target, []byte("artifact-ok"), 0o644)
		}
		fmt.Println("build finished")
	case "marker":
		target := os.Getenv("PROCMAN_MARKER_FILE")
		if target != "" {
			_ = os.WriteFile(target, []byte("stopped"), 0o644)
		}
	}
	os.Exit(0)
}

func helperCmd(testExe, mode string) string {
	if runtime.GOOS == "windows" {
		return fmt.Sprintf(`set PROCMAN_TEST_HELPER=%s&& "%s" -test.run=TestHelperProcess`, mode, testExe)
	}
	return fmt.Sprintf(`PROCMAN_TEST_HELPER=%s '%s' -test.run=TestHelperProcess`, mode, testExe)
}

func getFreePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("getFreePort: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port
}

func waitForPort(probe model.PortProber, port int, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if probe.ProbePortReady(context.Background(), model.ProbeOptions{Port: port, Protocol: "http", TimeoutMs: 250}) {
			return true
		}
		time.Sleep(50 * time.Millisecond)
	}
	return false
}

// --- Mocks ---

type mockRegistry struct {
	mu       sync.Mutex
	projects map[string]*model.Project
	getCalls map[string]int
}

func newMockRegistry() *mockRegistry {
	return &mockRegistry{
		projects: make(map[string]*model.Project),
		getCalls: make(map[string]int),
	}
}

func (r *mockRegistry) put(ws string, p *model.Project) {
	norm := normalizeWorkspacePath(ws)
	r.mu.Lock()
	defer r.mu.Unlock()
	p.WorkspacePath = norm
	r.projects[norm] = p
}

func (r *mockRegistry) DataDir() string { return "" }
func (r *mockRegistry) GetProject(ws string) *model.Project {
	norm := normalizeWorkspacePath(ws)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.getCalls[norm]++
	return r.projects[norm]
}
func (r *mockRegistry) getCount(ws string) int {
	norm := normalizeWorkspacePath(ws)
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.getCalls[norm]
}
func (r *mockRegistry) resetCounts() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.getCalls = make(map[string]int)
}
func (r *mockRegistry) RegisterProject(ws, name string, repos []model.RepoSpec, svcs []model.ServiceSpec, dels []model.DeliverySpec) (*model.Project, error) {
	return nil, nil
}
func (r *mockRegistry) UpsertService(ws string, spec model.ServiceSpec) (*model.Project, error) {
	return nil, nil
}
func (r *mockRegistry) UpsertDelivery(ws string, spec model.DeliverySpec) (*model.Project, error) {
	return nil, nil
}
func (r *mockRegistry) RemoveItem(ws, id string) (*model.Project, error) { return nil, nil }
func (r *mockRegistry) ListProjects() []model.ProjectRecord             { return nil }

type mockUiPrefs struct {
	mu    sync.Mutex
	prefs map[string]model.UiPrefs
}

func newMockUiPrefs() *mockUiPrefs {
	return &mockUiPrefs{prefs: make(map[string]model.UiPrefs)}
}

func (u *mockUiPrefs) DataDir() string { return "" }
func (u *mockUiPrefs) GetPrefs(ws string, project *model.Project) model.UiPrefs {
	return u.GetPrefsByProjectID(computeProjectID(ws), project)
}
func (u *mockUiPrefs) GetPrefsByProjectID(projectID string, project *model.Project) model.UiPrefs {
	u.mu.Lock()
	defer u.mu.Unlock()
	if p, ok := u.prefs[projectID]; ok {
		return cloneUiPrefs(p)
	}
	p := model.NewEmptyUiPrefs()
	if project != nil {
		for _, r := range project.Repos {
			if r.DefaultHidden != nil && *r.DefaultHidden {
				p.HiddenRepos = append(p.HiddenRepos, r.ID)
			}
		}
		for _, s := range project.Services {
			if s.AutoStart != nil && !*s.AutoStart {
				p.StartupExcludedItems = append(p.StartupExcludedItems, makeItemPrefKey(s.Repo, s.ID))
			}
		}
	}
	return p
}
func (u *mockUiPrefs) UpdatePrefs(ws string, patch model.UiPrefsPatch, project *model.Project) (model.UiPrefs, error) {
	return u.UpdatePrefsByProjectID(computeProjectID(ws), patch, project)
}
func (u *mockUiPrefs) UpdatePrefsByProjectID(projectID string, patch model.UiPrefsPatch, project *model.Project) (model.UiPrefs, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	p := model.NewEmptyUiPrefs()
	if patch.HiddenRepos != nil {
		p.HiddenRepos = cloneStringSlice(patch.HiddenRepos)
	}
	if patch.HiddenItems != nil {
		p.HiddenItems = cloneStringSlice(patch.HiddenItems)
	}
	if patch.StartupExcludedItems != nil {
		p.StartupExcludedItems = cloneStringSlice(patch.StartupExcludedItems)
	}
	u.prefs[projectID] = p
	return cloneUiPrefs(p), nil
}

type mockPortProbe struct {
	snapshotCalls atomic.Int32
	inspectCalls  atomic.Int32
	terminatePIDs sync.Map

	mu          sync.Mutex
	snapshot    *model.PortSnapshot
	ownerByPort map[int]model.PortOwnerInfo
}

var testURLRe = regexp.MustCompile(`https?://[^\s"'<>()]+`)

func newMockPortProbe() *mockPortProbe {
	return &mockPortProbe{
		snapshot: &model.PortSnapshot{
			Listeners: make(map[int][]model.ListenerInfo),
			Processes: make(map[int]model.ProcessInfo),
		},
		ownerByPort: make(map[int]model.PortOwnerInfo),
	}
}

func (p *mockPortProbe) Snapshot(ctx context.Context, forceFresh bool) (*model.PortSnapshot, error) {
	p.snapshotCalls.Add(1)
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.snapshot, nil
}

func (p *mockPortProbe) InspectPortOwner(ctx context.Context, port int, workspacePath string, forceFresh bool) (model.PortOwnerInfo, error) {
	p.inspectCalls.Add(1)
	p.mu.Lock()
	defer p.mu.Unlock()
	if info, ok := p.ownerByPort[port]; ok {
		return info, nil
	}
	if p.snapshot != nil {
		return defaultInspectPortOwnerFromSnapshot(p.snapshot, port, workspacePath), nil
	}
	return model.PortOwnerInfo{Occupied: false}, nil
}

func (p *mockPortProbe) ExtractURLsFromText(text string) []model.ExtractedURL {
	var out []model.ExtractedURL
	for _, raw := range testURLRe.FindAllString(text, -1) {
		raw = strings.TrimRight(raw, ".,;:!?/")
		proto := "http"
		rest := strings.TrimPrefix(raw, "http://")
		if strings.HasPrefix(raw, "https://") {
			proto = "https"
			rest = strings.TrimPrefix(raw, "https://")
		}
		if idx := strings.IndexByte(rest, '/'); idx != -1 {
			rest = rest[:idx]
		}
		colon := strings.LastIndexByte(rest, ':')
		if colon == -1 {
			continue
		}
		port, err := strconv.Atoi(rest[colon+1:])
		if err != nil || port <= 0 {
			continue
		}
		out = append(out, model.ExtractedURL{
			URL:      fmt.Sprintf("%s://localhost:%d", proto, port),
			Port:     port,
			Protocol: proto,
		})
	}
	return out
}

func (p *mockPortProbe) ProbePortReady(ctx context.Context, opts model.ProbeOptions) bool {
	if opts.Port <= 0 {
		return false
	}
	timeout := time.Duration(opts.TimeoutMs) * time.Millisecond
	if timeout <= 0 {
		timeout = 400 * time.Millisecond
	}
	if opts.Protocol == "http" || opts.Protocol == "https" {
		client := &http.Client{Timeout: timeout}
		hp := opts.HealthPath
		if hp == "" {
			hp = "/"
		}
		resp, err := client.Get(fmt.Sprintf("%s://127.0.0.1:%d%s", opts.Protocol, opts.Port, hp))
		if err != nil {
			return false
		}
		_ = resp.Body.Close()
		return true
	}
	conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", opts.Port), timeout)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

func (p *mockPortProbe) TerminatePID(ctx context.Context, pid int, graceMs int) bool {
	if pid <= 0 {
		return false
	}
	p.terminatePIDs.Store(pid, true)
	if runtime.GOOS == "windows" {
		_ = exec.Command("taskkill", "/PID", strconv.Itoa(pid), "/T", "/F").Run()
		return true
	}
	if proc, err := os.FindProcess(pid); err == nil {
		_ = proc.Kill()
	}
	return true
}

func (p *mockPortProbe) TerminatePortOwner(ctx context.Context, port int, graceMs int) bool {
	p.mu.Lock()
	info, hasOwner := p.ownerByPort[port]
	if hasOwner {
		delete(p.ownerByPort, port)
	}
	if p.snapshot != nil {
		delete(p.snapshot.Listeners, port)
	}
	p.mu.Unlock()
	if hasOwner && info.PID > 0 {
		return p.TerminatePID(ctx, info.PID, graceMs)
	}
	return true
}

type mockArtifactVerifier struct {
	verifyFn func(opts model.VerifyArtifactsOptions) model.VerifyArtifactsResult
	actionFn func(opts model.ExecuteDeliveryActionOptions) model.DeliveryActionResult
}

func (v *mockArtifactVerifier) VerifyDeliveryArtifacts(ctx context.Context, opts model.VerifyArtifactsOptions) model.VerifyArtifactsResult {
	if v.verifyFn != nil {
		return v.verifyFn(opts)
	}
	return model.VerifyArtifactsResult{OK: false, ErrorSummary: "未产出新文件", Artifacts: []model.ArtifactInfo{}}
}

func (v *mockArtifactVerifier) ExecuteDeliveryAction(ctx context.Context, opts model.ExecuteDeliveryActionOptions, previewer model.StaticPreviewer) model.DeliveryActionResult {
	if v.actionFn != nil {
		return v.actionFn(opts)
	}
	return model.DeliveryActionResult{OK: true, Message: "ok:" + opts.Kind}
}

type mockPreviewer struct {
	closed atomic.Int32
}

func (p *mockPreviewer) EnsurePreviewServer(rootDir string) (model.PreviewInfo, error) {
	return model.PreviewInfo{URL: "http://127.0.0.1:9999", Port: 9999, RootDir: rootDir}, nil
}
func (p *mockPreviewer) ListPreviews() []model.PreviewInfo { return []model.PreviewInfo{} }
func (p *mockPreviewer) CloseAll() error {
	p.closed.Add(1)
	return nil
}

// --- Tests ---

func TestSingleSnapshotForMultiRootView(t *testing.T) {
	tmp := t.TempDir()
	reg := newMockRegistry()
	prefs := newMockUiPrefs()
	probe := newMockPortProbe()

	roots := make([]string, 6)
	port := 40000
	for i := 0; i < 6; i++ {
		ws := filepath.Join(tmp, fmt.Sprintf("root-%d", i))
		_ = os.MkdirAll(ws, 0o755)
		roots[i] = ws

		svcCount := 2
		if i < 3 {
			svcCount = 3 // total = 3*3 + 3*2 = 15 services
		}
		svcs := make([]model.ServiceSpec, svcCount)
		for j := 0; j < svcCount; j++ {
			port++
			p := port
			svcs[j] = model.ServiceSpec{
				ID:           fmt.Sprintf("svc-%d", j),
				Name:         fmt.Sprintf("Service %d-%d", i, j),
				Command:      "echo ok",
				ExpectedPort: &p,
			}
			// Mark first service of root-0 as same-project running and root-1 as conflict
			if i == 0 && j == 0 {
				probe.snapshot.Listeners[p] = []model.ListenerInfo{{Port: p, PID: 1001}}
				probe.snapshot.Processes[1001] = model.ProcessInfo{PID: 1001, Name: "node", Cwd: normalizeWorkspacePath(ws)}
			}
			if i == 1 && j == 0 {
				probe.snapshot.Listeners[p] = []model.ListenerInfo{{Port: p, PID: 1002}}
				probe.snapshot.Processes[1002] = model.ProcessInfo{PID: 1002, Name: "python", Cwd: filepath.Join(tmp, "unrelated")}
			}
		}
		reg.put(ws, &model.Project{
			ProjectID:   computeProjectID(ws),
			DisplayName: fmt.Sprintf("Root %d", i),
			Services:    svcs,
			Deliveries:  []model.DeliverySpec{},
		})
	}

	pm := New(Options{Registry: reg, UiPrefs: prefs, PortProbe: probe})
	reg.resetCounts()
	probe.snapshotCalls.Store(0)
	probe.inspectCalls.Store(0)

	view, err := pm.GetMultiRootProjectView(context.Background(), roots)
	if err != nil {
		t.Fatalf("GetMultiRootProjectView: %v", err)
	}
	if !view.MultiRoot || !view.Registered {
		t.Fatalf("expected multiRoot=true registered=true, got %+v", view)
	}
	if len(view.Services) != 15 {
		t.Fatalf("expected 15 services, got %d", len(view.Services))
	}
	if got := probe.snapshotCalls.Load(); got != 1 {
		t.Fatalf("expected Snapshot called ONCE across 6 roots / 15 services, got %d", got)
	}
	if got := probe.inspectCalls.Load(); got != 0 {
		t.Fatalf("expected InspectPortOwner called 0 times during view build, got %d", got)
	}
	for _, ws := range roots {
		if c := reg.getCount(ws); c != 1 {
			t.Fatalf("expected Registry.GetProject called once for %s, got %d", ws, c)
		}
	}

	// Verify collision-safe IDs: svc-0 appears across all 6 roots
	if view.Services[0].ID != "root-0:svc-0" || view.Services[0].RawID != "svc-0" {
		t.Fatalf("unexpected scoped ID: %+v", view.Services[0])
	}
	if view.Services[0].Status != "running" || !view.Services[0].External {
		t.Fatalf("expected root-0:svc-0 adopted external running, got %+v", view.Services[0])
	}
	// root-1:svc-0 should be conflict
	foundConflict := false
	for _, s := range view.Services {
		if s.ID == "root-1:svc-0" {
			foundConflict = true
			if s.Status != "conflict" || s.ConflictKind == nil || *s.ConflictKind != "process" {
				t.Fatalf("expected root-1:svc-0 conflict/process, got %+v", s)
			}
		}
	}
	if !foundConflict {
		t.Fatal("root-1:svc-0 not found")
	}

	// Verify JSON has no null arrays
	raw, err := json.Marshal(view)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(raw), `"deliveries":null`) || strings.Contains(string(raw), `"otherRunning":null`) {
		t.Fatalf("unexpected null slice in view JSON: %s", string(raw))
	}
}

func TestRealHTTPStartDriftedStopAndFailure(t *testing.T) {
	testExe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "proj")
	_ = os.MkdirAll(ws, 0o755)

	expectedPort := getFreePort(t)
	driftedPort := getFreePort(t)
	brokenPort := getFreePort(t)
	markerFile := filepath.Join(tmp, "stopped.marker")
	stopCmd := fmt.Sprintf(`echo stopped > "%s"`, markerFile)
	if runtime.GOOS != "windows" {
		stopCmd = fmt.Sprintf(`echo stopped > '%s'`, markerFile)
	}

	reg := newMockRegistry()
	probe := newMockPortProbe()
	reg.put(ws, &model.Project{
		ProjectID:   computeProjectID(ws),
		DisplayName: "PM Test",
		Services: []model.ServiceSpec{
			{
				ID:           "web",
				Name:         "Web Server",
				Command:      helperCmd(testExe, "http"),
				ExpectedPort: &expectedPort,
				Protocol:     "http",
				StopCommand:  stopCmd,
				Env:          map[string]string{"PORT": strconv.Itoa(driftedPort)},
			},
			{
				ID:           "broken",
				Name:         "Broken Server",
				Command:      helperCmd(testExe, "fail"),
				ExpectedPort: &brokenPort,
				Env:          map[string]string{"PROCMAN_EXIT_CODE": "3", "PROCMAN_STDERR": "boom-stderr-line"},
			},
		},
		Deliveries: []model.DeliverySpec{},
	})

	var changeCount atomic.Int32
	pm := New(Options{
		Registry:         reg,
		UiPrefs:          newMockUiPrefs(),
		PortProbe:        probe,
		ReadinessTimeout: 6 * time.Second,
		PollInterval:     80 * time.Millisecond,
		SkipLoginShell:   true,
		OnChange:         func(string) { changeCount.Add(1) },
	})
	t.Cleanup(func() { _ = pm.Dispose(context.Background()) })

	started, err := pm.StartService(context.Background(), ws, "web", model.StartServiceOptions{})
	if err != nil {
		t.Fatalf("StartService web: %v", err)
	}
	if started.Status != "running" {
		t.Fatalf("expected running, got %+v (tail: %s)", started, pm.GetTailOutput(ws, "web"))
	}
	if started.ActivePort == nil || *started.ActivePort != driftedPort {
		t.Fatalf("expected activePort=%d, got %+v", driftedPort, started.ActivePort)
	}
	if started.ActiveURL == nil || *started.ActiveURL != fmt.Sprintf("http://localhost:%d", driftedPort) {
		t.Fatalf("unexpected activeUrl: %v", started.ActiveURL)
	}
	if started.DriftedFromPort == nil || *started.DriftedFromPort != expectedPort {
		t.Fatalf("expected driftedFromPort=%d, got %v", expectedPort, started.DriftedFromPort)
	}
	if !probe.ProbePortReady(context.Background(), model.ProbeOptions{Port: driftedPort, Protocol: "http", TimeoutMs: 500}) {
		t.Fatal("expected drifted port to respond to HTTP")
	}

	// Stop cleanly and verify stopCommand ran
	stopped, err := pm.StopService(context.Background(), ws, "web")
	if err != nil {
		t.Fatalf("StopService web: %v", err)
	}
	if stopped.Status != "stopped" {
		t.Fatalf("expected stopped, got %+v", stopped)
	}
	if _, err := os.Stat(markerFile); err != nil {
		t.Fatalf("expected stopCommand marker file to exist: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if !probe.ProbePortReady(context.Background(), model.ProbeOptions{Port: driftedPort, Protocol: "http", TimeoutMs: 150}) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if probe.ProbePortReady(context.Background(), model.ProbeOptions{Port: driftedPort, Protocol: "http", TimeoutMs: 150}) {
		t.Fatal("expected drifted port to be closed after StopService")
	}

	// Broken service captures tail output and concise errorSummary
	broken, err := pm.StartService(context.Background(), ws, "broken", model.StartServiceOptions{})
	if err != nil {
		t.Fatalf("StartService broken: %v", err)
	}
	if broken.Status != "error" {
		t.Fatalf("expected error, got %+v", broken)
	}
	if broken.ErrorSummary == nil || *broken.ErrorSummary != "启动失败 (3)" {
		t.Fatalf("expected 启动失败 (3), got %v", broken.ErrorSummary)
	}
	if tail := pm.GetTailOutput(ws, "broken"); !strings.Contains(tail, "boom-stderr-line") {
		t.Fatalf("expected boom-stderr-line in tail, got %q", tail)
	}
	snap := pm.GetRuntimeSnapshot(ws, "broken")
	if snap == nil || snap.ExitCode == nil || *snap.ExitCode != 3 {
		t.Fatalf("expected exitCode=3 in snapshot, got %+v", snap)
	}
	if changeCount.Load() == 0 {
		t.Fatal("expected OnChange callback to fire")
	}
}

func TestAdoptSameProjectAndConflictResolution(t *testing.T) {
	testExe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "proj-a")
	_ = os.MkdirAll(ws, 0o755)
	port := getFreePort(t)

	reg := newMockRegistry()
	probe := newMockPortProbe()
	reg.put(ws, &model.Project{
		ProjectID:   computeProjectID(ws),
		DisplayName: "Project A",
		Services: []model.ServiceSpec{
			{
				ID:           "api",
				Name:         "API",
				Command:      helperCmd(testExe, "http"),
				ExpectedPort: &port,
				Protocol:     "http",
				Env:          map[string]string{"PORT": strconv.Itoa(port)},
			},
		},
	})

	pm := New(Options{
		Registry:         reg,
		UiPrefs:          newMockUiPrefs(),
		PortProbe:        probe,
		ReadinessTimeout: 5 * time.Second,
		PollInterval:     60 * time.Millisecond,
		SkipLoginShell:   true,
	})
	t.Cleanup(func() { _ = pm.Dispose(context.Background()) })

	// 1) Same-project external process -> adopt
	probe.ownerByPort[port] = model.PortOwnerInfo{
		Occupied: true,
		Relation: "same-project",
		PID:      4242,
		Command:  "node",
		Cwd:      normalizeWorkspacePath(ws),
	}
	adopted, err := pm.StartService(context.Background(), ws, "api", model.StartServiceOptions{})
	if err != nil {
		t.Fatalf("adopt StartService: %v", err)
	}
	if adopted.Status != "running" || !adopted.External || adopted.ExternalPID == nil || *adopted.ExternalPID != 4242 {
		t.Fatalf("expected adopted external running PID 4242, got %+v", adopted)
	}

	// Stop adopted service clears state
	_, _ = pm.StopService(context.Background(), ws, "api")

	// 2) Sibling worktree conflict
	probe.mu.Lock()
	probe.ownerByPort[port] = model.PortOwnerInfo{
		Occupied: true,
		Relation: "sibling-worktree",
		PID:      5555,
		Command:  "node",
		Cwd:      filepath.Join(tmp, "proj-a-wt"),
	}
	probe.mu.Unlock()

	wtConflict, err := pm.StartService(context.Background(), ws, "api", model.StartServiceOptions{})
	if err != nil {
		t.Fatalf("wt conflict: %v", err)
	}
	if wtConflict.Status != "conflict" || wtConflict.ConflictKind == nil || *wtConflict.ConflictKind != "worktree" {
		t.Fatalf("expected conflict/worktree, got %+v", wtConflict)
	}

	// 3) Other-process conflict -> ForceReleasePort takeover
	probe.mu.Lock()
	probe.ownerByPort[port] = model.PortOwnerInfo{
		Occupied: true,
		Relation: "other-process",
		PID:      6666,
		Command:  "python3",
	}
	probe.mu.Unlock()

	procConflict, _ := pm.StartService(context.Background(), ws, "api", model.StartServiceOptions{})
	if procConflict.Status != "conflict" || procConflict.ConflictKind == nil || *procConflict.ConflictKind != "process" {
		t.Fatalf("expected conflict/process, got %+v", procConflict)
	}

	takenOver, err := pm.StartService(context.Background(), ws, "api", model.StartServiceOptions{ForceReleasePort: true})
	if err != nil {
		t.Fatalf("ForceReleasePort StartService: %v", err)
	}
	if takenOver.Status != "running" || takenOver.External || takenOver.ActivePort == nil || *takenOver.ActivePort != port {
		t.Fatalf("expected running takeover on %d, got %+v", port, takenOver)
	}
	if !waitForPort(probe, port, 2*time.Second) {
		t.Fatal("expected takeover server to be reachable")
	}
}

func TestDependsOnCycleAndReadinessTimeout(t *testing.T) {
	testExe, _ := os.Executable()
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "deps")
	_ = os.MkdirAll(ws, 0o755)
	port := getFreePort(t)

	reg := newMockRegistry()
	probe := newMockPortProbe()
	reg.put(ws, &model.Project{
		ProjectID: computeProjectID(ws),
		Services: []model.ServiceSpec{
			{ID: "a", Name: "A", Command: "echo a", DependsOn: []string{"b"}},
			{ID: "b", Name: "B", Command: "echo b", DependsOn: []string{"a"}},
			{ID: "hang", Name: "Hang", Command: helperCmd(testExe, "hang"), ExpectedPort: &port, Protocol: "http"},
		},
	})

	pm := New(Options{
		Registry:         reg,
		UiPrefs:          newMockUiPrefs(),
		PortProbe:        probe,
		ReadinessTimeout: 450 * time.Millisecond,
		PollInterval:     80 * time.Millisecond,
		SkipLoginShell:   true,
	})
	t.Cleanup(func() { _ = pm.Dispose(context.Background()) })

	if _, err := pm.StartService(context.Background(), ws, "a", model.StartServiceOptions{}); err == nil || !strings.Contains(err.Error(), "Circular") {
		t.Fatalf("expected circular dependency error, got %v", err)
	}

	timedOut, err := pm.StartService(context.Background(), ws, "hang", model.StartServiceOptions{})
	if err != nil {
		t.Fatalf("hang StartService: %v", err)
	}
	if timedOut.Status != "error" || timedOut.ErrorSummary == nil || *timedOut.ErrorSummary != "探针超时" {
		t.Fatalf("expected error/探针超时, got %+v", timedOut)
	}
}

func TestControlScopeAndMultiRootScope(t *testing.T) {
	testExe, _ := os.Executable()
	tmp := t.TempDir()
	ws1 := filepath.Join(tmp, "ws-multi")
	ws2 := filepath.Join(tmp, "ws-other")
	_ = os.MkdirAll(ws1, 0o755)
	_ = os.MkdirAll(ws2, 0o755)

	pWeb := getFreePort(t)
	pManual := getFreePort(t)
	pHiddenItem := getFreePort(t)
	pApi := getFreePort(t)
	pDocs := getFreePort(t)
	pConflict := getFreePort(t)
	pOther := getFreePort(t)

	hiddenTrue := true
	autoFalse := false

	reg := newMockRegistry()
	prefs := newMockUiPrefs()
	probe := newMockPortProbe()
	probe.ownerByPort[pConflict] = model.PortOwnerInfo{Occupied: true, Relation: "other-process", PID: 7777, Command: "blocker"}

	proj1 := &model.Project{
		ProjectID:   computeProjectID(ws1),
		DisplayName: "Scope App",
		Repos: []model.RepoSpec{
			{ID: "web", Name: "web", Path: "."},
			{ID: "api", Name: "api", Path: "."},
			{ID: "docs", Name: "docs", Path: ".", DefaultHidden: &hiddenTrue},
			{ID: "broken", Name: "broken", Path: ".", DefaultHidden: &hiddenTrue},
		},
		Services: []model.ServiceSpec{
			{ID: "web-dev", Repo: "web", Name: "Web Dev", Command: helperCmd(testExe, "http"), ExpectedPort: &pWeb, Protocol: "http", Env: map[string]string{"PORT": strconv.Itoa(pWeb)}},
			{ID: "storybook", Repo: "web", Name: "Storybook", Command: helperCmd(testExe, "http"), ExpectedPort: &pManual, Protocol: "http", AutoStart: &autoFalse, Env: map[string]string{"PORT": strconv.Itoa(pManual)}},
			{ID: "hidden-helper", Repo: "web", Name: "Hidden Helper", Command: helperCmd(testExe, "http"), ExpectedPort: &pHiddenItem, Protocol: "http", Env: map[string]string{"PORT": strconv.Itoa(pHiddenItem)}},
			{ID: "api-srv", Repo: "api", Name: "API", Command: helperCmd(testExe, "http"), ExpectedPort: &pApi, Protocol: "http", Env: map[string]string{"PORT": strconv.Itoa(pApi)}},
			{ID: "docs-dev", Repo: "docs", Name: "Docs", Command: helperCmd(testExe, "http"), ExpectedPort: &pDocs, Protocol: "http", Env: map[string]string{"PORT": strconv.Itoa(pDocs)}},
			{ID: "crash-svc", Repo: "broken", Name: "Crasher", Command: helperCmd(testExe, "fail"), Env: map[string]string{"PROCMAN_EXIT_CODE": "2", "PROCMAN_STDERR": "BOOT_FAIL_MARKER_1"}},
			{ID: "conflict-svc", Repo: "broken", Name: "Conflict", Command: helperCmd(testExe, "http"), ExpectedPort: &pConflict, Protocol: "http", Env: map[string]string{"PORT": strconv.Itoa(pConflict)}},
		},
	}
	reg.put(ws1, proj1)
	reg.put(ws2, &model.Project{
		ProjectID:   computeProjectID(ws2),
		DisplayName: "Other WS",
		Services: []model.ServiceSpec{
			{ID: "other-web", Name: "Other Web", Command: helperCmd(testExe, "http"), ExpectedPort: &pOther, Protocol: "http", Env: map[string]string{"PORT": strconv.Itoa(pOther)}},
		},
	})

	_, _ = prefs.UpdatePrefs(ws1, model.UiPrefsPatch{
		HiddenRepos:          []string{"docs", "broken"},
		HiddenItems:          []string{"web:hidden-helper"},
		StartupExcludedItems: []string{"web:storybook"},
	}, proj1)

	pm := New(Options{
		Registry:         reg,
		UiPrefs:          prefs,
		PortProbe:        probe,
		ReadinessTimeout: 5 * time.Second,
		PollInterval:     80 * time.Millisecond,
		SkipLoginShell:   true,
	})
	t.Cleanup(func() { _ = pm.Dispose(context.Background()) })

	// 1) start_visible starts web-dev & api-srv, skips storybook (1)
	startVis, err := pm.ControlScope(context.Background(), ws1, model.ControlScopeOptions{Action: "start_visible"})
	if err != nil {
		t.Fatalf("start_visible: %v", err)
	}
	if !startVis.OK || len(startVis.Affected) != 2 || startVis.SkippedCount != 1 {
		t.Fatalf("unexpected start_visible: %+v", startVis)
	}

	// 2) start_repos on hidden repo docs
	startDocs, err := pm.ControlScope(context.Background(), ws1, model.ControlScopeOptions{Action: "start_repos", RepoIDs: []string{"docs"}})
	if err != nil || len(startDocs.Affected) != 1 || startDocs.Affected[0].Status != "running" {
		t.Fatalf("unexpected start_repos docs: %+v err=%v", startDocs, err)
	}

	// 3) stop_visible leaves docs-dev running
	stopVis, _ := pm.ControlScope(context.Background(), ws1, model.ControlScopeOptions{Action: "stop_visible"})
	if stopVis.StoppedCount != 2 {
		t.Fatalf("expected stoppedCount=2, got %d", stopVis.StoppedCount)
	}

	// 4) restart_repos on api, then stop_hidden stops docs-dev
	_, _ = pm.ControlScope(context.Background(), ws1, model.ControlScopeOptions{Action: "restart_repos", RepoIDs: []string{"api"}})
	stopHidden, _ := pm.ControlScope(context.Background(), ws1, model.ControlScopeOptions{Action: "stop_hidden"})
	if stopHidden.StoppedCount != 1 {
		t.Fatalf("expected stop_hidden stoppedCount=1, got %d", stopHidden.StoppedCount)
	}

	// 5) start_repos on broken attaches tailOutput on error and conflict
	brokenRes, _ := pm.ControlScope(context.Background(), ws1, model.ControlScopeOptions{Action: "start_repos", RepoIDs: []string{"broken"}})
	var sawCrash, sawConflict bool
	for _, s := range brokenRes.Affected {
		if s.ID == "crash-svc" {
			sawCrash = true
			if s.Status != "error" || !strings.Contains(s.TailOutput, "BOOT_FAIL_MARKER_1") {
				t.Fatalf("expected crash tailOutput, got %+v", s)
			}
		}
		if s.ID == "conflict-svc" {
			sawConflict = true
			if s.Status != "conflict" {
				t.Fatalf("expected conflict, got %+v", s)
			}
		}
	}
	if !sawCrash || !sawConflict {
		t.Fatalf("missing crash/conflict items: %+v", brokenRes.Affected)
	}

	// 6) stop_all_global across ws1 and ws2
	_, _ = pm.StartService(context.Background(), ws2, "other-web", model.StartServiceOptions{})
	if running := pm.GetGlobalRunning(nil); len(running) != 2 {
		t.Fatalf("expected 2 global running services, got %d", len(running))
	}
	stopGlobal, _ := pm.ControlScope(context.Background(), ws1, model.ControlScopeOptions{Action: "stop_all_global"})
	if stopGlobal.StoppedCount != 2 || len(pm.GetGlobalRunning(nil)) != 0 {
		t.Fatalf("expected stop_all_global stopped 2, got %+v", stopGlobal)
	}

	// 7) ControlMultiRootScope start_all & stop_all
	mrRes, err := pm.ControlMultiRootScope(context.Background(), []string{ws2}, model.ControlScopeOptions{Action: "start_all"})
	if err != nil || len(mrRes.Affected) != 1 || mrRes.Affected[0].Status != "running" {
		t.Fatalf("ControlMultiRootScope start_all: %+v err=%v", mrRes, err)
	}
	mrStop, err := pm.ControlMultiRootScope(context.Background(), []string{ws2}, model.ControlScopeOptions{Action: "stop_all"})
	if err != nil || mrStop.StoppedCount != 1 {
		t.Fatalf("ControlMultiRootScope stop_all: %+v err=%v", mrStop, err)
	}
}

func TestRunDeliveryAndActions(t *testing.T) {
	testExe, _ := os.Executable()
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "del-ws")
	_ = os.MkdirAll(ws, 0o755)
	artifactPath := filepath.Join(ws, "dist", "app.bin")

	reg := newMockRegistry()
	preview := &mockPreviewer{}
	verifier := &mockArtifactVerifier{
		verifyFn: func(opts model.VerifyArtifactsOptions) model.VerifyArtifactsResult {
			if _, err := os.Stat(artifactPath); err == nil {
				return model.VerifyArtifactsResult{
					OK: true,
					Primary: &model.ArtifactInfo{
						Name:          "app.bin",
						Path:          artifactPath,
						RelativePath:  "dist/app.bin",
						SizeBytes:     11,
						SizeFormatted: "11 B",
					},
					Artifacts: []model.ArtifactInfo{{Name: "app.bin", Path: artifactPath}},
				}
			}
			return model.VerifyArtifactsResult{OK: false, ErrorSummary: "未产出新文件", Artifacts: []model.ArtifactInfo{}}
		},
	}

	reg.put(ws, &model.Project{
		ProjectID:   computeProjectID(ws),
		DisplayName: "Delivery App",
		Deliveries: []model.DeliverySpec{
			{
				ID:               "build-ok",
				Name:             "Build OK",
				Command:          helperCmd(testExe, "touch"),
				ArtifactPatterns: []string{"dist/*.bin"},
				Env:              map[string]string{"PROCMAN_TOUCH_FILE": artifactPath},
				PostActions: []model.PostActionSpec{
					{ID: "preview", Label: "预览", Kind: "preview_static", Target: "dist"},
				},
			},
			{
				ID:               "build-fail",
				Name:             "Build Fail",
				Command:          helperCmd(testExe, "fail"),
				ArtifactPatterns: []string{"dist/*.bin"},
			},
		},
	})

	pm := New(Options{
		Registry:         reg,
		UiPrefs:          newMockUiPrefs(),
		PortProbe:        newMockPortProbe(),
		ArtifactVerifier: verifier,
		StaticPreview:    preview,
		SkipLoginShell:   true,
	})

	okView, err := pm.RunDelivery(context.Background(), ws, "build-ok")
	if err != nil {
		t.Fatalf("RunDelivery ok: %v", err)
	}
	if okView.Status != "delivered" || okView.Artifact == nil || okView.Artifact.Name != "app.bin" || okView.DurationText == nil {
		t.Fatalf("unexpected delivered view: %+v", okView)
	}

	actRes, err := pm.RunDeliveryAction(context.Background(), ws, "build-ok", model.DeliveryActionOptions{PostActionID: "preview"})
	if err != nil || !actRes.OK || actRes.Message != "ok:preview_static" {
		t.Fatalf("unexpected RunDeliveryAction: %+v err=%v", actRes, err)
	}

	missRes, err := pm.RunDeliveryAction(context.Background(), ws, "build-ok", model.DeliveryActionOptions{PostActionID: "missing"})
	if err != nil || missRes.OK || !strings.Contains(missRes.Error, "not found") {
		t.Fatalf("expected missing post action error, got %+v err=%v", missRes, err)
	}

	failView, err := pm.RunDelivery(context.Background(), ws, "build-fail")
	if err != nil {
		t.Fatalf("RunDelivery fail: %v", err)
	}
	if failView.Status != "error" || failView.ErrorSummary == nil || *failView.ErrorSummary != "打包失败" {
		t.Fatalf("expected error/打包失败, got %+v", failView)
	}

	if err := pm.Dispose(context.Background()); err != nil {
		t.Fatalf("Dispose: %v", err)
	}
	if preview.closed.Load() != 1 {
		t.Fatalf("expected preview.CloseAll called once, got %d", preview.closed.Load())
	}
}

func TestRingBufferLimitsAndUTF8Safety(t *testing.T) {
	buf := newRingBuffer(80, 16*1024)
	for i := 0; i < 120; i++ {
		buf.Append(fmt.Sprintf("line-%03d\n", i))
	}
	lines := strings.Split(buf.Read(), "\n")
	if len(lines) > 80 {
		t.Fatalf("expected <= 80 lines, got %d", len(lines))
	}
	if got := tailLines(buf.Read(), 10); len(strings.Split(got, "\n")) != 10 {
		t.Fatalf("expected 10 tail lines, got %q", got)
	}

	// UTF-8 safety when truncating > 16KB of multi-byte text
	buf.Clear()
	chunk := strings.Repeat("中文日志🚀", 200)
	for i := 0; i < 20; i++ {
		buf.Append(chunk)
	}
	out := buf.Read()
	if len(out) > 16*1024 {
		t.Fatalf("expected <= 16KB, got %d bytes", len(out))
	}
	if !utf8.ValidString(out) {
		t.Fatal("ringBuffer produced invalid UTF-8 after byte truncation")
	}
}

func TestFormatDuration(t *testing.T) {
	cases := []struct {
		ms   int64
		want string
	}{
		{-1, ""},
		{42, "42ms"},
		{999, "999ms"},
		{1000, "1.0s"},
		{14200, "14.2s"},
		{65000, "1m 5s"},
	}
	for _, tc := range cases {
		if got := formatDuration(tc.ms); got != tc.want {
			t.Errorf("formatDuration(%d) = %q, want %q", tc.ms, got, tc.want)
		}
	}
}
