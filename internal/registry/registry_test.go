package registry

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"agy-runner/internal/model"
	"agy-runner/internal/paths"
)

func intPtr(v int) *int    { return &v }
func boolPtr(v bool) *bool { return &v }

func initFakeGitRepo(t *testing.T, dir, branch string) {
	t.Helper()
	gitDir := filepath.Join(dir, ".git")
	if err := os.MkdirAll(gitDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gitDir, "HEAD"), []byte("ref: refs/heads/"+branch+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestRegistryCRUDAndWorktreeInheritance(t *testing.T) {
	tmp := t.TempDir()
	dataDir := filepath.Join(tmp, "data")
	mainRepo := filepath.Join(tmp, "main-repo")
	worktreeDir := filepath.Join(tmp, "wt-feature")
	mainGitDir := filepath.Join(mainRepo, ".git")
	wtMetaDir := filepath.Join(mainGitDir, "worktrees", "wt-feature")

	if err := os.MkdirAll(wtMetaDir, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(mainGitDir, "HEAD"), []byte("ref: refs/heads/main\n"), 0o644)
	_ = os.MkdirAll(worktreeDir, 0o755)
	_ = os.WriteFile(filepath.Join(worktreeDir, ".git"), []byte("gitdir: "+wtMetaDir+"\n"), 0o644)
	_ = os.WriteFile(filepath.Join(wtMetaDir, "commondir"), []byte("../..\n"), 0o644)
	_ = os.WriteFile(filepath.Join(wtMetaDir, "HEAD"), []byte("ref: refs/heads/feat/runner-ui\n"), 0o644)

	store := NewStore(dataDir)
	if store.GetProject(mainRepo) != nil {
		t.Fatalf("expected unregistered repo to return nil")
	}

	saved, err := store.RegisterProject(
		mainRepo,
		"Demo App",
		nil,
		[]model.ServiceSpec{{ID: "web", Name: "Web Dev", Command: "npm run dev", ExpectedPort: intPtr(5173)}},
		[]model.DeliverySpec{},
	)
	if err != nil {
		t.Fatal(err)
	}
	if saved.DisplayName != "Demo App" || len(saved.Services) != 1 || saved.Deliveries == nil {
		t.Fatalf("unexpected saved project: %+v", saved)
	}

	// Worktree auto-inherits from main repo
	inherited := store.GetProject(worktreeDir)
	if inherited == nil {
		t.Fatalf("expected worktree to inherit project")
	}
	if inherited.DisplayName != "Demo App" || !inherited.IsWorktree {
		t.Fatalf("unexpected inherited metadata: %+v", inherited)
	}
	if inherited.GitBranch == nil || *inherited.GitBranch != "feat/runner-ui" {
		t.Fatalf("unexpected inherited branch: %v", inherited.GitBranch)
	}
	if inherited.InheritedFrom == nil || *inherited.InheritedFrom != paths.NormalizeWorkspacePath(mainRepo) {
		t.Fatalf("inheritedFrom = %v, want %q", inherited.InheritedFrom, paths.NormalizeWorkspacePath(mainRepo))
	}
	if inherited.ProjectID == saved.ProjectID {
		t.Fatalf("worktree must have distinct projectId")
	}

	// Upsert delivery and update service
	if _, err := store.UpsertDelivery(mainRepo, model.DeliverySpec{
		ID:               "dmg",
		Name:             "macOS DMG",
		Command:          "echo build",
		ArtifactPatterns: []string{"dist/*.dmg"},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.UpsertService(mainRepo, model.ServiceSpec{
		ID:           "web",
		Name:         "Web Dev",
		Command:      "npm run dev -- --port 5174",
		ExpectedPort: intPtr(5174),
	}); err != nil {
		t.Fatal(err)
	}

	updated := store.GetProject(mainRepo)
	if updated == nil || *updated.Services[0].ExpectedPort != 5174 || len(updated.Deliveries) != 1 {
		t.Fatalf("unexpected updated project: %+v", updated)
	}
	inheritedUpdated := store.GetProject(worktreeDir)
	if inheritedUpdated == nil || *inheritedUpdated.Services[0].ExpectedPort != 5174 || len(inheritedUpdated.Deliveries) != 1 {
		t.Fatalf("worktree did not reflect updates: %+v", inheritedUpdated)
	}

	// Remove item and verify portable config is synced
	if _, err := store.RemoveItem(mainRepo, "dmg"); err != nil {
		t.Fatal(err)
	}
	afterRemove := store.GetProject(mainRepo)
	if len(afterRemove.Deliveries) != 0 {
		t.Fatalf("expected 0 deliveries after remove, got %d", len(afterRemove.Deliveries))
	}
	var rawCfg map[string]any
	if !paths.ReadJSONFile(paths.ResolveProjectConfigPath(mainRepo), &rawCfg) {
		t.Fatalf("failed to read portable config")
	}
	if dels, ok := rawCfg["deliveries"].([]any); !ok || len(dels) != 0 {
		t.Fatalf("portable config deliveries not empty: %#v", rawCfg["deliveries"])
	}

	list := store.ListProjects()
	if len(list) != 1 || list[0].ProjectID != saved.ProjectID {
		t.Fatalf("unexpected ListProjects: %+v", list)
	}
}

func TestPortableOverrideEmptyDataDirAndCacheInvalidation(t *testing.T) {
	tmp := t.TempDir()
	dataDirA := filepath.Join(tmp, "data-a")
	dataDirB := filepath.Join(tmp, "data-b")
	projectA := filepath.Join(tmp, "project-a")
	projectB := filepath.Join(tmp, "project-b")
	wtDir := filepath.Join(tmp, "project-a-wt")
	_ = os.MkdirAll(projectA, 0o755)
	_ = os.MkdirAll(projectB, 0o755)

	mainGitDir := filepath.Join(projectA, ".git")
	wtMetaDir := filepath.Join(mainGitDir, "worktrees", "project-a-wt")
	_ = os.MkdirAll(wtMetaDir, 0o755)
	_ = os.WriteFile(filepath.Join(mainGitDir, "HEAD"), []byte("ref: refs/heads/main\n"), 0o644)
	_ = os.MkdirAll(wtDir, 0o755)
	_ = os.WriteFile(filepath.Join(wtDir, ".git"), []byte("gitdir: "+wtMetaDir+"\n"), 0o644)
	_ = os.WriteFile(filepath.Join(wtMetaDir, "commondir"), []byte("../..\n"), 0o644)
	_ = os.WriteFile(filepath.Join(wtMetaDir, "HEAD"), []byte("ref: refs/heads/feat/portable\n"), 0o644)

	storeA := NewStore(dataDirA)
	reg, err := storeA.RegisterProject(
		projectA,
		"Portable App",
		nil,
		[]model.ServiceSpec{{ID: "api", Name: "API", Command: "npm run api", ExpectedPort: intPtr(3001)}},
		[]model.DeliverySpec{{ID: "pkg", Name: "Bundle", Command: "npm run build", ArtifactPatterns: []string{"dist/*"}}},
	)
	if err != nil {
		t.Fatal(err)
	}
	if reg.ConfigSource != "workspace" {
		t.Fatalf("ConfigSource = %q, want workspace", reg.ConfigSource)
	}

	// Verify no machine-specific absolute path fields or empty repos field in portable file
	configPathA := paths.ResolveProjectConfigPath(projectA)
	var rawMap map[string]any
	if !paths.ReadJSONFile(configPathA, &rawMap) {
		t.Fatal("failed reading portable config")
	}
	for _, forbidden := range []string{"workspacePath", "projectId", "gitCommonDir", "repos"} {
		if _, exists := rawMap[forbidden]; exists {
			t.Fatalf("portable config must not contain %q", forbidden)
		}
	}

	// Copy directly to projectB with fresh empty dataDirB
	configPathB := paths.ResolveProjectConfigPath(projectB)
	_ = os.MkdirAll(filepath.Dir(configPathB), 0o755)
	rawBytes, _ := os.ReadFile(configPathA)
	_ = os.WriteFile(configPathB, rawBytes, 0o644)

	storeB := NewStore(dataDirB)
	loadedB := storeB.GetProject(projectB)
	if loadedB == nil || loadedB.ConfigSource != "workspace" || loadedB.InheritedFrom != nil {
		t.Fatalf("unexpected loadedB: %+v", loadedB)
	}

	// Warm cache on storeA, then edit file externally and verify mtime invalidation
	_ = storeA.GetProject(projectA)
	rawMap["displayName"] = "Edited Locally"
	svcs := rawMap["services"].([]any)
	svcs[0].(map[string]any)["expectedPort"] = 4001
	editedBytes, _ := json.MarshalIndent(rawMap, "", "  ")
	if err := os.WriteFile(configPathA, editedBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(2 * time.Second)
	_ = os.Chtimes(configPathA, future, future)

	reloadedA := storeA.GetProject(projectA)
	if reloadedA == nil || reloadedA.DisplayName != "Edited Locally" || *reloadedA.Services[0].ExpectedPort != 4001 {
		t.Fatalf("cache did not invalidate on external edit: %+v", reloadedA)
	}

	// Worktree inherits directly from main repo portable config even with empty dataDirB
	wtLoaded := storeB.GetProject(wtDir)
	if wtLoaded == nil || wtLoaded.ConfigSource != "inherited" || wtLoaded.InheritedName == nil || *wtLoaded.InheritedName != "Edited Locally" {
		t.Fatalf("unexpected wtLoaded with empty dataDirB: %+v", wtLoaded)
	}
}

func TestWindowsLegacyCaseInsensitiveCacheLookup(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("windows-only legacy case-insensitive test")
	}
	tmp := t.TempDir()
	norm := paths.NormalizeWorkspacePath(tmp)
	lowerDrive := strings.ToLower(norm[:1]) + norm[1:]
	slashPath := "/" + strings.ReplaceAll(lowerDrive, `\`, "/")

	dataDir := filepath.Join(tmp, "data")
	projectsDir := filepath.Join(dataDir, "projects")
	_ = os.MkdirAll(projectsDir, 0o755)
	legacy := model.ProjectRecord{
		ProjectID:     "legacywin001",
		WorkspacePath: lowerDrive,
		DisplayName:   "Legacy Win App",
		UpdatedAt:     "2026-12-29T00:00:00.000Z",
		Services:      []model.ServiceSpec{{ID: "dev", Name: "Dev", Command: "echo dev", ExpectedPort: intPtr(3000)}},
		Deliveries:    []model.DeliverySpec{},
	}
	if err := paths.WriteJSONAtomic(filepath.Join(projectsDir, "legacywin001.json"), legacy, 0o644); err != nil {
		t.Fatal(err)
	}

	store := NewStore(dataDir)
	loaded := store.GetProject(slashPath)
	if loaded == nil || loaded.DisplayName != "Legacy Win App" || loaded.ConfigSource != "local-cache" {
		t.Fatalf("legacy Windows cache lookup failed: %+v", loaded)
	}
}

func TestExplicitReposMultiRepoDiscoveryAndChildUpsert(t *testing.T) {
	tmp := t.TempDir()
	dataDir := filepath.Join(tmp, "data")
	store := NewStore(dataDir)

	// 1. Explicit repos[] enrichment
	monoWs := filepath.Join(tmp, "mono-explicit")
	_ = os.MkdirAll(filepath.Join(monoWs, "apps", "web"), 0o755)
	_ = os.MkdirAll(filepath.Join(monoWs, "apps", "api"), 0o755)
	initFakeGitRepo(t, filepath.Join(monoWs, "apps", "web"), "feat/ui")
	initFakeGitRepo(t, filepath.Join(monoWs, "apps", "api"), "main")

	if _, err := store.RegisterProject(
		monoWs,
		"Mono Platform",
		[]model.RepoSpec{
			{ID: "web", Name: "Web App", Path: "apps/web"},
			{ID: "api", Name: "API", Path: "apps/api", DefaultHidden: boolPtr(true)},
		},
		[]model.ServiceSpec{
			{ID: "web-dev", Repo: "web", Name: "Web", Command: "pnpm dev", Cwd: "apps/web", ExpectedPort: intPtr(5173)},
			{ID: "sb", Repo: "web", Name: "Storybook", Command: "pnpm sb", Cwd: "apps/web", AutoStart: boolPtr(false)},
		},
		[]model.DeliverySpec{
			{ID: "web-dist", Repo: "web", Name: "Dist", Command: "pnpm build", ArtifactPatterns: []string{"dist/**"}},
		},
	); err != nil {
		t.Fatal(err)
	}
	monoLoaded := store.GetProject(monoWs)
	if monoLoaded == nil || len(monoLoaded.Repos) != 2 {
		t.Fatalf("unexpected monoLoaded: %+v", monoLoaded)
	}
	if monoLoaded.Repos[0].Branch == nil || *monoLoaded.Repos[0].Branch != "feat/ui" {
		t.Fatalf("expected repo[0] branch feat/ui, got %v", monoLoaded.Repos[0].Branch)
	}
	if monoLoaded.Repos[1].DefaultHidden == nil || !*monoLoaded.Repos[1].DefaultHidden {
		t.Fatalf("expected repo[1] defaultHidden true")
	}

	// 2. Depth-1 multi-repo discovery + unregistered sibling git repo + collision-safe IDs
	parentWs := filepath.Join(tmp, "multi-parent")
	childA := filepath.Join(parentWs, "app-a")
	childB := filepath.Join(parentWs, "app-b")
	unregRepo := filepath.Join(parentWs, "unreg-lib")
	ignoredHidden := filepath.Join(parentWs, ".hidden-repo")
	ignoredNM := filepath.Join(parentWs, "node_modules", "pkg")

	for _, d := range []string{childA, childB, ignoredHidden, ignoredNM} {
		_ = os.MkdirAll(filepath.Join(d, ".agents"), 0o755)
	}
	initFakeGitRepo(t, childA, "feat/alpha")
	initFakeGitRepo(t, childB, "release/beta")
	initFakeGitRepo(t, unregRepo, "develop")

	_ = paths.WriteJSONAtomic(filepath.Join(childA, ".agents", "agy-runner.json"), map[string]any{
		"schemaVersion": 1,
		"displayName":   "Alpha Web",
		"services": []map[string]any{
			{"id": "web", "name": "Web A", "command": "pnpm dev", "cwd": "packages/ui", "expectedPort": 5173, "dependsOn": []string{"api"}},
			{"id": "api", "name": "API A", "command": "node api.mjs", "expectedPort": 3000},
		},
		"deliveries": []map[string]any{
			{"id": "dist", "name": "Dist A", "command": "pnpm build", "artifactPatterns": []string{"dist/**"}},
		},
	}, 0o644)
	_ = paths.WriteJSONAtomic(filepath.Join(childB, ".agents", "agy-runner.json"), map[string]any{
		"schemaVersion": 1,
		"displayName":   "Beta Admin",
		"services": []map[string]any{
			{"id": "web", "name": "Web B", "command": "pnpm dev", "expectedPort": 5174},
		},
		"deliveries": []map[string]any{},
	}, 0o644)
	_ = paths.WriteJSONAtomic(filepath.Join(ignoredHidden, ".agents", "agy-runner.json"), map[string]any{
		"schemaVersion": 1,
		"displayName":   "Hidden",
		"services":      []map[string]any{{"id": "x", "name": "X", "command": "echo x"}},
		"deliveries":    []map[string]any{},
	}, 0o644)

	discovered := store.GetProject(parentWs)
	if discovered == nil || discovered.ConfigSource != "multi-repo-discovered" {
		t.Fatalf("expected multi-repo-discovered, got %+v", discovered)
	}
	if len(discovered.Repos) != 3 {
		t.Fatalf("expected 3 repos (2 configured + 1 unregistered), got %+v", discovered.Repos)
	}
	if discovered.Repos[2].ID != "unreg-lib" || !discovered.Repos[2].Unregistered {
		t.Fatalf("expected unreg-lib marked Unregistered=true, got %+v", discovered.Repos[2])
	}

	svcByID := map[string]model.ServiceSpec{}
	for _, s := range discovered.Services {
		svcByID[s.ID] = s
	}
	if _, ok := svcByID["app-a:web"]; !ok {
		t.Fatalf("expected collision-prefixed app-a:web, got %+v", svcByID)
	}
	if _, ok := svcByID["app-b:web"]; !ok {
		t.Fatalf("expected collision-prefixed app-b:web, got %+v", svcByID)
	}
	if _, ok := svcByID["api"]; !ok {
		t.Fatalf("expected unique id api to stay unprefixed")
	}
	if svcByID["app-a:web"].Cwd != "app-a/packages/ui" {
		t.Fatalf("app-a:web cwd = %q, want app-a/packages/ui", svcByID["app-a:web"].Cwd)
	}
	if len(svcByID["app-a:web"].DependsOn) != 1 || svcByID["app-a:web"].DependsOn[0] != "api" {
		t.Fatalf("unexpected dependsOn: %+v", svcByID["app-a:web"].DependsOn)
	}
	if svcByID["app-b:web"].Cwd != "app-b" {
		t.Fatalf("app-b:web cwd = %q, want app-b", svcByID["app-b:web"].Cwd)
	}

	// UpsertService on multi-repo-discovered updates child portable config & strips prefixes
	updatedDiscovered, err := store.UpsertService(parentWs, model.ServiceSpec{
		ID:           "app-a:web",
		Repo:         "app-a",
		Name:         "Web A Renamed",
		Command:      "pnpm dev --host",
		Cwd:          "app-a/packages/ui-v2",
		ExpectedPort: intPtr(5188),
	})
	if err != nil {
		t.Fatal(err)
	}
	if updatedDiscovered.ConfigSource != "multi-repo-discovered" {
		t.Fatalf("expected configSource to stay multi-repo-discovered, got %q", updatedDiscovered.ConfigSource)
	}
	if _, err := os.Stat(filepath.Join(parentWs, ".agents", "agy-runner.json")); err == nil {
		t.Fatalf("parent workspace must not get a root portable config")
	}
	var childACfg map[string]any
	if !paths.ReadJSONFile(filepath.Join(childA, ".agents", "agy-runner.json"), &childACfg) {
		t.Fatal("failed reading childA portable config")
	}
	foundChildWeb := false
	for _, item := range childACfg["services"].([]any) {
		m := item.(map[string]any)
		if m["id"] == "web" {
			foundChildWeb = true
			if m["name"] != "Web A Renamed" || m["cwd"] != "packages/ui-v2" {
				t.Fatalf("unexpected childA web entry: %#v", m)
			}
			if _, hasRepo := m["repo"]; hasRepo {
				t.Fatalf("child config must not retain redundant repo field")
			}
		}
	}
	if !foundChildWeb {
		t.Fatalf("childA config lost raw id 'web'")
	}

	// 3. Worktree precedence: git root with worktree inheritance MUST NOT be shadowed by single child config,
	//    while non-inheriting git root with >=2 child configs discovers multi-repo.
	gitRoot := filepath.Join(tmp, "git-multi-root")
	initFakeGitRepo(t, gitRoot, "main")
	for _, ch := range []string{"sub-1", "sub-2"} {
		_ = os.MkdirAll(filepath.Join(gitRoot, ch, ".agents"), 0o755)
		_ = paths.WriteJSONAtomic(filepath.Join(gitRoot, ch, ".agents", "agy-runner.json"), map[string]any{
			"schemaVersion": 1,
			"displayName":   ch,
			"services":      []map[string]any{{"id": "s-" + ch, "name": ch, "command": "echo " + ch}},
			"deliveries":    []map[string]any{},
		}, 0o644)
	}
	gitDiscovered := store.GetProject(gitRoot)
	if gitDiscovered == nil || gitDiscovered.ConfigSource != "multi-repo-discovered" || len(gitDiscovered.Repos) != 2 {
		t.Fatalf("expected non-inheriting git root with 2 child configs to discover multi-repo, got %+v", gitDiscovered)
	}
}
