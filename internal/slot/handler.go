package slot

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"agy-runner/internal/model"
)

const getProjectDaemonTimeout = 6000 * time.Millisecond

// RegisterResult represents the result of an injected OnAIRegisterFn callback.
type RegisterResult struct {
	OK         bool
	Message    string
	Dispatched bool
}

// Config configures the Powertools UI Slots v1 handler.
type Config struct {
	DataDir               string
	RegistryStore         model.RegistryStore
	UiPrefsStore          model.UiPrefsStore
	ProcessManagerFactory func(registryStore model.RegistryStore, dataDir string, uiPrefsStore model.UiPrefsStore) model.ProcessManager
	GetProjectViewFn      func(ctx context.Context, workspacePaths []string, dataDir string) (model.ProjectView, error)
	TriggerItemFn         func(ctx context.Context, workspacePaths []string, itemID, action, dataDir string) (ok bool, errMsg string)
	OnAIRegisterFn        func(ctx context.Context, req model.SlotRequest, wsList []string, dataDir string, isZh bool) RegisterResult
	OpenURLFn             func(rawURL string) error
	RevealPathFn          func(filePath string) error
	ComputeMultiRootIDFn  func(workspacePaths []string) string
	NormalizePathsFn      func(paths []string, single string) []string
	HTTPClient            *http.Client
}

// Handler implements the Powertools UI Slots v1 protocol.
type Handler struct {
	cfg Config
}

// NewHandler constructs a new slot Handler.
func NewHandler(cfg Config) *Handler {
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = &http.Client{}
	}
	return &Handler{cfg: cfg}
}

func boolPtr(b bool) *bool { return &b }

func isZhLanguage(lang string) bool {
	trimmed := strings.ToLower(strings.TrimSpace(lang))
	return trimmed == "" || strings.HasPrefix(trimmed, "zh")
}

func isHTTPURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return false
	}
	s := strings.ToLower(u.Scheme)
	return s == "http" || s == "https"
}

func openURLPlatform(rawURL string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", rawURL)
	case "windows":
		cmd = exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", rawURL)
	default:
		cmd = exec.Command("xdg-open", rawURL)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	_ = cmd.Process.Release()
	return nil
}

func revealPathPlatform(filePath string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", "-R", filePath)
	case "windows":
		cmd = exec.Command("explorer.exe", "/select,"+filepath.Clean(filePath))
	default:
		cmd = exec.Command("xdg-open", filepath.Dir(filePath))
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	_ = cmd.Process.Release()
	return nil
}

func (h *Handler) resolveDir(req model.SlotRequest) string {
	if strings.TrimSpace(h.cfg.DataDir) != "" {
		return h.cfg.DataDir
	}
	if strings.TrimSpace(req.DataDir) != "" {
		return strings.TrimSpace(req.DataDir)
	}
	if h.cfg.RegistryStore != nil {
		return h.cfg.RegistryStore.DataDir()
	}
	if h.cfg.UiPrefsStore != nil {
		return h.cfg.UiPrefsStore.DataDir()
	}
	return ""
}

func (h *Handler) resolveWorkspacePaths(req model.SlotRequest) []string {
	if h.cfg.NormalizePathsFn != nil {
		return h.cfg.NormalizePathsFn(req.WorkspacePaths, req.WorkspacePath)
	}
	seen := make(map[string]struct{})
	out := make([]string, 0, len(req.WorkspacePaths)+1)
	add := func(raw string) {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			return
		}
		if strings.HasPrefix(strings.ToLower(trimmed), "file://") {
			if u, err := url.Parse(trimmed); err == nil {
				p := u.Path
				if runtime.GOOS == "windows" && len(p) >= 3 && p[0] == '/' && p[2] == ':' {
					p = p[1:]
				}
				trimmed = p
			}
		}
		cleaned := filepath.Clean(trimmed)
		key := cleaned
		if runtime.GOOS == "windows" {
			key = strings.ToLower(cleaned)
		}
		if _, ok := seen[key]; ok {
			return
		}
		seen[key] = struct{}{}
		out = append(out, cleaned)
	}
	for _, p := range req.WorkspacePaths {
		add(p)
	}
	if len(out) == 0 && req.WorkspacePath != "" {
		add(req.WorkspacePath)
	}
	return out
}

func (h *Handler) computeMultiRootID(paths []string) string {
	if h.cfg.ComputeMultiRootIDFn != nil {
		return h.cfg.ComputeMultiRootIDFn(paths)
	}
	keys := make([]string, len(paths))
	for i, p := range paths {
		if runtime.GOOS == "windows" {
			keys[i] = strings.ToLower(p)
		} else {
			keys[i] = p
		}
	}
	sort.Strings(keys)
	sum := sha1.Sum([]byte("multi-root:\n" + strings.Join(keys, "\n")))
	return hex.EncodeToString(sum[:])[:12]
}

// Handle processes a single Powertools UI Slots v1 request.
func (h *Handler) Handle(ctx context.Context, req model.SlotRequest) model.SlotResponse {
	if ctx == nil {
		ctx = context.Background()
	}
	slotName := req.Slot
	if slotName == "" {
		slotName = "overview"
	}
	isZh := isZhLanguage(req.Language)
	dataDir := h.resolveDir(req)

	switch req.Op {
	case "render":
		return h.handleRender(ctx, req, slotName, dataDir, isZh)
	case "action":
		return h.handleAction(ctx, req, dataDir, isZh)
	default:
		return model.SlotResponse{ID: req.ID, OK: false, Error: "Unsupported op: " + req.Op}
	}
}

