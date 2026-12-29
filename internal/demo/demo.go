package demo

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"agy-runner/internal/model"
)

// DefaultScenarioID is the default demo scenario.
const DefaultScenarioID = "daily"

var scenarios = []model.DemoScenarioInfo{
	{ID: "unregistered", Label: "未注册"},
	{ID: "daily", Label: "日常"},
	{ID: "wild-and-conflict", Label: "冲突"},
	{ID: "error-self-heal", Label: "自愈"},
	{ID: "worktree-global", Label: "工作树"},
	{ID: "multi-repo", Label: "多仓库"},
}

var validScenarioIDs = map[string]bool{
	"unregistered":      true,
	"daily":             true,
	"wild-and-conflict": true,
	"error-self-heal":   true,
	"worktree-global":   true,
	"multi-repo":        true,
}

var demoTailLogs = map[string]string{
	"web": strings.Join([]string{
		"vite v6.1.0 dev server starting...",
		`Error: Cannot find module "./config/runtime.mjs" imported from src/main.ts`,
		"ELIFECYCLE Command failed with exit code 1.",
	}, "\n"),
	"api": strings.Join([]string{
		"Listening on unix socket /tmp/api-dev.sock",
		"WARN: PORT env not set, TCP 127.0.0.1:3000 never opened",
		"Probe timeout after 25000ms on http://127.0.0.1:3000/health",
	}, "\n"),
	"dmg": strings.Join([]string{
		"vite build completed in 6.4s",
		"Skipped hdiutil step because signing identity is empty",
		"Artifact verifier: no matching dist/*.dmg newer than build start",
	}, "\n"),
}

// Options configures a demo Controller.
type Options struct {
	OnChange        func(reason string)
	InitialScenario string
}

// Controller implements model.DemoController.
type Controller struct {
	mu             sync.Mutex
	onChange       func(reason string)
	fixtures       map[string]*model.ProjectView
	activeScenario string
	timers         map[uint64]*time.Timer
	nextTimerID    uint64
	generation     uint64
	disposed       bool
}

var _ model.DemoController = (*Controller)(nil)

// New constructs a new in-memory demo Controller.
func New(opts Options) *Controller {
	return &Controller{
		onChange:       opts.OnChange,
		fixtures:       createScenarioFixtures(),
		activeScenario: NormalizeScenarioID(opts.InitialScenario),
		timers:         make(map[uint64]*time.Timer),
	}
}

// NormalizeScenarioID returns scenarioID if valid, otherwise DefaultScenarioID.
func NormalizeScenarioID(scenarioID string) string {
	if validScenarioIDs[scenarioID] {
		return scenarioID
	}
	return DefaultScenarioID
}

func strPtr(s string) *string { return &s }
func intPtr(n int) *int       { return &n }
func i64Ptr(n int64) *int64   { return &n }
func boolPtr(b bool) *bool    { return &b }

func nowISO() string {
	return time.Now().UTC().Format(time.RFC3339Nano)
}

func nowMs() float64 {
	return float64(time.Now().UnixMilli())
}

func cloneView(v *model.ProjectView) model.ProjectView {
	if v == nil {
		return model.NewEmptyProjectView("", "")
	}
	data, err := json.Marshal(v)
	if err != nil {
		cp := *v
		cp.EnsureNonNil()
		return cp
	}
	var out model.ProjectView
	if err := json.Unmarshal(data, &out); err != nil {
		cp := *v
		cp.EnsureNonNil()
		return cp
	}
	out.EnsureNonNil()
	return out
}

func dedupeStrings(values []string) []string {
	if len(values) == 0 {
		return []string{}
	}
	seen := make(map[string]bool, len(values))
	out := make([]string, 0, len(values))
	for _, v := range values {
		trimmed := strings.TrimSpace(v)
		if trimmed == "" || seen[trimmed] {
			continue
		}
		seen[trimmed] = true
		out = append(out, trimmed)
	}
	return out
}

func contains(list []string, target string) bool {
	for _, s := range list {
		if s == target {
			return true
		}
	}
	return false
}

func makeItemKey(repoID *string, itemID string) string {
	if repoID != nil && *repoID != "" {
		return *repoID + ":" + itemID
	}
	return itemID
}

func createEmptyUiPrefs(overrides *model.UiPrefs) model.UiPrefs {
	p := model.UiPrefs{
		SchemaVersion:        1,
		UpdatedAt:            strPtr(nowISO()),
		CollapsedRepos:       []string{},
		HiddenRepos:          []string{},
		HiddenItems:          []string{},
		StartupExcludedItems: []string{},
	}
	if overrides != nil {
		p.CollapsedRepos = dedupeStrings(overrides.CollapsedRepos)
		p.HiddenRepos = dedupeStrings(overrides.HiddenRepos)
		p.HiddenItems = dedupeStrings(overrides.HiddenItems)
		p.StartupExcludedItems = dedupeStrings(overrides.StartupExcludedItems)
		if overrides.PtFilter != nil && (*overrides.PtFilter == "service" || *overrides.PtFilter == "delivery") {
			p.PtFilter = strPtr(*overrides.PtFilter)
		}
	}
	return p
}

