package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"agy-runner/internal/artifact"
	"agy-runner/internal/demo"
	"agy-runner/internal/envloader"
	"agy-runner/internal/handoff"
	"agy-runner/internal/mcp"
	"agy-runner/internal/model"
	"agy-runner/internal/paths"
	"agy-runner/internal/portprobe"
	"agy-runner/internal/preview"
	"agy-runner/internal/procman"
	"agy-runner/internal/registry"
	"agy-runner/internal/sidecar"
	"agy-runner/internal/slot"
	"agy-runner/internal/uiprefs"
)

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	sub := "sidecar"
	subArgs := args
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		switch args[0] {
		case "sidecar", "mcp", "slot", "bench":
			sub = args[0]
			subArgs = args[1:]
		}
	}

	switch sub {
	case "sidecar":
		if err := runSidecar(subArgs); err != nil {
			fmt.Fprintf(os.Stderr, "[agy-runner] error: %v\n", err)
			return 1
		}
	case "mcp":
		if err := runMCP(); err != nil {
			fmt.Fprintf(os.Stderr, "[agy-runner] mcp error: %v\n", err)
			return 1
		}
	case "slot":
		if err := runSlot(); err != nil {
			fmt.Fprintf(os.Stderr, "[agy-runner] slot error: %v\n", err)
			return 1
		}
	case "bench":
		if err := runBench(subArgs); err != nil {
			fmt.Fprintf(os.Stderr, "[agy-runner] bench error: %v\n", err)
			return 1
		}
	default:
		fmt.Fprintf(os.Stderr, "usage: agy-runner [sidecar|mcp|slot|bench] [args...]\n")
		return 2
	}
	return 0
}