func (h *Handler) handleRender(ctx context.Context, req model.SlotRequest, slotName, dataDir string, isZh bool) model.SlotResponse {
	if slotName != "overview" {
		return model.SlotResponse{ID: req.ID, OK: true, Hidden: boolPtr(true)}
	}
	wsList := h.resolveWorkspacePaths(req)
	if len(wsList) == 0 {
		return model.SlotResponse{ID: req.ID, OK: true, Hidden: boolPtr(true)}
	}

	view, err := h.loadProjectView(ctx, wsList, dataDir)
	if err != nil {
		return model.SlotResponse{ID: req.ID, OK: false, Error: err.Error()}
	}
	view.EnsureNonNil()

	badge, badgeTone := summarizeBadge(view, isZh)
	ptFilter := ""
	if view.UiPrefs.PtFilter != nil {
		if *view.UiPrefs.PtFilter == "service" || *view.UiPrefs.PtFilter == "delivery" {
			ptFilter = *view.UiPrefs.PtFilter
		}
	}
	headerActions := buildHeaderActions(isZh, view.Registered, ptFilter)

	title := "Runner"
	if isZh {
		title = "运行与交付"
	}
	emptyText := "No registered items"
	if isZh {
		emptyText = "暂未注册运行项"
	}

	if !view.Registered {
		repoCount := len(view.Repos)
		emptyTitle := emptyText
		if repoCount > 1 {
			if isZh {
				emptyTitle = fmt.Sprintf("检测到 %d 个仓库未注册", repoCount)
			} else {
				emptyTitle = fmt.Sprintf("%d repos unregistered", repoCount)
			}
		}
		aiLabel := "AI Register"
		if isZh {
			aiLabel = "AI 注册"
		}
		return model.SlotResponse{
			ID:            req.ID,
			OK:            true,
			Hidden:        boolPtr(false),
			Title:         title,
			Badge:         badge,
			BadgeTone:     badgeTone,
			DefaultOpen:   boolPtr(true),
			HeaderActions: headerActions,
			Rows: []model.SlotRow{
				{
					ID:            "ai-register",
					Title:         emptyTitle,
					Icon:          "sparkles",
					IconTone:      "info",
					TitleActionID: "ai-register",
					Tooltip:       aiLabel,
					Badges:        []model.SlotBadge{},
					Actions: []model.SlotAction{
						{
							ID:      "ai-register",
							Label:   aiLabel,
							Icon:    "sparkles",
							Tone:    "active",
							Tooltip: aiLabel,
						},
					},
				},
			},
			EmptyText: emptyTitle,
		}
	}

	isMultiRepo := len(view.Repos) > 1
	repoNames := make(map[string]string, len(view.Repos))
	for _, r := range view.Repos {
		if r.ID != "" {
			if r.Name != "" {
				repoNames[r.ID] = r.Name
			} else {
				repoNames[r.ID] = r.ID
			}
		}
	}

	hiddenRepoSet := toSet(view.UiPrefs.HiddenRepos)
	hiddenItemSet := toSet(view.UiPrefs.HiddenItems)
	rows := []model.SlotRow{}

	if ptFilter != "delivery" {
		for _, svc := range view.Services {
			repo := derefStr(svc.Repo)
			if isItemHidden(svc.ID, repo, hiddenRepoSet, hiddenItemSet) {
				continue
			}
			prefix := ""
			if isMultiRepo && repo != "" {
				label := repoNames[repo]
				if label == "" {
					label = repo
				}
				prefix = "[" + label + "] "
			}
			rows = append(rows, buildServiceRow(svc, isZh, prefix))
		}
	}

	if ptFilter != "service" {
		for _, del := range view.Deliveries {
			repo := derefStr(del.Repo)
			if isItemHidden(del.ID, repo, hiddenRepoSet, hiddenItemSet) {
				continue
			}
			prefix := ""
			if isMultiRepo && repo != "" {
				label := repoNames[repo]
				if label == "" {
					label = repo
				}
				prefix = "[" + label + "] "
			}
			rows = append(rows, buildDeliveryRow(del, isZh, prefix))
		}
	}

	if isMultiRepo {
		hiddenCount := 0
		var unregNames []string
		for _, r := range view.Repos {
			if _, ok := hiddenRepoSet[r.ID]; ok {
				hiddenCount++
			}
			if r.Unregistered {
				name := r.Name
				if name == "" {
					name = r.ID
				}
				unregNames = append(unregNames, name)
			}
		}
		if hiddenCount > 0 {
			rowTitle := fmt.Sprintf("+%d hidden", hiddenCount)
			tip := "Open panel to manage hidden repos"
			if isZh {
				rowTitle = fmt.Sprintf("+%d 仓已隐藏", hiddenCount)
				tip = "点击打开面板管理显示"
			}
			rows = append(rows, model.SlotRow{
				ID:            "hidden-repos",
				Title:         rowTitle,
				Icon:          "panel",
				TitleActionID: "open-panel",
				Tooltip:       tip,
				Badges:        []model.SlotBadge{},
				Actions:       []model.SlotAction{},
			})
		}
		if len(unregNames) > 0 {
			rowTitle := fmt.Sprintf("+%d unregistered", len(unregNames))
			aiLabel := "AI Register"
			aiTip := "AI Register all repos"
			if isZh {
				rowTitle = fmt.Sprintf("+%d 仓未注册", len(unregNames))
				aiLabel = "AI 注册"
				aiTip = "AI 注册全部仓库"
			}
			rows = append(rows, model.SlotRow{
				ID:            "unregistered-repos",
				Title:         rowTitle,
				Icon:          "sparkles",
				IconTone:      "info",
				TitleActionID: "ai-register",
				Tooltip:       strings.Join(unregNames, ", "),
				Badges:        []model.SlotBadge{},
				Actions: []model.SlotAction{
					{
						ID:      "ai-register",
						Label:   aiLabel,
						Icon:    "sparkles",
						Tone:    "active",
						Tooltip: aiTip,
					},
				},
			})
		}
	}

	if headerActions == nil {
		headerActions = []model.SlotAction{}
	}
	if rows == nil {
		rows = []model.SlotRow{}
	}
	return model.SlotResponse{
		ID:            req.ID,
		OK:            true,
		Hidden:        boolPtr(false),
		Title:         title,
		Badge:         badge,
		BadgeTone:     badgeTone,
		DefaultOpen:   boolPtr(true),
		HeaderActions: headerActions,
		Rows:          rows,
		EmptyText:     emptyText,
	}
}