func createScenarioFixtures() map[string]*model.ProjectView {
	ts := nowISO()
	ms := nowMs()
	return map[string]*model.ProjectView{
		"unregistered": {
			Registered:    false,
			WorkspacePath: "/Users/demo/new-app",
			DisplayName:   "new-app",
			GitBranch:     strPtr("main"),
			IsWorktree:    false,
			Repos:         []model.RepoSpec{},
			UiPrefs:       createEmptyUiPrefs(nil),
			Services:      []model.ServiceView{},
			Deliveries:    []model.DeliveryView{},
			OtherRunning:  []model.RunningService{},
		},
		"daily": {
			Registered:    true,
			WorkspacePath: "/Users/demo/studio-app",
			DisplayName:   "studio-app",
			GitBranch:     strPtr("main"),
			IsWorktree:    false,
			Repos:         []model.RepoSpec{},
			UiPrefs:       createEmptyUiPrefs(nil),
			Services: []model.ServiceView{
				{
					ID:              "web",
					Name:            "Web 前端",
					Command:         "pnpm dev",
					Cwd:             strPtr("."),
					ExpectedPort:    intPtr(5173),
					Protocol:        strPtr("http"),
					StopCommand:     strPtr(""),
					AutoStart:       true,
					Status:          "running",
					ActivePort:      intPtr(5174),
					ActiveURL:       strPtr("http://localhost:5174"),
					DriftedFromPort: intPtr(5173),
					External:        false,
				},
				{
					ID:           "api",
					Name:         "API 服务",
					Command:      "node src/server.mjs",
					Cwd:          strPtr("."),
					ExpectedPort: intPtr(3000),
					Protocol:     strPtr("http"),
					StopCommand:  strPtr(""),
					AutoStart:    true,
					Status:       "stopped",
				},
			},
			Deliveries: []model.DeliveryView{
				{
					ID:               "dmg",
					Name:             "桌面端 DMG",
					Command:          "pnpm build:dmg",
					Cwd:              strPtr("."),
					ArtifactPatterns: []string{"dist/*.dmg"},
					Status:           "delivered",
					DurationMs:       i64Ptr(14200),
					DurationText:     strPtr("14.2s"),
					FinishedAt:       strPtr(ts),
					Artifact: &model.ArtifactInfo{
						Name:          "AGY-Runner-0.1.0.dmg",
						Path:          "/Users/demo/studio-app/dist/AGY-Runner-0.1.0.dmg",
						RelativePath:  "dist/AGY-Runner-0.1.0.dmg",
						SizeBytes:     40265318,
						SizeFormatted: "38.4 MB",
						MtimeMs:       ms,
						IsAppBundle:   false,
					},
					PostActions: []model.PostActionSpec{
						{ID: "install-app", Label: "安装", Kind: "install_macos_app"},
					},
				},
				{
					ID:               "site",
					Name:             "静态站",
					Command:          "pnpm build",
					Cwd:              strPtr("."),
					ArtifactPatterns: []string{"dist/**"},
					Status:           "idle",
					PostActions: []model.PostActionSpec{
						{ID: "preview-dist", Label: "预览", Kind: "preview_static", Target: "dist"},
					},
				},
			},
			OtherRunning: []model.RunningService{},
		},
		"wild-and-conflict": {
			Registered:    true,
			WorkspacePath: "/Users/demo/studio-app",
			DisplayName:   "studio-app",
			GitBranch:     strPtr("main"),
			IsWorktree:    false,
			Repos:         []model.RepoSpec{},
			UiPrefs:       createEmptyUiPrefs(nil),
			Services: []model.ServiceView{
				{
					ID:           "web",
					Name:         "Web 前端",
					Command:      "pnpm dev",
					Cwd:          strPtr("."),
					ExpectedPort: intPtr(5173),
					Protocol:     strPtr("http"),
					StopCommand:  strPtr(""),
					AutoStart:    true,
					Status:       "running",
					ActivePort:   intPtr(5173),
					ActiveURL:    strPtr("http://localhost:5173"),
					External:     true,
					ExternalPID:  intPtr(48211),
				},
				{
					ID:            "api",
					Name:          "API 服务",
					Command:       "node src/server.mjs",
					Cwd:           strPtr("."),
					ExpectedPort:  intPtr(8080),
					Protocol:      strPtr("http"),
					StopCommand:   strPtr(""),
					AutoStart:     true,
					Status:        "conflict",
					ExternalPID:   intPtr(41902),
					ConflictKind:  strPtr("process"),
					ConflictOwner: strPtr("node"),
				},
				{
					ID:            "docs",
					Name:          "文档站",
					Command:       "pnpm docs:dev",
					Cwd:           strPtr("."),
					ExpectedPort:  intPtr(5174),
					Protocol:      strPtr("http"),
					StopCommand:   strPtr(""),
					AutoStart:     true,
					Status:        "conflict",
					ExternalPID:   intPtr(45120),
					ConflictKind:  strPtr("worktree"),
					ConflictOwner: strPtr("main"),
				},
			},
			Deliveries: []model.DeliveryView{
				{
					ID:               "app",
					Name:             "macOS App",
					Command:          "pnpm build:app",
					Cwd:              strPtr("."),
					ArtifactPatterns: []string{"build/Release/*.app"},
					Status:           "idle",
					PostActions: []model.PostActionSpec{
						{ID: "install-app", Label: "安装", Kind: "install_macos_app"},
					},
				},
			},
			OtherRunning: []model.RunningService{},
		},
		"error-self-heal": {
			Registered:    true,
			WorkspacePath: "/Users/demo/studio-app",
			DisplayName:   "studio-app",
			GitBranch:     strPtr("fix/startup"),
			IsWorktree:    false,
			Repos:         []model.RepoSpec{},
			UiPrefs:       createEmptyUiPrefs(nil),
			Services: []model.ServiceView{
				{
					ID:           "web",
					Name:         "Web 前端",
					Command:      "pnpm dev --port 5173",
					Cwd:          strPtr("."),
					ExpectedPort: intPtr(5173),
					Protocol:     strPtr("http"),
					StopCommand:  strPtr(""),
					AutoStart:    true,
					Status:       "error",
					ErrorSummary: strPtr("启动失败 (1)"),
				},
				{
					ID:           "api",
					Name:         "API 服务",
					Command:      "node src/server.mjs",
					Cwd:          strPtr("."),
					ExpectedPort: intPtr(3000),
					Protocol:     strPtr("http"),
					StopCommand:  strPtr(""),
					AutoStart:    true,
					Status:       "error",
					ErrorSummary: strPtr("探针超时"),
				},
			},
			Deliveries: []model.DeliveryView{
				{
					ID:               "dmg",
					Name:             "桌面端 DMG",
					Command:          "pnpm build:dmg",
					Cwd:              strPtr("."),
					ArtifactPatterns: []string{"dist/*.dmg"},
					Status:           "error",
					DurationMs:       i64Ptr(6800),
					DurationText:     strPtr("6.8s"),
					FinishedAt:       strPtr(ts),
					PostActions: []model.PostActionSpec{
						{ID: "install-app", Label: "安装", Kind: "install_macos_app"},
					},
					ErrorSummary: strPtr("未产出新文件"),
				},
			},
			OtherRunning: []model.RunningService{},
		},
		"worktree-global": {
			Registered:    true,
			WorkspacePath: "/Users/demo/studio-app-wt-ui",
			DisplayName:   "studio-app",
			GitBranch:     strPtr("feat/runner-ui"),
			IsWorktree:    true,
			InheritedFrom: strPtr("/Users/demo/studio-app"),
			InheritedName: strPtr("studio-app"),
			Repos:         []model.RepoSpec{},
			UiPrefs:       createEmptyUiPrefs(nil),
			Services: []model.ServiceView{
				{
					ID:              "web",
					Name:            "Web 前端",
					Command:         "pnpm dev",
					Cwd:             strPtr("."),
					ExpectedPort:    intPtr(5173),
					Protocol:        strPtr("http"),
					StopCommand:     strPtr(""),
					AutoStart:       true,
					Status:          "running",
					ActivePort:      intPtr(5175),
					ActiveURL:       strPtr("http://localhost:5175"),
					DriftedFromPort: intPtr(5173),
				},
			},
			Deliveries: []model.DeliveryView{
				{
					ID:               "site",
					Name:             "静态站",
					Command:          "pnpm build",
					Cwd:              strPtr("."),
					ArtifactPatterns: []string{"dist/**"},
					Status:           "delivered",
					DurationMs:       i64Ptr(4600),
					DurationText:     strPtr("4.6s"),
					FinishedAt:       strPtr(ts),
					Artifact: &model.ArtifactInfo{
						Name:          "dist",
						Path:          "/Users/demo/studio-app-wt-ui/dist",
						RelativePath:  "dist",
						SizeBytes:     3355443,
						SizeFormatted: "3.2 MB",
						MtimeMs:       ms,
						IsAppBundle:   false,
					},
					PostActions: []model.PostActionSpec{
						{ID: "preview-dist", Label: "预览", Kind: "preview_static", Target: "dist"},
					},
				},
			},
			OtherRunning: []model.RunningService{
				{
					WorkspacePath: "/Users/demo/marketing-site",
					ProjectName:   "marketing-site",
					ServiceID:     "web",
					ServiceName:   "Astro",
					ActivePort:    intPtr(4321),
					ActiveURL:     strPtr("http://localhost:4321"),
				},
				{
					WorkspacePath: "/Users/demo/billing-api",
					ProjectName:   "billing-api",
					ServiceID:     "api",
					ServiceName:   "API",
					ActivePort:    intPtr(8787),
					ActiveURL:     strPtr("http://localhost:8787"),
				},
			},
		},
		"multi-repo": {
			Registered:    true,
			WorkspacePath: "/Users/demo/acme-platform",
			DisplayName:   "acme-platform",
			Repos: []model.RepoSpec{
				{ID: "web-client", Name: "web-client", Path: "web-client", Branch: strPtr("feat/nav-refresh")},
				{ID: "api-gateway", Name: "api-gateway", Path: "api-gateway", Branch: strPtr("main")},
				{ID: "desktop-app", Name: "desktop-app", Path: "desktop-app", Branch: strPtr("release/0.9")},
				{ID: "admin-portal", Name: "admin-portal", Path: "admin-portal", Branch: strPtr("main"), DefaultHidden: boolPtr(true)},
				{ID: "docs-site", Name: "docs-site", Path: "docs-site", Branch: strPtr("chore/guides"), DefaultHidden: boolPtr(true)},
			},
			UiPrefs: createEmptyUiPrefs(&model.UiPrefs{
				CollapsedRepos:       []string{"desktop-app"},
				HiddenRepos:          []string{"admin-portal", "docs-site"},
				HiddenItems:          []string{},
				StartupExcludedItems: []string{"web-client:storybook"},
			}),
			Services: []model.ServiceView{
				{
					ID:              "vite-web",
					Repo:            strPtr("web-client"),
					Name:            "Web 前端",
					Command:         "pnpm dev",
					Cwd:             strPtr("web-client"),
					ExpectedPort:    intPtr(5173),
					Protocol:        strPtr("http"),
					StopCommand:     strPtr(""),
					AutoStart:       true,
					Status:          "running",
					ActivePort:      intPtr(5174),
					ActiveURL:       strPtr("http://localhost:5174"),
					DriftedFromPort: intPtr(5173),
				},
				{
					ID:           "storybook",
					Repo:         strPtr("web-client"),
					Name:         "Storybook",
					Command:      "pnpm storybook",
					Cwd:          strPtr("web-client"),
					ExpectedPort: intPtr(6006),
					Protocol:     strPtr("http"),
					StopCommand:  strPtr(""),
					AutoStart:    false,
					Status:       "stopped",
				},
				{
					ID:           "gateway",
					Repo:         strPtr("api-gateway"),
					Name:         "API 网关",
					Command:      "pnpm start:dev",
					Cwd:          strPtr("api-gateway"),
					ExpectedPort: intPtr(3000),
					Protocol:     strPtr("http"),
					StopCommand:  strPtr(""),
					AutoStart:    true,
					Status:       "running",
					ActivePort:   intPtr(3000),
					ActiveURL:    strPtr("http://localhost:3000"),
				},
				{
					ID:           "worker",
					Repo:         strPtr("api-gateway"),
					Name:         "Worker",
					Command:      "pnpm worker:dev",
					Cwd:          strPtr("api-gateway"),
					ExpectedPort: intPtr(3001),
					Protocol:     strPtr("http"),
					StopCommand:  strPtr(""),
					AutoStart:    true,
					Status:       "stopped",
				},
				{
					ID:           "admin-web",
					Repo:         strPtr("admin-portal"),
					Name:         "管理后台",
					Command:      "pnpm dev",
					Cwd:          strPtr("admin-portal"),
					ExpectedPort: intPtr(5180),
					Protocol:     strPtr("http"),
					StopCommand:  strPtr(""),
					AutoStart:    true,
					Status:       "stopped",
				},
				{
					ID:           "docs-dev",
					Repo:         strPtr("docs-site"),
					Name:         "文档站",
					Command:      "pnpm docs:dev",
					Cwd:          strPtr("docs-site"),
					ExpectedPort: intPtr(4321),
					Protocol:     strPtr("http"),
					StopCommand:  strPtr(""),
					AutoStart:    true,
					Status:       "running",
					ActivePort:   intPtr(4321),
					ActiveURL:    strPtr("http://localhost:4321"),
				},
			},
			Deliveries: []model.DeliveryView{
				{
					ID:               "web-dist",
					Repo:             strPtr("web-client"),
					Name:             "静态站",
					Command:          "pnpm build",
					Cwd:              strPtr("web-client"),
					ArtifactPatterns: []string{"dist/**"},
					Status:           "idle",
					PostActions: []model.PostActionSpec{
						{ID: "preview-dist", Label: "预览", Kind: "preview_static", Target: "dist"},
					},
				},
				{
					ID:               "dmg",
					Repo:             strPtr("desktop-app"),
					Name:             "桌面端 DMG",
					Command:          "pnpm build:dmg",
					Cwd:              strPtr("desktop-app"),
					ArtifactPatterns: []string{"dist/*.dmg"},
					Status:           "delivered",
					DurationMs:       i64Ptr(14200),
					DurationText:     strPtr("14.2s"),
					FinishedAt:       strPtr(ts),
					Artifact: &model.ArtifactInfo{
						Name:          "Acme-0.9.0.dmg",
						Path:          "/Users/demo/acme-platform/desktop-app/dist/Acme-0.9.0.dmg",
						RelativePath:  "dist/Acme-0.9.0.dmg",
						SizeBytes:     40265318,
						SizeFormatted: "38.4M",
						MtimeMs:       ms,
						IsAppBundle:   false,
					},
					PostActions: []model.PostActionSpec{
						{ID: "install-app", Label: "安装", Kind: "install_macos_app"},
					},
				},
			},
			OtherRunning: []model.RunningService{
				{
					WorkspacePath: "/Users/demo/marketing",
					ProjectName:   "marketing",
					ServiceID:     "web",
					ServiceName:   "Astro",
					ActivePort:    intPtr(4322),
					ActiveURL:     strPtr("http://localhost:4322"),
				},
				{
					WorkspacePath: "/Users/demo/billing-api",
					ProjectName:   "billing-api",
					ServiceID:     "api",
					ServiceName:   "API",
					ActivePort:    intPtr(8787),
					ActiveURL:     strPtr("http://localhost:8787"),
				},
			},
		},
	}
}

