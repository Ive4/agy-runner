package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"agy-runner/internal/demo"
	"agy-runner/internal/mcp"
	"agy-runner/internal/model"
	"agy-runner/internal/paths"
	"agy-runner/internal/portprobe"
	"agy-runner/internal/preview"
	"agy-runner/internal/registry"
	"agy-runner/internal/sidecar"
	"agy-runner/internal/slot"
	"agy-runner/internal/uiprefs"
)

func postJSON(t *testing.T, url string, body map[string]any, origin string) (int, map[string]any) {
	t.Helper()
	b, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("marshal body: %v", err)
	}
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(b))
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("POST %s failed: %v", url, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read response: %v", err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("unmarshal response %q: %v", string(raw), err)
	}
	return resp.StatusCode, out
}

func TestEndToEndSidecarMCPSlotDaemon(t *testing.T) {
	tmp := t.TempDir()
	dataDir := filepath.Join(tmp, "data")
	wsA := filepath.Join(tmp, "repo-a")
	wsB := filepath.Join(tmp, "repo-b")
	for _, d := range []string{dataDir, wsA, wsB} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", d, err)
		}
	}

	regStore := registry.NewStore(dataDir)
	uiStore := uiprefs.NewStore(dataDir)
	prober := portprobe.New()
	var srvRef *sidecar.Server
	pm := newProcessManager(regStore, uiStore, prober, func(_ string) {
		if srvRef != nil && srvRef.Runtime != nil {
			srvRef.Runtime.BumpVersion()
		}
	})
	demoCtrl := demo.New(demo.Options{
		OnChange: func(_ string) {
			if srvRef != nil && srvRef.Runtime != nil {
				srvRef.Runtime.BumpVersion()
			}
		},
	})

	ctx := context.Background()
	srv, err := sidecar.StartStandaloneServer(ctx, sidecar.RuntimeConfig{
		RegistryStore:           regStore,
		UiPrefsStore:            uiStore,
		StaticPreview:           preview.New(),
		ProcessManager:          pm,
		DemoController:          demoCtrl,
		DiscoverChildGitReposFn: paths.DiscoverChildGitRepos,
		NormalizePathFn:         paths.NormalizeWorkspacePath,
		NormalizePathsFn:        paths.NormalizeWorkspacePaths,
		ComputeMultiRootIDFn:    paths.ComputeMultiRootProjectID,
		OpenExternalFn:          func(string) error { return nil },
		DataDir:                 dataDir,
		Port:                    "0",
		Env:                     map[string]string{}, // Isolated: never touch host LS or ~/.gemini
		Stdout:                  io.Discard,
	})
	if err != nil {
		t.Fatalf("StartStandaloneServer failed: %v", err)
	}
	srvRef = srv
	daemonPath := paths.ResolveDaemonInfoPath(dataDir)
	if !fileExists(daemonPath) {
		t.Fatalf("expected daemon.json at %s", daemonPath)
	}

	mcpSrv := mcp.NewServer(mcp.Config{
		DataDir:       dataDir,
		RegistryStore: regStore,
		UiPrefsStore:  uiStore,
		ProcessManagerFactory: func(rs model.RegistryStore, _ string, us model.UiPrefsStore) model.ProcessManager {
			return newProcessManager(rs, us, portprobe.New(), nil)
		},
	})
	slotH := slot.NewHandler(slot.Config{
		DataDir:       dataDir,
		RegistryStore: regStore,
		UiPrefsStore:  uiStore,
		ProcessManagerFactory: func(rs model.RegistryStore, _ string, us model.UiPrefsStore) model.ProcessManager {
			return newProcessManager(rs, us, portprobe.New(), nil)
		},
		ComputeMultiRootIDFn: paths.ComputeMultiRootProjectID,
		NormalizePathsFn:     paths.NormalizeWorkspacePaths,
	})

	// 1. Register project A via MCP over loopback daemon
	regRes, err := mcpSrv.HandleToolCall(ctx, "runner_register_project", map[string]any{
		"workspacePath": wsA,
		"displayName":   "Repo A",
		"services": []any{
			map[string]any{
				"id":           "api",
				"name":         "API",
				"command":      "echo api",
				"expectedPort": 49123,
			},
		},
		"deliveries": []any{
			map[string]any{
				"id":      "build",
				"name":    "Build",
				"command": "echo build",
			},
		},
	})
	if err != nil {
		t.Fatalf("runner_register_project failed: %v", err)
	}
	if ok, _ := regRes["ok"].(bool); !ok {
		t.Fatalf("expected ok=true from register, got %#v", regRes)
	}
	if online, _ := regRes["daemonOnline"].(bool); !online {
		t.Fatalf("expected daemonOnline=true, got %#v", regRes)
	}
	if !fileExists(paths.ResolveProjectConfigPath(wsA)) {
		t.Fatalf("expected portable config .agents/agy-runner.json in %s", wsA)
	}

	// 2. Get project via MCP over daemon
	getRes, err := mcpSrv.HandleToolCall(ctx, "runner_get_project", map[string]any{
		"workspacePath": wsA,
	})
	if err != nil {
		t.Fatalf("runner_get_project failed: %v", err)
	}
	if online, _ := getRes["daemonOnline"].(bool); !online {
		t.Fatalf("expected daemonOnline=true from get_project, got %#v", getRes)
	}
	viewMap, _ := getRes["view"].(map[string]any)
	if reg, _ := viewMap["registered"].(bool); !reg {
		t.Fatalf("expected registered=true in view, got %#v", viewMap)
	}

	// 3. Slot overview render against live daemon
	slotResp := slotH.Handle(ctx, model.SlotRequest{
		ID:             1,
		Op:             "render",
		Slot:           "overview",
		WorkspacePaths: []string{wsA, wsB},
		Language:       "zh-CN",
	})
	if !slotResp.OK {
		t.Fatalf("slot render failed: %+v", slotResp)
	}
	if len(slotResp.Rows) == 0 {
		t.Fatalf("expected non-empty slot rows, got %+v", slotResp)
	}

	// 4. /api/events long-poll: timeout returns changed=false WITHOUT view; bump wakes immediately with changed=true
	initialVer := srv.Runtime.Version()
	status, evTimeout := postJSON(t, srv.URL+"/api/events", map[string]any{
		"workspacePath": wsA,
		"since":         initialVer,
		"timeoutMs":     500,
	}, srv.URL)
	if status != http.StatusOK {
		t.Fatalf("expected 200 from /api/events timeout, got %d (%#v)", status, evTimeout)
	}
	if changed, _ := evTimeout["changed"].(bool); changed {
		t.Fatalf("expected changed=false on timeout, got %#v", evTimeout)
	}
	if _, hasView := evTimeout["view"]; hasView {
		t.Fatalf("expected view omitted on /api/events timeout, got %#v", evTimeout)
	}

	doneCh := make(chan map[string]any, 1)
	go func() {
		_, body := postJSON(t, srv.URL+"/api/events", map[string]any{
			"workspacePath": wsA,
			"since":         initialVer,
			"timeoutMs":     4000,
		}, srv.URL)
		doneCh <- body
	}()
	time.Sleep(80 * time.Millisecond)
	srv.Runtime.BumpVersion()
	select {
	case evWake := <-doneCh:
		if changed, _ := evWake["changed"].(bool); !changed {
			t.Fatalf("expected changed=true after BumpVersion, got %#v", evWake)
		}
		if _, hasView := evWake["view"]; !hasView {
			t.Fatalf("expected view included when changed=true, got %#v", evWake)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("/api/events did not wake up after BumpVersion")
	}

	// 5. set_view, control_scope, list_running via MCP over daemon
	svRes, err := mcpSrv.HandleToolCall(ctx, "runner_set_view", map[string]any{
		"workspacePath": wsA,
		"ptFilter":      "running",
	})
	if err != nil || svRes["ok"] != true {
		t.Fatalf("runner_set_view failed: res=%#v err=%v", svRes, err)
	}
	csRes, err := mcpSrv.HandleToolCall(ctx, "runner_control_scope", map[string]any{
		"workspacePath": wsA,
		"action":        "stop_visible",
	})
	if err != nil || csRes["ok"] != true {
		t.Fatalf("runner_control_scope failed: res=%#v err=%v", csRes, err)
	}
	lrRes, err := mcpSrv.HandleToolCall(ctx, "runner_list_running", map[string]any{
		"workspacePath": wsA,
	})
	if err != nil || lrRes["ok"] != true {
		t.Fatalf("runner_list_running failed: res=%#v err=%v", lrRes, err)
	}

	// 6. Demo action endpoint
	status, demoRes := postJSON(t, srv.URL+"/api/demo/action", map[string]any{
		"demo":     true,
		"scenario": "daily",
		"action":   "select_scenario",
	}, srv.URL)
	if status != http.StatusOK || demoRes["ok"] != true {
		t.Fatalf("demo action failed: status=%d body=%#v", status, demoRes)
	}

	// 7. Clean shutdown removes daemon.json
	if err := srv.Close(ctx); err != nil {
		t.Fatalf("srv.Close failed: %v", err)
	}
	if fileExists(daemonPath) {
		t.Fatalf("expected daemon.json removed after Close, still exists at %s", daemonPath)
	}
}