func (h *Handler) handleAction(ctx context.Context, req model.SlotRequest, dataDir string, isZh bool) model.SlotResponse {
	actionID := strings.TrimSpace(req.ActionID)
	wsList := h.resolveWorkspacePaths(req)
	primaryWS := ""
	if len(wsList) > 0 {
		primaryWS = wsList[0]
	}

	if actionID == "open-panel" {
		return model.SlotResponse{
			ID:          req.ID,
			OK:          true,
			OpenSidecar: &model.SidecarTarget{Title: "AGY Runner", SidecarID: "runner"},
			Refresh:     boolPtr(false),
		}
	}

	if actionID == "refresh" {
		msg := "Refreshed"
		if isZh {
			msg = "已刷新"
		}
		return model.SlotResponse{
			ID:      req.ID,
			OK:      true,
			Message: msg,
			Refresh: boolPtr(true),
		}
	}

	if actionID == "filter:service" || actionID == "filter:delivery" {
		if len(wsList) == 0 {
			return model.SlotResponse{
				ID:      req.ID,
				OK:      false,
				Error:   pickLang(isZh, "缺少工作区路径", "Missing workspace path"),
				Refresh: boolPtr(false),
			}
		}
		target := "service"
		if actionID == "filter:delivery" {
			target = "delivery"
		}
		view, _ := h.loadProjectView(ctx, wsList, dataDir)
		cur := ""
		if view.UiPrefs.PtFilter != nil {
			cur = *view.UiPrefs.PtFilter
		}
		var nextPtr *string
		if cur != target {
			t := target
			nextPtr = &t
		}
		patchMap := map[string]any{"ptFilter": nextPtr}
		dr := h.callDaemon(ctx, dataDir, "set-view", map[string]any{
			"workspacePath":  primaryWS,
			"workspacePaths": wsList,
			"patch":          patchMap,
		}, 3*time.Second)
		if dr.available {
			if okVal, exists := dr.data["ok"].(bool); exists && !okVal {
				errMsg, _ := dr.data["error"].(string)
				if errMsg == "" {
					errMsg = pickLang(isZh, "筛选失败", "Filter failed")
				}
				return model.SlotResponse{ID: req.ID, OK: false, Error: errMsg, Refresh: boolPtr(false)}
			}
			return model.SlotResponse{ID: req.ID, OK: true, Refresh: boolPtr(true)}
		}
		if h.cfg.UiPrefsStore != nil {
			patch := model.UiPrefsPatch{PtFilter: nextPtr, HasPtFilter: true}
			if len(wsList) >= 2 {
				proj := &model.Project{WorkspacePath: view.WorkspacePath, DisplayName: view.DisplayName, Repos: view.Repos}
				_, _ = h.cfg.UiPrefsStore.UpdatePrefsByProjectID(h.computeMultiRootID(wsList), patch, proj)
			} else {
				var proj *model.Project
				if h.cfg.RegistryStore != nil {
					proj = h.cfg.RegistryStore.GetProject(primaryWS)
				}
				_, _ = h.cfg.UiPrefsStore.UpdatePrefs(primaryWS, patch, proj)
			}
		}
		return model.SlotResponse{ID: req.ID, OK: true, Refresh: boolPtr(true)}
	}

	if actionID == "ai-register" {
		if h.cfg.OnAIRegisterFn != nil {
			res := h.cfg.OnAIRegisterFn(ctx, req, wsList, dataDir, isZh)
			msg := res.Message
			if msg == "" {
				msg = pickLang(isZh, "已发给 AI", "Sent to AI")
			}
			var target *model.SidecarTarget
			if !res.Dispatched {
				target = &model.SidecarTarget{Title: "AGY Runner", SidecarID: "runner"}
			}
			return model.SlotResponse{
				ID:          req.ID,
				OK:          res.OK,
				Message:     msg,
				OpenSidecar: target,
				Refresh:     boolPtr(true),
			}
		}
		if len(wsList) > 0 {
			dr := h.callDaemon(ctx, dataDir, "ai-handoff", map[string]any{
				"workspacePath":  primaryWS,
				"workspacePaths": wsList,
				"mode":           "register",
				"conversationId": strings.TrimSpace(req.ConversationID),
			}, 12*time.Second)
			if dr.available {
				if dispatched, _ := dr.data["dispatched"].(bool); dispatched {
					mode, _ := dr.data["mode"].(string)
					msg := pickLang(isZh, "已发给当前对话", "Sent to chat")
					if mode == "new_conversation" {
						msg = pickLang(isZh, "已新建 AI 对话", "Opened AI chat")
					}
					return model.SlotResponse{ID: req.ID, OK: true, Message: msg, Refresh: boolPtr(true)}
				}
			}
		}
		return model.SlotResponse{
			ID:          req.ID,
			OK:          true,
			Message:     pickLang(isZh, "AI 注册", "AI Register"),
			OpenSidecar: &model.SidecarTarget{Title: "AGY Runner", SidecarID: "runner"},
			Refresh:     boolPtr(false),
		}
	}

	if len(wsList) == 0 {
		return model.SlotResponse{
			ID:      req.ID,
			OK:      false,
			Error:   pickLang(isZh, "缺少工作区路径", "Missing workspace path"),
			Refresh: boolPtr(false),
		}
	}

	verb, itemID := parseActionTarget(actionID, req.RowID)

	switch verb {
	case "start", "stop", "takeover", "build":
		if itemID == "" {
			return model.SlotResponse{
				ID:      req.ID,
				OK:      false,
				Error:   pickLang(isZh, "缺少目标项 ID", "Missing item id"),
				Refresh: boolPtr(false),
			}
		}
		triggerAction := verb
		if verb == "takeover" {
			triggerAction = "release_and_start"
		}
		ok, errMsg := h.triggerItem(ctx, wsList, itemID, triggerAction, dataDir)
		labels := map[string]string{
			"start":    pickLang(isZh, "启动", "Start"),
			"stop":     pickLang(isZh, "停止", "Stop"),
			"takeover": pickLang(isZh, "接管", "Takeover"),
			"build":    pickLang(isZh, "打包", "Build"),
		}
		if ok {
			return model.SlotResponse{ID: req.ID, OK: true, Message: labels[verb], Refresh: boolPtr(true)}
		}
		if errMsg == "" {
			errMsg = pickLang(isZh, "操作失败", "Operation failed")
		}
		return model.SlotResponse{ID: req.ID, OK: false, Error: errMsg, Refresh: boolPtr(true)}

	case "open-url":
		view, _ := h.loadProjectView(ctx, wsList, dataDir)
		svc := findService(view, itemID)
		activeURL := ""
		if svc != nil && svc.ActiveURL != nil {
			activeURL = *svc.ActiveURL
		}
		if activeURL == "" || !isHTTPURL(activeURL) {
			return model.SlotResponse{
				ID:      req.ID,
				OK:      false,
				Error:   pickLang(isZh, "无可用地址", "No active URL"),
				Refresh: boolPtr(false),
			}
		}
		opener := h.cfg.OpenURLFn
		if opener == nil {
			opener = openURLPlatform
		}
		if err := opener(activeURL); err != nil {
			return model.SlotResponse{ID: req.ID, OK: false, Error: err.Error(), Refresh: boolPtr(false)}
		}
		return model.SlotResponse{ID: req.ID, OK: true, Message: pickLang(isZh, "预览", "Preview"), Refresh: boolPtr(false)}

	case "reveal":
		view, _ := h.loadProjectView(ctx, wsList, dataDir)
		del := findDelivery(view, itemID)
		artifactPath := ""
		if del != nil && del.Artifact != nil {
			artifactPath = del.Artifact.Path
		}
		if artifactPath == "" {
			return model.SlotResponse{
				ID:      req.ID,
				OK:      false,
				Error:   pickLang(isZh, "无交付产物", "No artifact"),
				Refresh: boolPtr(false),
			}
		}
		revealer := h.cfg.RevealPathFn
		if revealer == nil {
			revealer = revealPathPlatform
		}
		if err := revealer(artifactPath); err != nil {
			return model.SlotResponse{ID: req.ID, OK: false, Error: err.Error(), Refresh: boolPtr(false)}
		}
		return model.SlotResponse{ID: req.ID, OK: true, Message: pickLang(isZh, "定位", "Reveal"), Refresh: boolPtr(false)}

	case "ai-fix":
		view, _ := h.loadProjectView(ctx, wsList, dataDir)
		kind := "service"
		if findDelivery(view, itemID) != nil {
			kind = "delivery"
		}
		dr := h.callDaemon(ctx, dataDir, "ai-handoff", map[string]any{
			"workspacePath":  primaryWS,
			"workspacePaths": wsList,
			"mode":           "fix",
			"kind":           kind,
			"itemId":         itemID,
			"conversationId": strings.TrimSpace(req.ConversationID),
		}, 12*time.Second)
		if dr.available {
			if dispatched, _ := dr.data["dispatched"].(bool); dispatched {
				mode, _ := dr.data["mode"].(string)
				msg := pickLang(isZh, "已发给当前对话", "Sent to chat")
				if mode == "new_conversation" {
					msg = pickLang(isZh, "已新建 AI 对话", "Opened AI chat")
				}
				return model.SlotResponse{ID: req.ID, OK: true, Message: msg, Refresh: boolPtr(true)}
			}
		}
		return model.SlotResponse{
			ID:          req.ID,
			OK:          true,
			Message:     pickLang(isZh, "AI 修复", "AI Fix"),
			OpenSidecar: &model.SidecarTarget{Title: "AGY Runner", SidecarID: "runner"},
			Refresh:     boolPtr(false),
		}

	default:
		return model.SlotResponse{ID: req.ID, OK: false, Error: "Unsupported action: " + actionID, Refresh: boolPtr(false)}
	}
}