func (c *Controller) getStateLocked(scenarioID string) (string, *model.ProjectView) {
	id := c.activeScenario
	if scenarioID != "" {
		id = NormalizeScenarioID(scenarioID)
	}
	st := c.fixtures[id]
	if st == nil {
		id = DefaultScenarioID
		st = c.fixtures[id]
	}
	st.EnsureNonNil()
	return id, st
}

func (c *Controller) notify(reason string) {
	if c.onChange == nil {
		return
	}
	defer func() {
		_ = recover()
	}()
	c.onChange(reason)
}

func (c *Controller) clearTimersLocked() {
	c.generation++
	for id, t := range c.timers {
		t.Stop()
		delete(c.timers, id)
	}
}

func (c *Controller) scheduleLocked(d time.Duration, fn func()) {
	if c.disposed {
		return
	}
	gen := c.generation
	timerID := c.nextTimerID
	c.nextTimerID++
	var t *time.Timer
	t = time.AfterFunc(d, func() {
		c.mu.Lock()
		delete(c.timers, timerID)
		if c.disposed || c.generation != gen {
			c.mu.Unlock()
			return
		}
		fn()
		c.mu.Unlock()
	})
	c.timers[timerID] = t
}

func findService(st *model.ProjectView, itemID string) *model.ServiceView {
	for i := range st.Services {
		if st.Services[i].ID == itemID {
			return &st.Services[i]
		}
	}
	return nil
}

