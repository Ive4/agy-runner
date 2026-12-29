package uiprefs

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"agy-runner/internal/model"
	"agy-runner/internal/paths"
)

func boolPtr(v bool) *bool  { return &v }
func strPtr(v string) *string { return &v }

func TestUiPrefsDefaultsDeclarativeOpsAndPersistence(t *testing.T) {
	tmp := t.TempDir()
	dataDir := filepath.Join(tmp, "data")
	workspace := filepath.Join(tmp, "mono")
	_ = os.MkdirAll(workspace, 0o755)

	if got := MakeItemPrefKey("web", "vite"); got != "web:vite" {
		t.Fatalf("MakeItemPrefKey(web, vite) = %q", got)
	}
	if got := MakeItemPrefKey("", "vite"); got != "vite" {
		t.Fatalf("MakeItemPrefKey('', vite) = %q", got)
	}

	store := NewStore(dataDir)
	project := &model.Project{
		Repos: []model.RepoSpec{
			{ID: "web-client", Name: "web-client", Path: "web-client"},
			{ID: "api-gateway", Name: "api-gateway", Path: "api-gateway"},
			{ID: "docs-site", Name: "docs-site", Path: "docs-site", DefaultHidden: boolPtr(true)},
		},
		Services: []model.ServiceSpec{
			{ID: "vite", Repo: "web-client", Name: "Vite", Command: "pnpm dev"},
			{ID: "storybook", Repo: "web-client", Name: "Storybook", Command: "pnpm sb", AutoStart: boolPtr(false)},
			{ID: "api", Repo: "api-gateway", Name: "API", Command: "node api.mjs"},
		},
	}

	// Defaults derived from defaultHidden & autoStart:false
	defaults := store.GetPrefs(workspace, project)
	if defaults.SchemaVersion != 1 || defaults.UpdatedAt != nil || defaults.PtFilter != nil {
		t.Fatalf("unexpected defaults header: %+v", defaults)
	}
	if !reflect.DeepEqual(defaults.CollapsedRepos, []string{}) ||
		!reflect.DeepEqual(defaults.HiddenRepos, []string{"docs-site"}) ||
		!reflect.DeepEqual(defaults.HiddenItems, []string{}) ||
		!reflect.DeepEqual(defaults.StartupExcludedItems, []string{"web-client:storybook"}) {
		t.Fatalf("unexpected default lists: %+v", defaults)
	}

	// Ensure JSON marshaling never emits null for slices
	rawDef, _ := json.Marshal(defaults)
	if strings.Contains(string(rawDef), `"collapsedRepos":null`) || strings.Contains(string(rawDef), `"hiddenItems":null`) {
		t.Fatalf("serialized defaults contain null slice: %s", string(rawDef))
	}

	// Step 1: onlyRepos + collapseRepos + hideItems + ptFilter
	step1, err := store.UpdatePrefs(workspace, model.UiPrefsPatch{
		OnlyRepos:     []string{"web-client"},
		CollapseRepos: []string{"web-client"},
		HideItems:     []string{"web-client:storybook"},
		PtFilter:      strPtr("service"),
		HasPtFilter:   true,
	}, project)
	if err != nil {
		t.Fatal(err)
	}
	if step1.UpdatedAt == nil || *step1.UpdatedAt == "" {
		t.Fatalf("expected updatedAt to be populated")
	}
	if !reflect.DeepEqual(step1.HiddenRepos, []string{"api-gateway", "docs-site"}) ||
		!reflect.DeepEqual(step1.CollapsedRepos, []string{"web-client"}) ||
		!reflect.DeepEqual(step1.HiddenItems, []string{"web-client:storybook"}) ||
		step1.PtFilter == nil || *step1.PtFilter != "service" {
		t.Fatalf("unexpected step1: %+v", step1)
	}

	// Atomic persistence & no leftover .tmp files
	prefsPath := paths.ResolveUiPrefsPath(dataDir, paths.ComputeProjectID(workspace))
	entries, err := os.ReadDir(filepath.Dir(prefsPath))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".tmp") {
			t.Fatalf("leftover tmp file: %s", e.Name())
		}
	}

	// Step 2: showRepos, hideRepos, expandRepos, showItems, setAutoStart, ptFilter delivery
	step2, err := store.UpdatePrefs(workspace, model.UiPrefsPatch{
		ShowRepos:   []string{"api-gateway"},
		HideRepos:   []string{"web-client"},
		ExpandRepos: []string{"web-client"},
		ShowItems:   []string{"web-client:storybook"},
		SetAutoStart: map[string]bool{
			"web-client:storybook": true,
			"api":                  false, // bare id resolves to api-gateway:api
		},
		PtFilter:    strPtr("delivery"),
		HasPtFilter: true,
	}, project)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(step2.HiddenRepos, []string{"docs-site", "web-client"}) ||
		!reflect.DeepEqual(step2.CollapsedRepos, []string{}) ||
		!reflect.DeepEqual(step2.HiddenItems, []string{}) ||
		!reflect.DeepEqual(step2.StartupExcludedItems, []string{"api-gateway:api"}) ||
		step2.PtFilter == nil || *step2.PtFilter != "delivery" {
		t.Fatalf("unexpected step2: %+v", step2)
	}

	// Step 3: explicit ptFilter: null via JSON unmarshal clears ptFilter
	var clearPatch model.UiPrefsPatch
	if err := json.Unmarshal([]byte(`{"ptFilter": null}`), &clearPatch); err != nil {
		t.Fatal(err)
	}
	if !clearPatch.HasPtFilter || clearPatch.PtFilter != nil {
		t.Fatalf("expected HasPtFilter=true and PtFilter=nil, got %+v", clearPatch)
	}
	step3, err := store.UpdatePrefsByProjectID(paths.ComputeProjectID(workspace), clearPatch, project)
	if err != nil {
		t.Fatal(err)
	}
	if step3.PtFilter != nil {
		t.Fatalf("expected ptFilter cleared to nil, got %v", *step3.PtFilter)
	}
	// Other fields preserved when omitted
	if !reflect.DeepEqual(step3.HiddenRepos, []string{"docs-site", "web-client"}) {
		t.Fatalf("omitted fields must be preserved: %+v", step3)
	}

	// Step 4: reset restores project defaults
	afterReset, err := store.UpdatePrefs(workspace, model.UiPrefsPatch{Reset: true}, project)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(afterReset.HiddenRepos, []string{"docs-site"}) ||
		!reflect.DeepEqual(afterReset.CollapsedRepos, []string{}) ||
		!reflect.DeepEqual(afterReset.HiddenItems, []string{}) ||
		!reflect.DeepEqual(afterReset.StartupExcludedItems, []string{"web-client:storybook"}) ||
		afterReset.PtFilter != nil {
		t.Fatalf("unexpected afterReset: %+v", afterReset)
	}
}