func (h *Handler) loadProjectView(ctx context.Context, wsList []string, dataDir string) (model.ProjectView, error) {
	if h.cfg.GetProjectViewFn != nil {
		return h.cfg.GetProjectViewFn(ctx, wsList, dataDir)
	}
	primary := wsList[0]
	dr := h.callDaemon(ctx, dataDir, "get-project", map[string]any{
		"workspacePath":  primary,
		"workspacePaths": wsList,
	}, getProjectDaemonTimeout)
	if dr.available {
		if okVal, exists := dr.data["ok"].(bool); !exists || okVal {
			if rawView, ok := dr.data["view"]; ok && rawView != nil {
				b, err := json.Marshal(rawView)
				if err == nil {
					var view model.ProjectView
					if err := json.Unmarshal(b, &view); err == nil {
						view.EnsureNonNil()
						return view, nil
					}
				}
			}
		}
	}
	if len(wsList) >= 2 && h.cfg.ProcessManagerFactory != nil {
		pm := h.cfg.ProcessManagerFactory(h.cfg.RegistryStore, dataDir, h.cfg.UiPrefsStore)
		return pm.GetMultiRootProjectView(ctx, wsList)
	}
	var proj *model.Project
	if h.cfg.RegistryStore != nil {
		proj = h.cfg.RegistryStore.GetProject(primary)
	}
	return h.buildOfflineView(proj, primary), nil
}