func findDelivery(st *model.ProjectView, itemID string) *model.DeliveryView {
	for i := range st.Deliveries {
		if st.Deliveries[i].ID == itemID {
			return &st.Deliveries[i]
		}
	}
	return nil
}

func isExcluded(st *model.ProjectView, svc *model.ServiceView) bool {
	key := makeItemKey(svc.Repo, svc.ID)
	return contains(st.UiPrefs.StartupExcludedItems, key) || contains(st.UiPrefs.StartupExcludedItems, svc.ID)
}

func isItemHidden(st *model.ProjectView, repo *string, itemID string) bool {
	key := makeItemKey(repo, itemID)
	return contains(st.UiPrefs.HiddenItems, key) || contains(st.UiPrefs.HiddenItems, itemID)
}

func isRepoHidden(st *model.ProjectView, repo *string) bool {
	if repo == nil || *repo == "" {
		return false
	}
	return contains(st.UiPrefs.HiddenRepos, *repo)
}

func markServiceStopped(svc *model.ServiceView) {
	svc.Status = "stopped"
	svc.ActivePort = nil
	svc.ActiveURL = nil
	svc.DriftedFromPort = nil
	svc.External = false
	svc.ExternalPID = nil
	svc.ConflictKind = nil
	svc.ConflictOwner = nil
	svc.ErrorSummary = nil
}

func markServiceRunning(svc *model.ServiceView, port *int) {
	nextPort := 3000
	if port != nil && *port > 0 {
		nextPort = *port
	} else if svc.ExpectedPort != nil && *svc.ExpectedPort > 0 {
		nextPort = *svc.ExpectedPort
	}
	svc.Status = "running"
	svc.ActivePort = intPtr(nextPort)
	svc.ActiveURL = strPtr(fmt.Sprintf("http://localhost:%d", nextPort))
	if svc.ExpectedPort != nil && *svc.ExpectedPort > 0 && nextPort != *svc.ExpectedPort {
		svc.DriftedFromPort = intPtr(*svc.ExpectedPort)
	} else {
		svc.DriftedFromPort = nil
	}
	svc.External = false
	svc.ExternalPID = nil
	svc.ConflictKind = nil
	svc.ConflictOwner = nil
	svc.ErrorSummary = nil
}

func setExcludedState(st *model.ProjectView, key string, autoStart bool) {
	next := make([]string, 0, len(st.UiPrefs.StartupExcludedItems)+1)
	found := false
	for _, k := range st.UiPrefs.StartupExcludedItems {
		if k == key {
			found = true
			if autoStart {
				continue
			}
		}
		next = append(next, k)
	}
	if !autoStart && !found {
		next = append(next, key)
	}
	st.UiPrefs.StartupExcludedItems = next
	for i := range st.Services {
		svc := &st.Services[i]
		svcKey := makeItemKey(svc.Repo, svc.ID)
		if svcKey == key || svc.ID == key {
			svc.AutoStart = autoStart
		}
	}
}

func (c *Controller) scheduleServiceReadyLocked(scenarioID, targetID string) {
	c.scheduleLocked(550*time.Millisecond, func() {
		_, st := c.getStateLocked(scenarioID)
		svc := findService(st, targetID)
		if svc != nil && svc.Status == "starting" {
			var drifted *int
			if (scenarioID == "daily" && targetID == "web") || (scenarioID == "multi-repo" && targetID == "vite-web") {
				drifted = intPtr(5174)
			}
			markServiceRunning(svc, drifted)
			go c.notify("demo:service-ready:" + targetID)
		}
	})
}

func (c *Controller) ListScenarios() []model.DemoScenarioInfo {
	out := make([]model.DemoScenarioInfo, len(scenarios))
	copy(out, scenarios)
	return out
}

func (c *Controller) GetScenarioID() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.activeScenario
}

func (c *Controller) SelectScenario(scenarioID string) model.ProjectView {
	c.mu.Lock()
	c.activeScenario = NormalizeScenarioID(scenarioID)
	id := c.activeScenario
	view := cloneView(c.fixtures[id])
	c.mu.Unlock()
	c.notify("demo:select:" + id)
	return view
}

func (c *Controller) Reset(scenarioID string) model.ProjectView {
	c.mu.Lock()
	c.clearTimersLocked()
	target := c.activeScenario
	if scenarioID != "" {
		target = NormalizeScenarioID(scenarioID)
	}
	fresh := createScenarioFixtures()
	c.fixtures[target] = fresh[target]
	c.activeScenario = target
	view := cloneView(c.fixtures[target])
	c.mu.Unlock()
	c.notify("demo:reset:" + target)
	return view
}

func (c *Controller) GetProjectView(scenarioID string) model.ProjectView {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, st := c.getStateLocked(scenarioID)
	return cloneView(st)
}