func resolvePluginRoot() string {
	if envRoot := strings.TrimSpace(os.Getenv("AGY_RUNNER_ROOT")); envRoot != "" {
		if abs, err := filepath.Abs(envRoot); err == nil {
			return abs
		}
		return envRoot
	}
	if exe, err := os.Executable(); err == nil {
		if realExe, err := filepath.EvalSymlinks(exe); err == nil {
			exe = realExe
		}
		// Binary typically lives in <pluginRoot>/bin/agy-runner(.exe).
		parent := filepath.Dir(filepath.Dir(exe))
		if fileExists(filepath.Join(parent, "sidecars", "runner", "public", "index.html")) {
			return parent
		}
		exeDir := filepath.Dir(exe)
		if fileExists(filepath.Join(exeDir, "sidecars", "runner", "public", "index.html")) {
			return exeDir
		}
	}
	if cwd, err := os.Getwd(); err == nil {
		return cwd
	}
	return "."
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func newProcessManager(
	regStore model.RegistryStore,
	uiStore model.UiPrefsStore,
	prober *portprobe.Prober,
	onChange func(workspacePath string),
) *procman.Manager {
	if prober == nil {
		prober = portprobe.New()
	}
	return procman.New(procman.Options{
		Registry:         regStore,
		UiPrefs:          uiStore,
		PortProbe:        prober,
		EnvLoader:        envloader.NewLoader(),
		ArtifactVerifier: artifact.New(),
		StaticPreview:    preview.New(),
		OnChange:         onChange,
	})
}

func runSidecar(args []string) error {
	pluginRoot := resolvePluginRoot()
	dataDir := paths.ResolveDataDir()
	regStore := registry.NewStore(dataDir)
	uiStore := uiprefs.NewStore(dataDir)
	staticPreview := preview.New()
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

	cfg := sidecar.RuntimeConfig{
		RegistryStore:           regStore,
		UiPrefsStore:            uiStore,
		StaticPreview:           staticPreview,
		ProcessManager:          pm,
		DemoController:          demoCtrl,
		DiscoverChildGitReposFn: paths.DiscoverChildGitRepos,
		NormalizePathFn:         paths.NormalizeWorkspacePath,
		NormalizePathsFn:        paths.NormalizeWorkspacePaths,
		ComputeMultiRootIDFn:    paths.ComputeMultiRootProjectID,
		OpenExternalFn:          sidecar.OpenExternalURL,
		DataDir:                 dataDir,
		PublicDir:               filepath.Join(pluginRoot, "sidecars", "runner", "public"),
		LogoSVGPath:             filepath.Join(pluginRoot, "assets", "logo.svg"),
		Stdout:                  os.Stdout,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	srv, err := sidecar.BootRunnerServer(ctx, args, cfg)
	if err != nil {
		return err
	}
	srvRef = srv

	<-ctx.Done()

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	return srv.Close(shutdownCtx)
}

func runMCP() error {
	dataDir := paths.ResolveDataDir()
	regStore := registry.NewStore(dataDir)
	uiStore := uiprefs.NewStore(dataDir)
	srv := mcp.NewServer(mcp.Config{
		DataDir:       dataDir,
		RegistryStore: regStore,
		UiPrefsStore:  uiStore,
		ProcessManagerFactory: func(rs model.RegistryStore, _ string, us model.UiPrefsStore) model.ProcessManager {
			return newProcessManager(rs, us, portprobe.New(), nil)
		},
	})
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return srv.RunStdio(ctx, os.Stdin, os.Stdout)
}

func runSlot() error {
	dataDir := paths.ResolveDataDir()
	regStore := registry.NewStore(dataDir)
	uiStore := uiprefs.NewStore(dataDir)
	h := slot.NewHandler(slot.Config{
		DataDir:       dataDir,
		RegistryStore: regStore,
		UiPrefsStore:  uiStore,
		ProcessManagerFactory: func(rs model.RegistryStore, _ string, us model.UiPrefsStore) model.ProcessManager {
			return newProcessManager(rs, us, portprobe.New(), nil)
		},
		ComputeMultiRootIDFn: paths.ComputeMultiRootProjectID,
		NormalizePathsFn:     paths.NormalizeWorkspacePaths,
		OnAIRegisterFn: func(ctx context.Context, req model.SlotRequest, wsList []string, dir string, isZh bool) slot.RegisterResult {
			return defaultSlotAIRegister(ctx, regStore, req, wsList, dir, isZh)
		},
	})
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return h.RunStdio(ctx, os.Stdin, os.Stdout)
}

func defaultSlotAIRegister(
	ctx context.Context,
	regStore model.RegistryStore,
	req model.SlotRequest,
	wsList []string,
	dataDir string,
	isZh bool,
) slot.RegisterResult {
	primary := ""
	if len(wsList) > 0 {
		primary = wsList[0]
	}
	res := sidecar.CallDaemon(ctx, nil, dataDir, "ai-handoff", map[string]any{
		"workspacePath":  primary,
		"workspacePaths": wsList,
		"mode":           "register",
		"conversationId": strings.TrimSpace(req.ConversationID),
	}, 12*time.Second)
	if res.Available {
		if dispatched, _ := res.Data["dispatched"].(bool); dispatched {
			mode, _ := res.Data["mode"].(string)
			msg := "已发给当前对话"
			if !isZh {
				msg = "Sent to chat"
			}
			if mode == "new_conversation" {
				if isZh {
					msg = "已新建对话"
				} else {
					msg = "Started AI chat"
				}
			}
			return slot.RegisterResult{OK: true, Message: msg, Dispatched: true}
		}
	}

	if primary == "" {
		return slot.RegisterResult{OK: false, Message: "No workspace", Dispatched: false}
	}
	// Offline fallback: build register prompt and attempt direct dispatch.
	pm := newProcessManager(regStore, uiprefs.NewStore(dataDir), portprobe.New(), nil)
	var prompt, title string
	if len(wsList) >= 2 {
		_, entries, _ := pm.BuildMultiRootEntries(wsList)
		displayName := primary
		if len(entries) > 0 {
			displayName = fmt.Sprintf("%s +%d", entries[0].Name, len(entries)-1)
		}
		prompt = handoff.BuildRegisterPrompt(model.BuildRegisterPromptOptions{
			WorkspacePath:  primary,
			WorkspacePaths: wsList,
			DisplayName:    displayName,
			RootEntries:    entries,
		})
		title = "AI 注册 · " + displayName
	} else {
		proj := regStore.GetProject(primary)
		displayName := filepath.Base(primary)
		if proj != nil && proj.DisplayName != "" {
			displayName = proj.DisplayName
		}
		children := paths.DiscoverChildGitRepos(primary)
		if len(children) < 2 {
			children = nil
		}
		prompt = handoff.BuildRegisterPrompt(model.BuildRegisterPromptOptions{
			WorkspacePath:      primary,
			DisplayName:        displayName,
			DiscoveredGitRepos: children,
		})
		title = "AI 注册 · " + displayName
	}
	out := handoff.DispatchAITask(ctx, model.DispatchAITaskOptions{
		Prompt:         prompt,
		Title:          title,
		ConversationID: strings.TrimSpace(req.ConversationID),
		ProjectID:      strings.TrimSpace(os.Getenv("ANTIGRAVITY_PROJECT_ID")),
	})
	if out.Dispatched {
		msg := "已发给当前对话"
		if !isZh {
			msg = "Sent to chat"
		}
		if out.Mode == "new_conversation" {
			if isZh {
				msg = "已新建对话"
			} else {
				msg = "Started AI chat"
			}
		}
		return slot.RegisterResult{OK: true, Message: msg, Dispatched: true}
	}
	msg := "请在 AGY Runner 面板中复制提示词"
	if !isZh {
		msg = "Open AGY Runner to copy prompt"
	}
	return slot.RegisterResult{OK: true, Message: msg, Dispatched: false}
}

func runBench(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: agy-runner bench <ws1> [ws2 ...]")
	}
	wsList := paths.NormalizeWorkspacePaths(args, "")
	if len(wsList) == 0 {
		return fmt.Errorf("no valid workspace paths provided")
	}
	dataDir := paths.ResolveDataDir()
	regStore := registry.NewStore(dataDir)
	uiStore := uiprefs.NewStore(dataDir)
	prober := portprobe.New()
	pm := newProcessManager(regStore, uiStore, prober, nil)
	ctx := context.Background()

	// 1. Cold GetMultiRootProjectView
	t0 := time.Now()
	viewCold, err := pm.GetMultiRootProjectView(ctx, wsList)
	coldDur := time.Since(t0)
	if err != nil {
		return fmt.Errorf("cold GetMultiRootProjectView failed: %w", err)
	}

	// 2. Immediate cached GetMultiRootProjectView
	t1 := time.Now()
	_, err = pm.GetMultiRootProjectView(ctx, wsList)
	cachedDur := time.Since(t1)
	if err != nil {
		return fmt.Errorf("cached GetMultiRootProjectView failed: %w", err)
	}

	// 3. Forced-fresh Snapshot + GetMultiRootProjectView
	t2 := time.Now()
	if _, err := prober.Snapshot(ctx, true); err != nil {
		return fmt.Errorf("forced-fresh Snapshot failed: %w", err)
	}
	snapDur := time.Since(t2)
	t3 := time.Now()
	_, err = pm.GetMultiRootProjectView(ctx, wsList)
	afterSnapDur := time.Since(t3)
	if err != nil {
		return fmt.Errorf("post-snapshot GetMultiRootProjectView failed: %w", err)
	}

	fmt.Printf("dataDir: %s\n", dataDir)
	fmt.Printf("workspaces (%d): %s\n", len(wsList), strings.Join(wsList, ", "))
	fmt.Printf("counts: repos=%d services=%d deliveries=%d\n", len(viewCold.Repos), len(viewCold.Services), len(viewCold.Deliveries))
	fmt.Printf("cold_ms: %.3f\n", float64(coldDur.Microseconds())/1000.0)
	fmt.Printf("cached_ms: %.3f\n", float64(cachedDur.Microseconds())/1000.0)
	fmt.Printf("forced_fresh_snapshot_ms: %.3f\n", float64(snapDur.Microseconds())/1000.0)
	fmt.Printf("forced_fresh_total_ms: %.3f\n", float64((snapDur+afterSnapDur).Microseconds())/1000.0)
	fmt.Println("services:")
	for _, svc := range viewCold.Services {
		port := 0
		if svc.ExpectedPort != nil {
			port = *svc.ExpectedPort
		}
		extra := ""
		if svc.ConflictOwner != nil && *svc.ConflictOwner != "" {
			extra = *svc.ConflictOwner
		} else if svc.ActiveURL != nil && *svc.ActiveURL != "" {
			extra = *svc.ActiveURL
		}
		if extra != "" {
			fmt.Printf("  %s:%d=%s(%s)\n", svc.ID, port, svc.Status, extra)
		} else {
			fmt.Printf("  %s:%d=%s\n", svc.ID, port, svc.Status)
		}
	}
	return nil
}