func (h *Handler) triggerItem(ctx context.Context, wsList []string, itemID, action, dataDir string) (bool, string) {
	if h.cfg.TriggerItemFn != nil {
		return h.cfg.TriggerItemFn(ctx, wsList, itemID, action, dataDir)
	}
	primary := wsList[0]
	timeout := 40 * time.Second
	if action == "build" {
		timeout = 120 * time.Second
	}
	dr := h.callDaemon(ctx, dataDir, "trigger-item", map[string]any{
		"workspacePath":  primary,
		"workspacePaths": wsList,
		"itemId":         itemID,
		"action":         action,
	}, timeout)
	if dr.available {
		if okVal, exists := dr.data["ok"].(bool); exists && !okVal {
			msg, _ := dr.data["error"].(string)
			if msg == "" {
				msg = "Action failed"
			}
			return false, msg
		}
		return true, ""
	}
	if h.cfg.ProcessManagerFactory == nil {
		return false, "Daemon offline"
	}
	pm := h.cfg.ProcessManagerFactory(h.cfg.RegistryStore, dataDir, h.cfg.UiPrefsStore)
	targetWS := primary
	targetItemID := itemID
	if len(wsList) >= 2 {
		if resolved := pm.ResolveMultiRootTarget(wsList, itemID, ""); resolved != nil {
			targetWS = resolved.RootPath
			targetItemID = resolved.RawItemID
		}
	}
	switch action {
	case "build":
		dv, err := pm.RunDelivery(ctx, targetWS, targetItemID)
		_ = pm.Dispose(ctx)
		if err != nil {
			return false, err.Error()
		}
		if dv.ErrorSummary != nil && *dv.ErrorSummary != "" && dv.Status == "error" {
			return false, *dv.ErrorSummary
		}
		return true, ""
	case "stop":
		_, err := pm.StopService(ctx, targetWS, targetItemID)
		_ = pm.Dispose(ctx)
		if err != nil {
			return false, err.Error()
		}
		return true, ""
	case "release_and_start":
		sv, err := pm.StartService(ctx, targetWS, targetItemID, model.StartServiceOptions{ForceReleasePort: true})
		if err != nil {
			return false, err.Error()
		}
		if sv.Status == "error" && sv.ErrorSummary != nil {
			return false, *sv.ErrorSummary
		}
		return true, ""
	case "restart":
		sv, err := pm.RestartService(ctx, targetWS, targetItemID)
		if err != nil {
			return false, err.Error()
		}
		if sv.Status == "error" && sv.ErrorSummary != nil {
			return false, *sv.ErrorSummary
		}
		return true, ""
	default:
		sv, err := pm.StartService(ctx, targetWS, targetItemID, model.StartServiceOptions{})
		if err != nil {
			return false, err.Error()
		}
		if sv.Status == "error" && sv.ErrorSummary != nil {
			return false, *sv.ErrorSummary
		}
		return true, ""
	}
}