func (c *Controller) UpdateUiPrefs(patch model.UiPrefsPatch, scenarioID string) model.ProjectView {
	c.mu.Lock()
	id, st := c.getStateLocked(scenarioID)
	c.activeScenario = id

	if patch.Reset {
		fresh := createScenarioFixtures()[id]
		st.UiPrefs = cloneView(fresh).UiPrefs
		for i := range st.Services {
			svc := &st.Services[i]
			svcKey := makeItemKey(svc.Repo, svc.ID)
			svc.AutoStart = !contains(st.UiPrefs.StartupExcludedItems, svcKey)
		}
		view := cloneView(st)
		c.mu.Unlock()
		c.notify("demo:ui-prefs-reset")
		return view
	}

	repoIDs := make([]string, 0, len(st.Repos))
	for _, r := range st.Repos {
		repoIDs = append(repoIDs, r.ID)
	}
	prefs := &st.UiPrefs

	if patch.HasCollapsedRepos || patch.CollapsedRepos != nil {
		prefs.CollapsedRepos = dedupeStrings(patch.CollapsedRepos)
	}
	if patch.HasHiddenRepos || patch.HiddenRepos != nil {
		prefs.HiddenRepos = dedupeStrings(patch.HiddenRepos)
	}
	if patch.HasHiddenItems || patch.HiddenItems != nil {
		prefs.HiddenItems = dedupeStrings(patch.HiddenItems)
	}
	if patch.HasStartupExcludedItems || patch.StartupExcludedItems != nil {
		prefs.StartupExcludedItems = dedupeStrings(patch.StartupExcludedItems)
		for i := range st.Services {
			svc := &st.Services[i]
			svcKey := makeItemKey(svc.Repo, svc.ID)
			svc.AutoStart = !contains(prefs.StartupExcludedItems, svcKey) && !contains(prefs.StartupExcludedItems, svc.ID)
		}
	}

	if patch.HasPtFilter {
		if patch.PtFilter == nil {
			prefs.PtFilter = nil
		} else if *patch.PtFilter == "service" || *patch.PtFilter == "delivery" {
			prefs.PtFilter = strPtr(*patch.PtFilter)
		}
	} else if patch.PtFilter != nil && (*patch.PtFilter == "service" || *patch.PtFilter == "delivery") {
		prefs.PtFilter = strPtr(*patch.PtFilter)
	}

	if patch.HasOnlyRepos || patch.OnlyRepos != nil {
		keep := make(map[string]bool)
		for _, r := range dedupeStrings(patch.OnlyRepos) {
			keep[r] = true
		}
		hidden := make([]string, 0)
		for _, repoID := range repoIDs {
			if !keep[repoID] {
				hidden = append(hidden, repoID)
			}
		}
		prefs.HiddenRepos = hidden
		collapsed := make([]string, 0, len(prefs.CollapsedRepos))
		for _, repoID := range prefs.CollapsedRepos {
			if keep[repoID] {
				collapsed = append(collapsed, repoID)
			}
		}
		prefs.CollapsedRepos = collapsed
	}

	if patch.HasShowRepos || patch.ShowRepos != nil {
		show := make(map[string]bool)
		for _, r := range dedupeStrings(patch.ShowRepos) {
			show[r] = true
		}
		next := make([]string, 0, len(prefs.HiddenRepos))
		for _, r := range prefs.HiddenRepos {
			if !show[r] {
				next = append(next, r)
			}
		}
		prefs.HiddenRepos = next
	}

	if patch.HasHideRepos || patch.HideRepos != nil {
		prefs.HiddenRepos = dedupeStrings(append(append([]string{}, prefs.HiddenRepos...), patch.HideRepos...))
	}

	if patch.HasCollapseRepos || patch.CollapseRepos != nil {
		prefs.CollapsedRepos = dedupeStrings(append(append([]string{}, prefs.CollapsedRepos...), patch.CollapseRepos...))
	}

	if patch.HasExpandRepos || patch.ExpandRepos != nil {
		expand := make(map[string]bool)
		for _, r := range dedupeStrings(patch.ExpandRepos) {
			expand[r] = true
		}
		next := make([]string, 0, len(prefs.CollapsedRepos))
		for _, r := range prefs.CollapsedRepos {
			if !expand[r] {
				next = append(next, r)
			}
		}
		prefs.CollapsedRepos = next
	}

	if patch.HasHideItems || patch.HideItems != nil {
		prefs.HiddenItems = dedupeStrings(append(append([]string{}, prefs.HiddenItems...), patch.HideItems...))
	}

	if patch.HasShowItems || patch.ShowItems != nil {
		show := make(map[string]bool)
		for _, k := range dedupeStrings(patch.ShowItems) {
			show[k] = true
		}
		next := make([]string, 0, len(prefs.HiddenItems))
		for _, k := range prefs.HiddenItems {
			if !show[k] {
				next = append(next, k)
			}
		}
		prefs.HiddenItems = next
	}

	if len(patch.SetAutoStart) > 0 {
		for key, enabled := range patch.SetAutoStart {
			setExcludedState(st, key, enabled)
		}
	}

	prefs.UpdatedAt = strPtr(nowISO())
	view := cloneView(st)
	c.mu.Unlock()
	c.notify("demo:ui-prefs-update")
	return view
}

func (c *Controller) UpdateItem(opts model.DemoUpdateItemOptions) model.DemoActionResult {
	c.mu.Lock()
	id, st := c.getStateLocked(opts.ScenarioID)
	c.activeScenario = id
	normalizedKind := "service"
	if opts.Kind == "delivery" {
		normalizedKind = "delivery"
	}

	var raw map[string]json.RawMessage
	if len(opts.Item) == 0 || json.Unmarshal(opts.Item, &raw) != nil || raw == nil {
		view := cloneView(st)
		c.mu.Unlock()
		return model.DemoActionResult{OK: false, Error: "无效的运行项标识", View: view}
	}

	var itemID, nextName, nextCommand string
	if v, ok := raw["id"]; ok {
		_ = json.Unmarshal(v, &itemID)
	}
	if strings.TrimSpace(itemID) == "" {
		view := cloneView(st)
		c.mu.Unlock()
		return model.DemoActionResult{OK: false, Error: "无效的运行项标识", View: view}
	}
	if v, ok := raw["name"]; ok {
		_ = json.Unmarshal(v, &nextName)
	}
	if v, ok := raw["command"]; ok {
		_ = json.Unmarshal(v, &nextCommand)
	}
	nextName = strings.TrimSpace(nextName)
	nextCommand = strings.TrimSpace(nextCommand)
	if nextName == "" || nextCommand == "" {
		view := cloneView(st)
		c.mu.Unlock()
		return model.DemoActionResult{OK: false, Error: "名称和脚本不能为空", View: view}
	}

	if normalizedKind == "service" {
		target := findService(st, itemID)
		if target == nil {
			view := cloneView(st)
			c.mu.Unlock()
			return model.DemoActionResult{OK: false, Error: "未找到服务项", View: view}
		}
		target.Name = nextName
		target.Command = nextCommand
		if v, ok := raw["cwd"]; ok {
			var s string
			_ = json.Unmarshal(v, &s)
			if trimmed := strings.TrimSpace(s); trimmed != "" {
				target.Cwd = strPtr(trimmed)
			} else {
				target.Cwd = strPtr(".")
			}
		}
		if v, ok := raw["expectedPort"]; ok {
			rawStr := strings.TrimSpace(string(v))
			if rawStr == "null" || rawStr == `""` {
				target.ExpectedPort = nil
			} else {
				var asInt int
				if err := json.Unmarshal(v, &asInt); err == nil {
					if asInt > 0 && asInt <= 65535 {
						target.ExpectedPort = intPtr(asInt)
					} else {
						target.ExpectedPort = nil
					}
				} else {
					var asStr string
					if err := json.Unmarshal(v, &asStr); err == nil {
						if parsed, err := strconv.Atoi(strings.TrimSpace(asStr)); err == nil && parsed > 0 && parsed <= 65535 {
							target.ExpectedPort = intPtr(parsed)
						} else {
							target.ExpectedPort = nil
						}
					} else {
						target.ExpectedPort = nil
					}
				}
			}
		}
		if v, ok := raw["protocol"]; ok {
			var proto string
			_ = json.Unmarshal(v, &proto)
			if proto == "tcp" {
				target.Protocol = strPtr("tcp")
			} else {
				target.Protocol = strPtr("http")
			}
		}
		if v, ok := raw["stopCommand"]; ok {
			var sc string
			_ = json.Unmarshal(v, &sc)
			target.StopCommand = strPtr(strings.TrimSpace(sc))
		}
		if opts.AutoStart != nil {
			key := makeItemKey(target.Repo, target.ID)
			setExcludedState(st, key, *opts.AutoStart)
			st.UiPrefs.UpdatedAt = strPtr(nowISO())
		}
		var reason string
		if opts.Restart && target.Status == "running" {
			target.Status = "starting"
			target.ErrorSummary = nil
			reason = "demo:service-restarting:" + target.ID
			c.scheduleServiceReadyLocked(id, target.ID)
		} else {
			reason = "demo:item-update:" + target.ID
		}
		view := cloneView(st)
		c.mu.Unlock()
		c.notify(reason)
		return model.DemoActionResult{OK: true, View: view}
	}

	target := findDelivery(st, itemID)
	if target == nil {
		view := cloneView(st)
		c.mu.Unlock()
		return model.DemoActionResult{OK: false, Error: "未找到交付项", View: view}
	}
	target.Name = nextName
	target.Command = nextCommand
	if v, ok := raw["cwd"]; ok {
		var s string
		_ = json.Unmarshal(v, &s)
		if trimmed := strings.TrimSpace(s); trimmed != "" {
			target.Cwd = strPtr(trimmed)
		} else {
			target.Cwd = strPtr(".")
		}
	}
	if v, ok := raw["artifactPatterns"]; ok {
		var asSlice []string
		if err := json.Unmarshal(v, &asSlice); err == nil {
			target.ArtifactPatterns = dedupeStrings(asSlice)
		} else {
			var asStr string
			if err := json.Unmarshal(v, &asStr); err == nil {
				target.ArtifactPatterns = dedupeStrings(strings.Split(asStr, ","))
			}
		}
	}
	view := cloneView(st)
	reason := "demo:item-update:" + target.ID
	c.mu.Unlock()
	c.notify(reason)
	return model.DemoActionResult{OK: true, View: view}
}

