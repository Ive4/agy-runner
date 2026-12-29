package demo

import (
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"agy-runner/internal/model"
)

func TestAllSixScenariosAndDefaults(t *testing.T) {
	c := New(Options{})
	t.Cleanup(c.Dispose)

	if c.GetScenarioID() != DefaultScenarioID {
		t.Fatalf("expected default %q, got %q", DefaultScenarioID, c.GetScenarioID())
	}
	if got := NormalizeScenarioID("nonexistent"); got != DefaultScenarioID {
		t.Fatalf("expected fallback %q, got %q", DefaultScenarioID, got)
	}

	list := c.ListScenarios()
	if len(list) != 6 {
		t.Fatalf("expected 6 scenarios, got %d", len(list))
	}

	wantIDs := []string{"unregistered", "daily", "wild-and-conflict", "error-self-heal", "worktree-global", "multi-repo"}
	for i, id := range wantIDs {
		if list[i].ID != id {
			t.Fatalf("scenario[%d] = %q, want %q", i, list[i].ID, id)
		}
		view := c.SelectScenario(id)
		if c.GetScenarioID() != id {
			t.Fatalf("expected active scenario %q, got %q", id, c.GetScenarioID())
		}
		raw, err := json.Marshal(view)
		if err != nil {
			t.Fatalf("marshal scenario %s: %v", id, err)
		}
		if strings.Contains(string(raw), ":null") && strings.Contains(string(raw), `"services":null`) {
			t.Fatalf("scenario %s has null services slice", id)
		}
	}

	mr := c.GetProjectView("multi-repo")
	if len(mr.Repos) != 5 || len(mr.Services) != 6 || len(mr.Deliveries) != 2 || len(mr.OtherRunning) != 2 {
		t.Fatalf("unexpected multi-repo counts: repos=%d svcs=%d dels=%d other=%d",
			len(mr.Repos), len(mr.Services), len(mr.Deliveries), len(mr.OtherRunning))
	}
}

func TestDeepCloneSafety(t *testing.T) {
	c := New(Options{InitialScenario: "multi-repo"})
	t.Cleanup(c.Dispose)

	v1 := c.GetProjectView("multi-repo")
	v1.DisplayName = "MUTATED"
	v1.Services[0].Name = "MUTATED-SVC"
	*v1.Services[0].ActivePort = 9999
	v1.UiPrefs.HiddenRepos[0] = "mutated-repo"
	v1.Deliveries[1].Artifact.Name = "mutated.dmg"

	v2 := c.GetProjectView("multi-repo")
	if v2.DisplayName != "acme-platform" {
		t.Fatalf("DisplayName mutated: %q", v2.DisplayName)
	}
	if v2.Services[0].Name != "Web 前端" {
		t.Fatalf("service name mutated: %q", v2.Services[0].Name)
	}
	if *v2.Services[0].ActivePort != 5174 {
		t.Fatalf("activePort mutated: %d", *v2.Services[0].ActivePort)
	}
	if v2.UiPrefs.HiddenRepos[0] != "admin-portal" {
		t.Fatalf("hiddenRepos mutated: %q", v2.UiPrefs.HiddenRepos[0])
	}
	if v2.Deliveries[1].Artifact.Name != "Acme-0.9.0.dmg" {
		t.Fatalf("artifact mutated: %q", v2.Deliveries[1].Artifact.Name)
	}
}

func TestUpdateUiPrefsAndReset(t *testing.T) {
	c := New(Options{InitialScenario: "multi-repo"})
	t.Cleanup(c.Dispose)

	v := c.UpdateUiPrefs(model.UiPrefsPatch{
		OnlyRepos: []string{"web-client", "api-gateway"},
	}, "multi-repo")
	if len(v.UiPrefs.HiddenRepos) != 3 {
		t.Fatalf("expected 3 hidden repos, got %v", v.UiPrefs.HiddenRepos)
	}

	svcFilter := "service"
	v = c.UpdateUiPrefs(model.UiPrefsPatch{
		PtFilter:    &svcFilter,
		HasPtFilter: true,
		HideItems:   []string{"web-client:storybook"},
		SetAutoStart: map[string]bool{
			"api-gateway:worker": false,
		},
	}, "multi-repo")
	if v.UiPrefs.PtFilter == nil || *v.UiPrefs.PtFilter != "service" {
		t.Fatalf("expected ptFilter=service, got %v", v.UiPrefs.PtFilter)
	}

	// Explicit null reset on ptFilter
	v = c.UpdateUiPrefs(model.UiPrefsPatch{PtFilter: nil, HasPtFilter: true}, "multi-repo")
	if v.UiPrefs.PtFilter != nil {
		t.Fatalf("expected ptFilter=nil, got %v", *v.UiPrefs.PtFilter)
	}

	// Reset restores defaults
	v = c.UpdateUiPrefs(model.UiPrefsPatch{Reset: true}, "multi-repo")
	if len(v.UiPrefs.HiddenRepos) != 2 || len(v.UiPrefs.CollapsedRepos) != 1 || len(v.UiPrefs.HiddenItems) != 0 {
		t.Fatalf("unexpected prefs after reset: %+v", v.UiPrefs)
	}
}