func (h *Handler) buildOfflineView(project *model.Project, workspacePath string) model.ProjectView {
	uiPrefs := model.NewEmptyUiPrefs()
	if h.cfg.UiPrefsStore != nil {
		uiPrefs = h.cfg.UiPrefsStore.GetPrefs(workspacePath, project)
		uiPrefs.EnsureNonNil()
	}
	if project == nil {
		name := filepath.Base(workspacePath)
		if name == "" || name == "." {
			name = "project"
		}
		v := model.NewEmptyProjectView(workspacePath, name)
		v.UiPrefs = uiPrefs
		return v
	}
	ws := project.WorkspacePath
	if ws == "" {
		ws = workspacePath
	}
	name := project.DisplayName
	if name == "" {
		name = filepath.Base(ws)
	}
	if name == "" || name == "." {
		name = "project"
	}
	v := model.ProjectView{
		Registered:    true,
		WorkspacePath: ws,
		DisplayName:   name,
		GitBranch:     project.GitBranch,
		IsWorktree:    project.IsWorktree,
		InheritedFrom: project.InheritedFrom,
		InheritedName: project.InheritedName,
		Repos:         project.Repos,
		UiPrefs:       uiPrefs,
		Services:      make([]model.ServiceView, 0, len(project.Services)),
		Deliveries:    make([]model.DeliveryView, 0, len(project.Deliveries)),
		OtherRunning:  []model.RunningService{},
	}
	for _, svc := range project.Services {
		autoStart := true
		if svc.AutoStart != nil {
			autoStart = *svc.AutoStart
		}
		v.Services = append(v.Services, model.ServiceView{
			ID:           svc.ID,
			Name:         svc.Name,
			Command:      svc.Command,
			Cwd:          strPtrOrNil(svc.Cwd),
			Protocol:     strPtrOrNil(svc.Protocol),
			StopCommand:  strPtrOrNil(svc.StopCommand),
			Repo:         strPtrOrNil(svc.Repo),
			AutoStart:    autoStart,
			ExpectedPort: svc.ExpectedPort,
			Status:       "stopped",
		})
	}
	for _, del := range project.Deliveries {
		dv := model.DeliveryView{
			ID:               del.ID,
			Name:             del.Name,
			Command:          del.Command,
			Cwd:              strPtrOrNil(del.Cwd),
			ArtifactPatterns: del.ArtifactPatterns,
			Repo:             strPtrOrNil(del.Repo),
			Status:           "idle",
			PostActions:      del.PostActions,
		}
		dv.EnsureNonNil()
		v.Deliveries = append(v.Deliveries, dv)
	}
	v.EnsureNonNil()
	return v
}

// RunStdio processes NDJSON SlotRequest lines from in and writes NDJSON SlotResponse lines to out.
func (h *Handler) RunStdio(ctx context.Context, in io.Reader, out io.Writer) error {
	if ctx == nil {
		ctx = context.Background()
	}
	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var req model.SlotRequest
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			continue
		}
		resp := h.Handle(ctx, req)
		encoded, err := json.Marshal(resp)
		if err != nil {
			continue
		}
		encoded = append(encoded, '\n')
		if _, err := out.Write(encoded); err != nil {
			return err
		}
	}
	return scanner.Err()
}

type daemonResp struct {
	available bool
	data      map[string]any
}

func (h *Handler) callDaemon(ctx context.Context, dataDir, op string, payload any, timeout time.Duration) daemonResp {
	if dataDir == "" {
		return daemonResp{available: false}
	}
	raw, err := os.ReadFile(filepath.Join(dataDir, "daemon.json"))
	if err != nil {
		return daemonResp{available: false}
	}
	var info model.DaemonInfo
	if err := json.Unmarshal(raw, &info); err != nil {
		return daemonResp{available: false}
	}
	if info.Port <= 0 || info.Port > 65535 || strings.TrimSpace(info.Token) == "" {
		return daemonResp{available: false}
	}
	if timeout <= 0 {
		timeout = 4 * time.Second
	}
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return daemonResp{available: false}
	}
	endpoint := fmt.Sprintf("http://127.0.0.1:%d/internal/%s", info.Port, op)
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return daemonResp{available: false}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+info.Token)

	resp, err := h.cfg.HTTPClient.Do(req)
	if err != nil {
		return daemonResp{available: false}
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return daemonResp{available: false}
	}
	dataBytes, err := io.ReadAll(io.LimitReader(resp.Body, 16*1024*1024))
	if err != nil || len(bytes.TrimSpace(dataBytes)) == 0 {
		return daemonResp{available: false}
	}
	var data map[string]any
	if err := json.Unmarshal(dataBytes, &data); err != nil || data == nil {
		return daemonResp{available: false}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if okVal, exists := data["ok"].(bool); exists && !okVal {
			return daemonResp{available: true, data: data}
		}
		return daemonResp{available: false}
	}
	return daemonResp{available: true, data: data}
}

func summarizeBadge(view model.ProjectView, isZh bool) (string, string) {
	if !view.Registered {
		return pickLang(isZh, "未注册", "Setup"), "neutral"
	}
	errorCount := 0
	conflictCount := 0
	runningCount := 0
	for _, s := range view.Services {
		switch s.Status {
		case "error":
			errorCount++
		case "conflict":
			conflictCount++
		case "running":
			runningCount++
		}
	}
	for _, d := range view.Deliveries {
		if d.Status == "error" {
			errorCount++
		}
	}
	if errorCount > 0 {
		if isZh {
			return fmt.Sprintf("异常 %d", errorCount), "critical"
		}
		return fmt.Sprintf("%d error", errorCount), "critical"
	}
	if conflictCount > 0 {
		if isZh {
			return fmt.Sprintf("冲突 %d", conflictCount), "warning"
		}
		return fmt.Sprintf("%d conflict", conflictCount), "warning"
	}
	if runningCount > 0 && len(view.Services) > 0 {
		return fmt.Sprintf("%d/%d", runningCount, len(view.Services)), "ok"
	}
	if len(view.Services) > 0 {
		return fmt.Sprintf("0/%d", len(view.Services)), "neutral"
	}
	return pickLang(isZh, "就绪", "Ready"), "neutral"
}