func (c *Controller) PerformServiceAction(opts model.DemoServiceActionOptions) model.DemoActionResult {
	c.mu.Lock()
	id, st := c.getStateLocked(opts.ScenarioID)
	c.activeScenario = id
	var startedCount, skippedCount, stoppedCount int

	switch opts.Action {
	case "start_all":
		for i := range st.Services {
			svc := &st.Services[i]
			if svc.Status == "stopped" || svc.Status == "error" {
				svc.Status = "starting"
				svc.ErrorSummary = nil
				startedCount++
				c.scheduleServiceReadyLocked(id, svc.ID)
			}
		}
		view := cloneView(st)
		c.mu.Unlock()
		c.notify("demo:service-start-all")
		return model.DemoActionResult{OK: true, StartedCount: startedCount, SkippedCount: skippedCount, StoppedCount: stoppedCount, View: view}

	case "stop_all":
		for i := range st.Services {
			svc := &st.Services[i]
			if svc.Status == "running" || svc.Status == "starting" {
				stoppedCount++
			}
			markServiceStopped(svc)
		}
		view := cloneView(st)
		c.mu.Unlock()
		c.notify("demo:service-stop-all")
		return model.DemoActionResult{OK: true, StartedCount: startedCount, SkippedCount: skippedCount, StoppedCount: stoppedCount, View: view}

	case "start_visible":
		for i := range st.Services {
			svc := &st.Services[i]
			if isRepoHidden(st, svc.Repo) || isItemHidden(st, svc.Repo, svc.ID) {
				continue
			}
			if svc.Status != "stopped" && svc.Status != "error" {
				continue
			}
			if isExcluded(st, svc) {
				skippedCount++
				continue
			}
			svc.Status = "starting"
			svc.ErrorSummary = nil
			startedCount++
			c.scheduleServiceReadyLocked(id, svc.ID)
		}
		view := cloneView(st)
		c.mu.Unlock()
		c.notify("demo:service-start-visible")
		return model.DemoActionResult{OK: true, StartedCount: startedCount, SkippedCount: skippedCount, StoppedCount: stoppedCount, View: view}

	case "stop_visible":
		for i := range st.Services {
			svc := &st.Services[i]
			if isRepoHidden(st, svc.Repo) {
				continue
			}
			if svc.Status == "running" || svc.Status == "starting" {
				markServiceStopped(svc)
				stoppedCount++
			}
		}
		view := cloneView(st)
		c.mu.Unlock()
		c.notify("demo:service-stop-visible")
		return model.DemoActionResult{OK: true, StartedCount: startedCount, SkippedCount: skippedCount, StoppedCount: stoppedCount, View: view}

	case "start_repo":
		targetRepos := make(map[string]bool)
		if len(opts.RepoIDs) > 0 {
			for _, r := range dedupeStrings(opts.RepoIDs) {
				targetRepos[r] = true
			}
		} else if opts.RepoID != "" {
			targetRepos[opts.RepoID] = true
		}
		for i := range st.Services {
			svc := &st.Services[i]
			if svc.Repo == nil || !targetRepos[*svc.Repo] || isItemHidden(st, svc.Repo, svc.ID) {
				continue
			}
			if svc.Status != "stopped" && svc.Status != "error" {
				continue
			}
			if isExcluded(st, svc) {
				skippedCount++
				continue
			}
			svc.Status = "starting"
			svc.ErrorSummary = nil
			startedCount++
			c.scheduleServiceReadyLocked(id, svc.ID)
		}
		view := cloneView(st)
		c.mu.Unlock()
		c.notify("demo:service-start-repo")
		return model.DemoActionResult{OK: true, StartedCount: startedCount, SkippedCount: skippedCount, StoppedCount: stoppedCount, View: view}

	case "stop_repo":
		targetRepos := make(map[string]bool)
		if len(opts.RepoIDs) > 0 {
			for _, r := range dedupeStrings(opts.RepoIDs) {
				targetRepos[r] = true
			}
		} else if opts.RepoID != "" {
			targetRepos[opts.RepoID] = true
		}
		for i := range st.Services {
			svc := &st.Services[i]
			if svc.Repo == nil || !targetRepos[*svc.Repo] {
				continue
			}
			if svc.Status == "running" || svc.Status == "starting" {
				markServiceStopped(svc)
				stoppedCount++
			}
		}
		view := cloneView(st)
		c.mu.Unlock()
		c.notify("demo:service-stop-repo")
		return model.DemoActionResult{OK: true, StartedCount: startedCount, SkippedCount: skippedCount, StoppedCount: stoppedCount, View: view}

	case "stop_hidden":
		for i := range st.Services {
			svc := &st.Services[i]
			if !isRepoHidden(st, svc.Repo) {
				continue
			}
			if svc.Status == "running" || svc.Status == "starting" {
				markServiceStopped(svc)
				stoppedCount++
			}
		}
		view := cloneView(st)
		c.mu.Unlock()
		c.notify("demo:service-stop-hidden")
		return model.DemoActionResult{OK: true, StartedCount: startedCount, SkippedCount: skippedCount, StoppedCount: stoppedCount, View: view}
	}

	svc := findService(st, opts.ItemID)
	if svc == nil {
		view := cloneView(st)
		c.mu.Unlock()
		return model.DemoActionResult{OK: false, Error: "未找到服务项", View: view}
	}

	switch opts.Action {
	case "stop":
		if svc.Status == "running" || svc.Status == "starting" {
			stoppedCount = 1
		}
		markServiceStopped(svc)
		view := cloneView(st)
		c.mu.Unlock()
		c.notify("demo:service-stop:" + opts.ItemID)
		return model.DemoActionResult{OK: true, StartedCount: startedCount, SkippedCount: skippedCount, StoppedCount: stoppedCount, View: view}

	case "start", "restart", "release_and_start":
		svc.Status = "starting"
		svc.ConflictKind = nil
		svc.ConflictOwner = nil
		svc.External = false
		svc.ExternalPID = nil
		svc.ErrorSummary = nil
		startedCount = 1
		c.scheduleServiceReadyLocked(id, opts.ItemID)
		view := cloneView(st)
		c.mu.Unlock()
		c.notify("demo:service-starting:" + opts.ItemID)
		return model.DemoActionResult{OK: true, StartedCount: startedCount, SkippedCount: skippedCount, StoppedCount: stoppedCount, View: view}
	}

	view := cloneView(st)
	c.mu.Unlock()
	return model.DemoActionResult{OK: false, Error: "不支持的操作: " + opts.Action, View: view}
}