func TestUpdateItemAndServiceActionsWithTimer(t *testing.T) {
	var mu sync.Mutex
	var events []string
	c := New(Options{
		InitialScenario: "multi-repo",
		OnChange: func(reason string) {
			mu.Lock()
			events = append(events, reason)
			mu.Unlock()
		},
	})
	t.Cleanup(c.Dispose)

	// Validation error
	bad := c.UpdateItem(model.DemoUpdateItemOptions{
		Kind: "service",
		Item: json.RawMessage(`{"id":"worker","name":"W","command":"   "}`),
	})
	if bad.OK || bad.Error == "" {
		t.Fatalf("expected validation error, got %+v", bad)
	}

	// Valid update with autoStart=false
	autoFalse := false
	upd := c.UpdateItem(model.DemoUpdateItemOptions{
		Kind:      "service",
		Item:      json.RawMessage(`{"id":"worker","name":"Worker Updated","command":"pnpm worker:v2","expectedPort":"3009"}`),
		AutoStart: &autoFalse,
	})
	if !upd.OK {
		t.Fatalf("expected ok update, got %+v", upd)
	}
	for _, s := range upd.View.Services {
		if s.ID == "worker" {
			if s.Name != "Worker Updated" || s.ExpectedPort == nil || *s.ExpectedPort != 3009 || s.AutoStart {
				t.Fatalf("unexpected updated worker: %+v", s)
			}
		}
	}

	// stop_hidden stops docs-dev (in hidden docs-site)
	stopHidden := c.PerformServiceAction(model.DemoServiceActionOptions{Action: "stop_hidden"})
	if !stopHidden.OK || stopHidden.StoppedCount != 1 {
		t.Fatalf("expected stop_hidden stoppedCount=1, got %+v", stopHidden)
	}

	// Start single service -> transitions starting -> running via timer
	res := c.PerformServiceAction(model.DemoServiceActionOptions{Action: "start", ItemID: "worker"})
	if !res.OK || res.StartedCount != 1 {
		t.Fatalf("expected start ok, got %+v", res)
	}
	for _, s := range res.View.Services {
		if s.ID == "worker" && s.Status != "starting" {
			t.Fatalf("expected starting, got %s", s.Status)
		}
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		v := c.GetProjectView("multi-repo")
		for _, s := range v.Services {
			if s.ID == "worker" && s.Status == "running" {
				goto Ready
			}
		}
		time.Sleep(30 * time.Millisecond)
	}
	t.Fatal("worker did not transition from starting to running")

Ready:
	mu.Lock()
	sawReady := false
	for _, e := range events {
		if e == "demo:service-ready:worker" {
			sawReady = true
		}
	}
	mu.Unlock()
	if !sawReady {
		t.Fatalf("expected demo:service-ready:worker callback, got %v", events)
	}
}

func TestDeliveryGlobalRegisterFixAndHandoff(t *testing.T) {
	c := New(Options{InitialScenario: "daily"})
	t.Cleanup(c.Dispose)

	// Delivery build & post_action
	b := c.PerformDeliveryAction(model.DemoDeliveryActionOptions{Action: "build", ItemID: "site"})
	if !b.OK || b.View.Deliveries[1].Status != "building" {
		t.Fatalf("expected site building, got %+v", b)
	}
	pa := c.PerformDeliveryAction(model.DemoDeliveryActionOptions{Action: "post_action", ItemID: "site", PostActionID: "preview-dist"})
	if !pa.OK || pa.PreviewURL != "https://example.com" {
		t.Fatalf("unexpected post_action: %+v", pa)
	}
	miss := c.PerformDeliveryAction(model.DemoDeliveryActionOptions{Action: "post_action", ItemID: "site", PostActionID: "nope"})
	if miss.OK {
		t.Fatal("expected error for missing post_action")
	}

	// Simulate register on unregistered scenario
	c.SelectScenario("unregistered")
	reg := c.SimulateRegister("unregistered")
	if !reg.Registered || len(reg.Services) != 2 || reg.Services[0].Status != "stopped" {
		t.Fatalf("unexpected simulateRegister: %+v", reg)
	}

	// Simulate AI fix on error-self-heal
	c.SelectScenario("error-self-heal")
	title, prompt := c.BuildHandoff(model.DemoBuildHandoffOptions{Mode: "fix", Kind: "service", ItemID: "api"})
	if !strings.Contains(title, "AI 修复") || !strings.Contains(prompt, "Probe timeout") {
		t.Fatalf("unexpected fix handoff: title=%q prompt=%q", title, prompt)
	}
	fixed := c.SimulateAIFix("", "", "error-self-heal")
	for _, s := range fixed.Services {
		if s.Status != "running" {
			t.Fatalf("expected service running after SimulateAIFix, got %+v", s)
		}
	}
	if fixed.Deliveries[0].Status != "delivered" {
		t.Fatalf("expected delivery delivered after SimulateAIFix, got %+v", fixed.Deliveries[0])
	}

	// Global actions on worktree-global
	c.SelectScenario("worktree-global")
	g1 := c.PerformGlobalAction(model.DemoGlobalActionOptions{Action: "stop_one", TargetWorkspacePath: "/Users/demo/marketing-site", ServiceID: "web"})
	if !g1.OK || len(g1.View.OtherRunning) != 1 {
		t.Fatalf("expected 1 remaining otherRunning, got %+v", g1.View.OtherRunning)
	}
	g2 := c.PerformGlobalAction(model.DemoGlobalActionOptions{Action: "stop_all"})
	if !g2.OK || len(g2.View.OtherRunning) != 0 {
		t.Fatalf("expected 0 remaining otherRunning, got %+v", g2.View.OtherRunning)
	}

	// Dispose cancels timers cleanly
	c.Reset("daily")
	c.PerformServiceAction(model.DemoServiceActionOptions{Action: "start", ItemID: "api", ScenarioID: "daily"})
	c.Dispose()
	time.Sleep(700 * time.Millisecond)
	v := c.GetProjectView("daily")
	if v.Services[1].Status != "starting" {
		t.Fatalf("expected timer canceled after Dispose, got status=%s", v.Services[1].Status)
	}
}