func buildHeaderActions(isZh bool, registered bool, ptFilter string) []model.SlotAction {
	actions := []model.SlotAction{}
	if registered {
		svcTone := ""
		if ptFilter == "service" {
			svcTone = "active"
		}
		delTone := ""
		if ptFilter == "delivery" {
			delTone = "active"
		}
		actions = append(actions,
			model.SlotAction{
				ID:      "filter:service",
				Label:   pickLang(isZh, "运行", "Run"),
				Tone:    svcTone,
				Tooltip: pickLang(isZh, "仅显示运行项（再次点击恢复全部）", "Filter services"),
			},
			model.SlotAction{
				ID:      "filter:delivery",
				Label:   pickLang(isZh, "交付", "Build"),
				Tone:    delTone,
				Tooltip: pickLang(isZh, "仅显示交付项（再次点击恢复全部）", "Filter deliveries"),
			},
		)
	}
	actions = append(actions,
		model.SlotAction{
			ID:      "open-panel",
			Label:   pickLang(isZh, "面板", "Panel"),
			Icon:    "panel",
			Tooltip: pickLang(isZh, "打开面板", "Open Panel"),
		},
		model.SlotAction{
			ID:      "refresh",
			Label:   "",
			Icon:    "refresh",
			Tooltip: pickLang(isZh, "刷新", "Refresh"),
		},
	)
	return actions
}

func buildServiceRow(svc model.ServiceView, isZh bool, repoPrefix string) model.SlotRow {
	var portNum *int
	if svc.ActivePort != nil {
		portNum = svc.ActivePort
	} else {
		portNum = svc.ExpectedPort
	}
	baseName := svc.Name
	if baseName == "" {
		baseName = svc.ID
	}
	title := baseName
	if portNum != nil {
		title = fmt.Sprintf("%s :%d", baseName, *portNum)
	}
	icon := "commit"
	iconTone := ""
	tooltip := baseName
	actions := []model.SlotAction{}

	switch svc.Status {
	case "running":
		icon = "check"
		iconTone = "ok"
		if svc.DriftedFromPort != nil && svc.ActivePort != nil {
			tooltip = fmt.Sprintf("%s (%d→%d)", baseName, *svc.DriftedFromPort, *svc.ActivePort)
		} else if svc.ActiveURL != nil && *svc.ActiveURL != "" {
			tooltip = *svc.ActiveURL
		}
		if svc.ActiveURL != nil && *svc.ActiveURL != "" {
			actions = append(actions, model.SlotAction{
				ID:      "open-url:" + svc.ID,
				Label:   pickLang(isZh, "预览", "Open"),
				Tone:    "info",
				Tooltip: pickLang(isZh, "预览 "+*svc.ActiveURL, "Preview "+*svc.ActiveURL),
			})
		}
		actions = append(actions, model.SlotAction{
			ID:      "stop:" + svc.ID,
			Label:   pickLang(isZh, "停止", "Stop"),
			Tone:    "error",
			Tooltip: pickLang(isZh, "停止", "Stop"),
		})

	case "starting":
		title = pickLang(isZh, baseName+" 启动中…", baseName+" Starting…")
		icon = "refresh"
		iconTone = "info"
		actions = append(actions, model.SlotAction{
			ID:      "stop:" + svc.ID,
			Label:   pickLang(isZh, "停止", "Stop"),
			Tone:    "neutral",
			Tooltip: pickLang(isZh, "停止", "Stop"),
		})

	case "conflict":
		if portNum != nil {
			title = pickLang(isZh, fmt.Sprintf("%s :%d 占用", baseName, *portNum), fmt.Sprintf("%s :%d busy", baseName, *portNum))
		} else {
			title = pickLang(isZh, baseName+" 占用", baseName+" busy")
		}
		icon = "alert"
		iconTone = "warn"
		if svc.ConflictOwner != nil && *svc.ConflictOwner != "" {
			if portNum != nil {
				tooltip = fmt.Sprintf(":%d %s", *portNum, *svc.ConflictOwner)
			} else {
				tooltip = *svc.ConflictOwner
			}
		}
		actions = append(actions, model.SlotAction{
			ID:      "takeover:" + svc.ID,
			Label:   pickLang(isZh, "接管", "Takeover"),
			Icon:    "alert",
			Tone:    "warn",
			Tooltip: pickLang(isZh, "接管并启动", "Takeover and start"),
		})

	case "error":
		errText := derefStr(svc.ErrorSummary)
		if errText == "" {
			errText = pickLang(isZh, "异常", "Error")
		}
		title = baseName + " " + errText
		icon = "alert"
		iconTone = "error"
		tooltip = errText
		actions = append(actions,
			model.SlotAction{
				ID:      "ai-fix:" + svc.ID,
				Label:   pickLang(isZh, "AI 修复", "AI Fix"),
				Icon:    "sparkles",
				Tone:    "active",
				Tooltip: pickLang(isZh, "AI 修复", "AI Fix"),
			},
			model.SlotAction{
				ID:      "start:" + svc.ID,
				Label:   pickLang(isZh, "重试", "Retry"),
				Icon:    "refresh",
				Tone:    "neutral",
				Tooltip: pickLang(isZh, "重试", "Retry"),
			},
		)

	default:
		actions = append(actions, model.SlotAction{
			ID:      "start:" + svc.ID,
			Label:   pickLang(isZh, "启动", "Start"),
			Tone:    "active",
			Tooltip: pickLang(isZh, "启动", "Start"),
		})
	}

	return model.SlotRow{
		ID:            svc.ID,
		Title:         repoPrefix + title,
		Icon:          icon,
		IconTone:      iconTone,
		TitleActionID: "open-panel",
		Tooltip:       tooltip,
		Badges:        []model.SlotBadge{},
		Actions:       actions,
	}
}