func (c *Controller) PerformDeliveryAction(opts model.DemoDeliveryActionOptions) model.DemoActionResult {
	c.mu.Lock()
	id, st := c.getStateLocked(opts.ScenarioID)
	c.activeScenario = id
	delivery := findDelivery(st, opts.ItemID)
	if delivery == nil {
		view := cloneView(st)
		c.mu.Unlock()
		return model.DemoActionResult{OK: false, Error: "未找到交付项", View: view}
	}

	switch opts.Action {
	case "build":
		delivery.Status = "building"
		delivery.ErrorSummary = nil
		wsPath := st.WorkspacePath
		c.scheduleLocked(900*time.Millisecond, func() {
			_, curState := c.getStateLocked(id)
			cur := findDelivery(curState, opts.ItemID)
			if cur == nil || cur.Status != "building" {
				return
			}
			isSite := cur.ID == "site" || cur.ID == "web-dist"
			isApp := cur.ID == "app"
			cur.Status = "delivered"
			cur.FinishedAt = strPtr(nowISO())
			cur.ErrorSummary = nil
			switch {
			case isSite:
				cur.DurationMs = i64Ptr(4100)
				cur.DurationText = strPtr("4.1s")
				cur.Artifact = &model.ArtifactInfo{
					Name:          "dist",
					Path:          wsPath + "/dist",
					RelativePath:  "dist",
					SizeBytes:     3355443,
					SizeFormatted: "3.2 MB",
					MtimeMs:       nowMs(),
					IsAppBundle:   false,
				}
			case isApp:
				cur.DurationMs = i64Ptr(12800)
				cur.DurationText = strPtr("12.8s")
				cur.Artifact = &model.ArtifactInfo{
					Name:          "StudioApp.app",
					Path:          wsPath + "/build/Release/StudioApp.app",
					RelativePath:  "build/Release/StudioApp.app",
					SizeBytes:     25794969,
					SizeFormatted: "24.6 MB",
					MtimeMs:       nowMs(),
					IsAppBundle:   true,
				}
			default:
				cur.DurationMs = i64Ptr(12800)
				cur.DurationText = strPtr("12.8s")
				cur.Artifact = &model.ArtifactInfo{
					Name:          "AGY-Runner-0.1.0.dmg",
					Path:          wsPath + "/dist/AGY-Runner-0.1.0.dmg",
					RelativePath:  "dist/AGY-Runner-0.1.0.dmg",
					SizeBytes:     40265318,
					SizeFormatted: "38.4 MB",
					MtimeMs:       nowMs(),
					IsAppBundle:   false,
				}
			}
			go c.notify("demo:delivery-ready:" + opts.ItemID)
		})
		view := cloneView(st)
		c.mu.Unlock()
		c.notify("demo:delivery-building:" + opts.ItemID)
		return model.DemoActionResult{OK: true, View: view}

	case "reveal_in_finder":
		view := cloneView(st)
		c.mu.Unlock()
		return model.DemoActionResult{OK: true, Message: "已定位（演示模式）", View: view}
	case "open_file":
		view := cloneView(st)
		c.mu.Unlock()
		return model.DemoActionResult{OK: true, Message: "已打开（演示模式）", View: view}
	case "install_macos_app":
		view := cloneView(st)
		c.mu.Unlock()
		return model.DemoActionResult{OK: true, Message: "已安装（演示模式）", View: view}
	case "preview_static":
		view := cloneView(st)
		c.mu.Unlock()
		return model.DemoActionResult{OK: true, PreviewURL: "https://example.com", Message: "演示预览链接", View: view}
	case "post_action":
		var matched *model.PostActionSpec
		for i := range delivery.PostActions {
			if delivery.PostActions[i].ID == opts.PostActionID {
				matched = &delivery.PostActions[i]
				break
			}
		}
		view := cloneView(st)
		if matched == nil {
			c.mu.Unlock()
			return model.DemoActionResult{OK: false, Error: "未找到后续动作", View: view}
		}
		kind := matched.Kind
		label := matched.Label
		c.mu.Unlock()
		if kind == "preview_static" {
			return model.DemoActionResult{OK: true, PreviewURL: "https://example.com", Message: "演示预览链接", View: view}
		}
		return model.DemoActionResult{OK: true, Message: label + "完成（演示模式）", View: view}
	}

	view := cloneView(st)
	c.mu.Unlock()
	return model.DemoActionResult{OK: false, Error: "不支持的操作: " + opts.Action, View: view}
}

func (c *Controller) PerformGlobalAction(opts model.DemoGlobalActionOptions) model.DemoActionResult {
	c.mu.Lock()
	id, st := c.getStateLocked(opts.ScenarioID)
	c.activeScenario = id
	switch opts.Action {
	case "stop_all":
		st.OtherRunning = []model.RunningService{}
		view := cloneView(st)
		c.mu.Unlock()
		c.notify("demo:global-stop-all")
		return model.DemoActionResult{OK: true, View: view}
	case "stop_one":
		filtered := make([]model.RunningService, 0, len(st.OtherRunning))
		for _, item := range st.OtherRunning {
			if item.WorkspacePath == opts.TargetWorkspacePath && item.ServiceID == opts.ServiceID {
				continue
			}
			filtered = append(filtered, item)
		}
		st.OtherRunning = filtered
		view := cloneView(st)
		c.mu.Unlock()
		c.notify("demo:global-stop-one")
		return model.DemoActionResult{OK: true, View: view}
	default:
		view := cloneView(st)
		c.mu.Unlock()
		return model.DemoActionResult{OK: false, Error: "不支持的操作: " + opts.Action, View: view}
	}
}

func (c *Controller) SimulateRegister(scenarioID string) model.ProjectView {
	c.mu.Lock()
	id, st := c.getStateLocked(scenarioID)
	c.activeScenario = id
	freshDaily := createScenarioFixtures()["daily"]
	st.Registered = true
	st.Repos = []model.RepoSpec{}
	st.UiPrefs = createEmptyUiPrefs(nil)

	svcs := make([]model.ServiceView, len(freshDaily.Services))
	for i, s := range freshDaily.Services {
		s.Status = "stopped"
		s.ActivePort = nil
		s.ActiveURL = nil
		s.DriftedFromPort = nil
		svcs[i] = s
	}
	st.Services = svcs

	dels := make([]model.DeliveryView, len(freshDaily.Deliveries))
	for i, d := range freshDaily.Deliveries {
		d.Status = "idle"
		d.DurationMs = nil
		d.DurationText = nil
		d.FinishedAt = nil
		d.Artifact = nil
		dels[i] = d
	}
	st.Deliveries = dels

	view := cloneView(st)
	c.mu.Unlock()
	c.notify("demo:simulate-register:" + id)
	return view
}

func (c *Controller) SimulateAIFix(itemID, kind, scenarioID string) model.ProjectView {
	c.mu.Lock()
	id, st := c.getStateLocked(scenarioID)
	c.activeScenario = id

	fixDelivery := func(d *model.DeliveryView) {
		d.Status = "delivered"
		d.DurationMs = i64Ptr(11400)
		d.DurationText = strPtr("11.4s")
		d.FinishedAt = strPtr(nowISO())
		d.ErrorSummary = nil
		d.Artifact = &model.ArtifactInfo{
			Name:          "AGY-Runner-0.1.0.dmg",
			Path:          st.WorkspacePath + "/dist/AGY-Runner-0.1.0.dmg",
			RelativePath:  "dist/AGY-Runner-0.1.0.dmg",
			SizeBytes:     40265318,
			SizeFormatted: "38.4 MB",
			MtimeMs:       nowMs(),
			IsAppBundle:   false,
		}
	}

	switch {
	case kind == "delivery":
		if d := findDelivery(st, itemID); d != nil {
			fixDelivery(d)
		}
	case itemID != "":
		if s := findService(st, itemID); s != nil {
			markServiceRunning(s, nil)
		}
	default:
		for i := range st.Services {
			if st.Services[i].Status == "error" || st.Services[i].Status == "conflict" {
				markServiceRunning(&st.Services[i], nil)
			}
		}
		for i := range st.Deliveries {
			if st.Deliveries[i].Status == "error" {
				fixDelivery(&st.Deliveries[i])
			}
		}
	}

	view := cloneView(st)
	c.mu.Unlock()
	c.notify("demo:simulate-fix:" + id)
	return view
}

func (c *Controller) GetTailOutput(itemID string) string {
	if log, ok := demoTailLogs[itemID]; ok {
		return log
	}
	return "Exit code 1"
}

func (c *Controller) BuildHandoff(opts model.DemoBuildHandoffOptions) (string, string) {
	c.mu.Lock()
	_, st := c.getStateLocked(opts.ScenarioID)
	displayName := st.DisplayName
	wsPath := st.WorkspacePath
	repoCount := len(st.Repos)
	var targetName, targetRepo, targetCmd, targetErr string
	found := false
	if opts.Kind == "delivery" {
		if d := findDelivery(st, opts.ItemID); d != nil {
			found = true
			targetName = d.Name
			if d.Repo != nil {
				targetRepo = *d.Repo
			}
			targetCmd = d.Command
			if d.ErrorSummary != nil {
				targetErr = *d.ErrorSummary
			}
		}
	} else {
		if s := findService(st, opts.ItemID); s != nil {
			found = true
			targetName = s.Name
			if s.Repo != nil {
				targetRepo = *s.Repo
			}
			targetCmd = s.Command
			if s.ErrorSummary != nil {
				targetErr = *s.ErrorSummary
			}
		}
	}
	c.mu.Unlock()

	if opts.Mode == "register" {
		return "AI 注册 · " + displayName, strings.Join([]string{
			fmt.Sprintf("请分析项目 %s，识别常驻服务与打包交付能力。", wsPath),
			"调用 MCP 工具 runner_register_project 注册到 AGY Runner（仅注册真实可运行服务与产出交付物的打包命令）。",
			"完成后通知用户即可。",
		}, "\n")
	}
	if opts.Mode == "sync" {
		if repoCount > 1 {
			return "AI 同步 · " + displayName, strings.Join([]string{
				fmt.Sprintf("请扫描 %s 下的子仓库与 .agents/agy-runner.json。", wsPath),
				"更新 repos[]、repo 归属与默认 autoStart，并通过 runner_register_project / runner_upsert_item / runner_remove_item 同步到 AGY Runner。",
			}, "\n")
		}
		return "AI 同步 · " + displayName, strings.Join([]string{
			fmt.Sprintf("请检查项目 %s 当前的脚本、端口与打包配置。", wsPath),
			"对比已注册项并通过 runner_upsert_item / runner_remove_item 同步 AGY Runner。",
		}, "\n")
	}

	tail := c.GetTailOutput(opts.ItemID)
	label := targetName
	if label == "" {
		label = opts.ItemID
	}
	if label == "" {
		label = "任务"
	}
	cmdStr := "(unknown)"
	if found && targetCmd != "" {
		cmdStr = targetCmd
	}
	errStr := "运行异常"
	if targetErr != "" {
		errStr = targetErr
	}
	kindLabel := "service"
	if opts.Kind == "delivery" {
		kindLabel = "delivery"
	}
	lines := []string{
		"AGY Runner 任务失败，请定位根因并完成自愈闭环：",
		"- 项目: " + wsPath,
	}
	if targetRepo != "" {
		lines = append(lines, "- 子仓库: "+targetRepo)
	}
	lines = append(lines,
		"- 类型: "+kindLabel,
		"- 名称: "+label,
		"- 命令: "+cmdStr,
		"- 结论: "+errStr,
		"- 最近输出:",
		tail,
		"",
		"修复后请调用 runner_upsert_item（如命令或端口有变更）并调用 runner_trigger_item 重跑验证至成功。",
	)
	return "AI 修复 · " + label, strings.Join(lines, "\n")
}

func (c *Controller) Dispose() {
	c.mu.Lock()
	c.disposed = true
	c.clearTimersLocked()
	c.mu.Unlock()
}