func buildDeliveryRow(del model.DeliveryView, isZh bool, repoPrefix string) model.SlotRow {
	baseName := del.Name
	if baseName == "" {
		baseName = del.ID
	}
	title := baseName
	icon := "folder"
	iconTone := ""
	tooltip := baseName
	actions := []model.SlotAction{}

	switch del.Status {
	case "building":
		title = pickLang(isZh, baseName+" 打包中…", baseName+" Building…")
		icon = "refresh"
		iconTone = "info"

	case "delivered":
		if del.Artifact != nil && del.Artifact.SizeFormatted != "" {
			title = baseName + " " + del.Artifact.SizeFormatted
		}
		icon = "check"
		iconTone = "ok"
		if del.Artifact != nil && del.Artifact.Name != "" {
			tooltip = del.Artifact.Name
		}
		if del.Artifact != nil && del.Artifact.Path != "" {
			actions = append(actions, model.SlotAction{
				ID:      "reveal:" + del.ID,
				Label:   pickLang(isZh, "定位", "Reveal"),
				Icon:    "folder",
				Tone:    "info",
				Tooltip: pickLang(isZh, "定位产物", "Reveal artifact"),
			})
		}
		actions = append(actions, model.SlotAction{
			ID:      "build:" + del.ID,
			Label:   pickLang(isZh, "重打", "Rebuild"),
			Icon:    "refresh",
			Tone:    "neutral",
			Tooltip: pickLang(isZh, "重新打包", "Rebuild"),
		})

	case "error":
		errText := derefStr(del.ErrorSummary)
		if errText == "" {
			errText = pickLang(isZh, "失败", "Failed")
		}
		title = baseName + " " + errText
		icon = "alert"
		iconTone = "error"
		tooltip = errText
		actions = append(actions,
			model.SlotAction{
				ID:      "ai-fix:" + del.ID,
				Label:   pickLang(isZh, "AI 修复", "AI Fix"),
				Icon:    "sparkles",
				Tone:    "active",
				Tooltip: pickLang(isZh, "AI 修复", "AI Fix"),
			},
			model.SlotAction{
				ID:      "build:" + del.ID,
				Label:   pickLang(isZh, "重试", "Retry"),
				Icon:    "refresh",
				Tone:    "neutral",
				Tooltip: pickLang(isZh, "重试打包", "Retry build"),
			},
		)

	default:
		actions = append(actions, model.SlotAction{
			ID:      "build:" + del.ID,
			Label:   pickLang(isZh, "打包", "Build"),
			Tone:    "active",
			Tooltip: pickLang(isZh, "打包", "Build"),
		})
	}

	return model.SlotRow{
		ID:            del.ID,
		Title:         repoPrefix + title,
		Icon:          icon,
		IconTone:      iconTone,
		TitleActionID: "open-panel",
		Tooltip:       tooltip,
		Badges:        []model.SlotBadge{},
		Actions:       actions,
	}
}

func parseActionTarget(actionID, fallbackRowID string) (verb, itemID string) {
	idx := strings.IndexByte(actionID, ':')
	if idx == -1 {
		return actionID, strings.TrimSpace(fallbackRowID)
	}
	verb = actionID[:idx]
	itemID = strings.TrimSpace(actionID[idx+1:])
	if itemID == "" {
		itemID = strings.TrimSpace(fallbackRowID)
	}
	return verb, itemID
}

func isItemHidden(id, repo string, hiddenRepos, hiddenItems map[string]struct{}) bool {
	if repo != "" {
		if _, ok := hiddenRepos[repo]; ok {
			return true
		}
		if _, ok := hiddenItems[repo+":"+id]; ok {
			return true
		}
	}
	if _, ok := hiddenItems[id]; ok {
		return true
	}
	return false
}

func findService(view model.ProjectView, itemID string) *model.ServiceView {
	for i := range view.Services {
		if view.Services[i].ID == itemID {
			return &view.Services[i]
		}
	}
	return nil
}

func findDelivery(view model.ProjectView, itemID string) *model.DeliveryView {
	for i := range view.Deliveries {
		if view.Deliveries[i].ID == itemID {
			return &view.Deliveries[i]
		}
	}
	return nil
}

func toSet(items []string) map[string]struct{} {
	s := make(map[string]struct{}, len(items))
	for _, item := range items {
		s[item] = struct{}{}
	}
	return s
}

func derefStr(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func strPtrOrNil(s string) *string {
	if s == "" {
		return nil
	}
	cp := s
	return &cp
}

func pickLang(isZh bool, zh, en string) string {
	if isZh {
		return zh
	}
	return en
}
