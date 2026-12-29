package sidecar

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"agy-runner/internal/model"
)

const defaultAgentAPITimeout = 10 * time.Second

var (
	controlCharsRe = regexp.MustCompile(`[\x00-\x1f\x7f]`)
	hexID12Re      = regexp.MustCompile(`(?i)^[a-f0-9]{12}$`)
)

// HandoffRequest describes a normalized AI handoff request dispatched by Runtime.
type HandoffRequest struct {
	WorkspacePath       string
	WorkspacePaths      []string
	TargetWorkspacePath string
	Mode                string
	Kind                string
	ItemID              string
	RepoID              string
	ConversationID      string
}

func buildRegisterPrompt(opts model.BuildRegisterPromptOptions) string {
	name := opts.DisplayName
	if name == "" {
		name = opts.WorkspacePath
	}
	manifestHints := "package.json、pom.xml、build.gradle、go.mod、Cargo.toml、pyproject.toml、Makefile、project.config.json、manifest.json、*.xcodeproj、Package.swift、docker-compose.yml"

	if len(opts.RootEntries) >= 2 {
		lines := []string{
			fmt.Sprintf("请分析多仓库工作区「%s」（共 %d 个根目录），逐一识别每个仓库中的常驻开发/预览服务与核心打包交付命令。", name, len(opts.RootEntries)),
			"",
			"工作区根目录清单：",
		}
		for _, entry := range opts.RootEntries {
			status := "[未注册]"
			if entry.Registered {
				status = "[已注册]"
			}
			label := entry.Name
			if label == "" {
				label = entry.RepoID
			}
			if label == "" {
				label = entry.WorkspacePath
			}
			lines = append(lines, fmt.Sprintf("- %s %s — `%s`", status, label, entry.WorkspacePath))
		}
		lines = append(lines,
			"",
			"要求：",
			"1. 必须遍历并检查**上述全部仓库**（前端、Java/Maven/Gradle 后端、Go、Python、Node、小程序、Docker Compose 等），**严禁只注册第一个或仅前端仓库后就停止**。",
			"2. 重点检查各仓库的清单文件："+manifestHints+"。",
			"3. 只注册真正值得人类一键点击的常驻服务（services）和最终可交付打包（deliveries），不要塞入 lint / typecheck / unit test 等细碎命令。",
			"4. 为每个服务填写准确且可验证的 expectedPort、protocol、healthPath（默认 /）与 urlTemplate；服务 cwd 与交付 artifactPatterns 尽量使用相对各自仓库根目录的路径，并填写合适的 postActions。",
			"5. 对每一个尚未注册或配置不完整的仓库，请**分别以其自身路径作为 `workspacePath`** 调用 `runner_register_project`，自动写入各自的 `.agents/agy-runner.json` 并同步本机缓存。",
		)
		return strings.Join(lines, "\n")
	}

	if len(opts.DiscoveredGitRepos) >= 2 {
		lines := []string{
			fmt.Sprintf("请分析父目录工作区「%s」（路径：%s），其下检测到 %d 个独立 Git 仓库，请逐一识别常驻开发/预览服务与核心打包交付命令。", name, opts.WorkspacePath, len(opts.DiscoveredGitRepos)),
			"",
			"子 Git 仓库清单：",
		}
		for _, repo := range opts.DiscoveredGitRepos {
			status := "[未注册]"
			if repo.Registered {
				status = "[已注册]"
			}
			label := repo.Name
			if label == "" {
				label = repo.ID
			}
			repoPath := repo.WorkspacePath
			if repoPath == "" {
				repoPath = repo.Path
			}
			if repoPath == "" {
				repoPath = repo.ID
			}
			lines = append(lines, fmt.Sprintf("- %s %s — `%s`", status, label, repoPath))
		}
		lines = append(lines,
			"",
			"要求：",
			"1. 必须遍历并检查**全部子 Git 仓库**（前端、Java/Maven/Gradle 后端、Go、Python、Node、小程序、Docker Compose 等），**严禁只注册第一个或仅前端仓库后就停止**。",
			"2. 重点检查各仓库的清单文件："+manifestHints+"。",
			"3. 只注册真正值得人类一键点击的常驻服务（services）和最终可交付打包（deliveries），不要塞入 lint / typecheck / unit test 等细碎命令。",
			"4. 为每个服务填写准确且可验证的 expectedPort、protocol、healthPath（默认 /）与 urlTemplate；服务 cwd 与交付 artifactPatterns 尽量使用相对路径，并填写合适的 postActions。",
			"5. 请为每个可运行/可打包的子仓库分别以其自身路径调用 `runner_register_project`（推荐），或在根目录调用 `runner_register_project` 并通过 `repos[]` 与 `repo` 字段完整绑定全部仓库。",
		)
		return strings.Join(lines, "\n")
	}

	return strings.Join([]string{
		fmt.Sprintf("请分析项目「%s」（路径：%s），识别其中的常驻开发/预览服务与核心打包交付命令。", name, opts.WorkspacePath),
		"",
		"要求：",
		"1. 检查项目及子模块清单文件（如 " + manifestHints + "）。",
		"2. 只注册真正值得人类一键点击的常驻服务（services）和最终可交付打包（deliveries），不要塞入 lint / typecheck / unit test 等细碎命令。",
		"3. 为每个服务填写准确且可验证的 expectedPort、protocol、healthPath（默认 /）与 urlTemplate。",
		"4. 服务 cwd 与交付 artifactPatterns 尽量使用相对项目根目录的路径（如 dist/*.dmg、build/Release/*.app），方便配置跨项目复制复用，并填写合适的 postActions（如 install_macos_app / preview_static）。",
		"5. 完成后调用 MCP 工具 `runner_register_project`；它会自动写入项目内可携带配置文件 `.agents/agy-runner.json`（不含本机绝对路径）并同步本机缓存。",
	}, "\n")
}

func buildSyncPrompt(opts model.BuildSyncPromptOptions) string {
	name := opts.DisplayName
	if name == "" {
		name = opts.WorkspacePath
	}
	var itemLines []string
	if opts.CurrentView != nil {
		for _, s := range opts.CurrentView.Services {
			tag := ""
			if s.Repo != nil && *s.Repo != "" {
				tag = "[" + *s.Repo + "] "
			}
			port := "none"
			if s.ExpectedPort != nil {
				port = fmt.Sprintf("%d", *s.ExpectedPort)
			}
			itemLines = append(itemLines, fmt.Sprintf("- [service] %s%s: %s — `%s` (port: %s)", tag, s.ID, s.Name, s.Command, port))
		}
		for _, d := range opts.CurrentView.Deliveries {
			tag := ""
			if d.Repo != nil && *d.Repo != "" {
				tag = "[" + *d.Repo + "] "
			}
			itemLines = append(itemLines, fmt.Sprintf("- [delivery] %s%s: %s — `%s` (artifacts: %s)", tag, d.ID, d.Name, d.Command, strings.Join(d.ArtifactPatterns, ", ")))
		}
	} else if opts.CurrentProject != nil {
		for _, s := range opts.CurrentProject.Services {
			tag := ""
			if s.Repo != "" {
				tag = "[" + s.Repo + "] "
			}
			port := "none"
			if s.ExpectedPort != nil {
				port = fmt.Sprintf("%d", *s.ExpectedPort)
			}
			itemLines = append(itemLines, fmt.Sprintf("- [service] %s%s: %s — `%s` (port: %s)", tag, s.ID, s.Name, s.Command, port))
		}
		for _, d := range opts.CurrentProject.Deliveries {
			tag := ""
			if d.Repo != "" {
				tag = "[" + d.Repo + "] "
			}
			itemLines = append(itemLines, fmt.Sprintf("- [delivery] %s%s: %s — `%s` (artifacts: %s)", tag, d.ID, d.Name, d.Command, strings.Join(d.ArtifactPatterns, ", ")))
		}
	}
	if len(itemLines) == 0 {
		itemLines = []string{"- （暂无）"}
	}

	if len(opts.RootEntries) >= 2 {
		missing := 0
		lines := []string{
			fmt.Sprintf("请核对多仓库工作区「%s」（共 %d 个根目录）的 AGY Runner 注册表是否完整且与各仓库最新脚本、端口及打包输出一致。", name, len(opts.RootEntries)),
			"",
			"工作区仓库状态：",
		}
		for _, entry := range opts.RootEntries {
			status := "[已注册]"
			if !entry.Registered {
				status = "[未注册]"
				missing++
			}
			label := entry.Name
			if label == "" {
				label = entry.RepoID
			}
			if label == "" {
				label = entry.WorkspacePath
			}
			lines = append(lines, fmt.Sprintf("- %s %s — `%s`", status, label, entry.WorkspacePath))
		}
		lines = append(lines, "", "当前已注册项：")
		lines = append(lines, itemLines...)
		lines = append(lines, "")
		if missing > 0 {
			lines = append(lines,
				fmt.Sprintf("注意：仍有 %d 个仓库未注册，请务必逐一检查并**以各自仓库路径作为 `workspacePath`** 调用 `runner_register_project` 完成补全，不要只停留在已注册的前端仓库。", missing),
				"",
			)
		}
		lines = append(lines, "如发现任意仓库的启动命令、端口、依赖或产物路径变化，请调用 `runner_upsert_item` 更新；移除已废弃项请调用 `runner_remove_item`。")
		return strings.Join(lines, "\n")
	}

	lines := []string{
		fmt.Sprintf("请核对项目「%s」（路径：%s）的 AGY Runner 注册表是否与当前仓库脚本、端口及打包输出一致。", name, opts.WorkspacePath),
		"",
		"当前已注册项：",
	}
	lines = append(lines, itemLines...)
	lines = append(lines, "", "如发现启动命令、端口、依赖或产物路径变化，请调用 `runner_upsert_item` 更新，移除已废弃项请调用 `runner_remove_item`。")
	return strings.Join(lines, "\n")
}

func buildFixPrompt(opts model.BuildFixPromptOptions) string {
	kindLabel := "常驻服务"
	retryAction := "restart"
	if opts.Kind == "delivery" {
		kindLabel = "打包交付"
		retryAction = "build"
	}
	exitText := "未知"
	status := "error"
	errSummary := "未知错误"
	var conflictLines []string
	if opts.RuntimeState != nil {
		if opts.RuntimeState.ExitCode != nil {
			exitText = fmt.Sprintf("%d", *opts.RuntimeState.ExitCode)
		}
		if opts.RuntimeState.Status != "" {
			status = opts.RuntimeState.Status
		}
		if opts.RuntimeState.ErrorSummary != nil && *opts.RuntimeState.ErrorSummary != "" {
			errSummary = *opts.RuntimeState.ErrorSummary
		}
		if opts.RuntimeState.ConflictKind != nil && *opts.RuntimeState.ConflictKind != "" {
			owner := "未知"
			if opts.RuntimeState.ConflictOwner != nil && *opts.RuntimeState.ConflictOwner != "" {
				owner = *opts.RuntimeState.ConflictOwner
			}
			conflictLines = append(conflictLines,
				"- 冲突类型："+*opts.RuntimeState.ConflictKind,
				"- 占用者："+owner,
			)
		}
	}
	trimmedTail := strings.TrimSpace(opts.TailOutput)
	if trimmedTail == "" {
		trimmedTail = "（无输出捕获）"
	}
	lines := []string{
		fmt.Sprintf("AGY Runner 执行%s失败，请排查并完成自愈闭环。", kindLabel),
		"",
		"项目路径：" + opts.WorkspacePath,
		"任务类型：" + opts.Kind,
		"任务 ID：" + opts.ItemID,
		"任务名称：" + opts.ItemName,
		fmt.Sprintf("执行命令：`%s`", opts.Command),
		"当前状态：" + status,
		"错误摘要：" + errSummary,
		"退出码：" + exitText,
	}
	lines = append(lines, conflictLines...)
	lines = append(lines,
		"",
		"最近输出尾部（最多 80 行 / 16KB）：",
		"```",
		trimmedTail,
		"```",
		"",
		"请按以下自愈步骤执行：",
		"1. 定位并修复导致失败的根本原因（代码、依赖、端口、脚本或产物路径）。",
		"2. 若启动命令、端口或产物 glob 发生变更，调用 `runner_upsert_item` 同步更新注册表。",
		fmt.Sprintf(`3. 调用 %s 重新执行（workspacePath: "%s", itemId: "%s", action: "%s"），验证结果回到绿灯状态。`, "`runner_trigger_item`", opts.WorkspacePath, opts.ItemID, retryAction),
	)
	return strings.Join(lines, "\n")
}

func sanitizeConversationID(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.HasPrefix(trimmed, "-") || controlCharsRe.MatchString(trimmed) {
		return ""
	}
	return trimmed
}

func sanitizeTitle(raw string) string {
	cleaned := strings.TrimSpace(strings.NewReplacer("\r", " ", "\n", " ", "\t", " ").Replace(raw))
	if cleaned == "" {
		cleaned = "AGY Runner"
	}
	runes := []rune(cleaned)
	if len(runes) > 80 {
		return string(runes[:80])
	}
	return cleaned
}

func normalizeLSEndpoint(raw string) string {
	trimmed := strings.TrimRight(strings.TrimSpace(raw), "/")
	if trimmed == "" {
		return ""
	}
	lower := strings.ToLower(trimmed)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
		return trimmed + "/product.v1.ConversationService/CreateConversation"
	}
	return "http://" + trimmed + "/product.v1.ConversationService/CreateConversation"
}

func (r *Runtime) dispatchAITask(ctx context.Context, opts model.DispatchAITaskOptions) model.DispatchAITaskResult {
	safeTitle := sanitizeTitle(opts.Title)
	cleanCID := sanitizeConversationID(opts.ConversationID)

	if cleanCID != "" {
		exe := strings.TrimSpace(r.env("ANTIGRAVITY_AGENTAPI_EXE"))
		var bin string
		var args []string
		if exe != "" {
			bin = exe
			args = []string{"agentapi", "send-message", "--title", safeTitle, cleanCID, opts.Prompt}
		} else {
			bin = "agentapi"
			args = []string{"send-message", cleanCID, opts.Prompt}
		}
		execCtx, cancel := context.WithTimeout(ctx, defaultAgentAPITimeout)
		_, err := r.execAgentAPI(execCtx, bin, args, opts.ProjectID)
		cancel()
		if err == nil {
			return model.DispatchAITaskResult{
				Dispatched:     true,
				Mode:           "current_conversation",
				ConversationID: cleanCID,
				Prompt:         opts.Prompt,
				Title:          safeTitle,
			}
		}
	}

	endpoint := normalizeLSEndpoint(r.env("ANTIGRAVITY_LS_ADDRESS"))
	if endpoint != "" {
		payload := map[string]any{
			"title":  safeTitle,
			"prompt": []map[string]string{{"text": opts.Prompt}},
		}
		hostProjectID := strings.TrimSpace(opts.ProjectID)
		if hostProjectID == "" {
			hostProjectID = strings.TrimSpace(r.env("ANTIGRAVITY_PROJECT_ID"))
		}
		if hostProjectID != "" && !hexID12Re.MatchString(hostProjectID) {
			payload["projectId"] = hostProjectID
		}
		if body, err := json.Marshal(payload); err == nil {
			reqCtx, cancel := context.WithTimeout(ctx, defaultAgentAPITimeout)
			req, reqErr := http.NewRequestWithContext(reqCtx, http.MethodPost, endpoint, bytes.NewReader(body))
			if reqErr == nil {
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set("Connect-Protocol-Version", "1")
				if csrf := strings.TrimSpace(r.env("ANTIGRAVITY_CSRF_TOKEN")); csrf != "" {
					req.Header.Set("x-antigravity-csrf-token", csrf)
				}
				client := &http.Client{}
				resp, doErr := client.Do(req)
				if doErr == nil {
					var data map[string]any
					_ = json.NewDecoder(resp.Body).Decode(&data)
					_ = resp.Body.Close()
					if resp.StatusCode >= 200 && resp.StatusCode < 300 {
						newCID := extractConversationID(data)
						if newCID != "" {
							cancel()
							return model.DispatchAITaskResult{
								Dispatched:     true,
								Mode:           "new_conversation",
								ConversationID: newCID,
								Prompt:         opts.Prompt,
								Title:          safeTitle,
							}
						}
					}
				}
			}
			cancel()
		}
	}

	return model.DispatchAITaskResult{
		Dispatched: false,
		Mode:       "modal",
		Prompt:     opts.Prompt,
		Title:      safeTitle,
	}
}

func extractConversationID(data map[string]any) string {
	if data == nil {
		return ""
	}
	if conv, ok := data["conversation"].(map[string]any); ok {
		if id, ok := conv["id"].(string); ok && strings.TrimSpace(id) != "" {
			return strings.TrimSpace(id)
		}
	}
	if id, ok := data["conversationId"].(string); ok && strings.TrimSpace(id) != "" {
		return strings.TrimSpace(id)
	}
	if id, ok := data["id"].(string); ok && strings.TrimSpace(id) != "" {
		return strings.TrimSpace(id)
	}
	return ""
}

func (r *Runtime) execAgentAPI(ctx context.Context, bin string, args []string, projectID string) ([]byte, error) {
	if r.cfg.AgentAPIExecFn != nil {
		return r.cfg.AgentAPIExecFn(ctx, bin, args, projectID)
	}
	cmd := exec.CommandContext(ctx, bin, args...)
	env := r.environSlice()
	if strings.TrimSpace(projectID) != "" {
		env = setEnvVar(env, "ANTIGRAVITY_PROJECT_ID", strings.TrimSpace(projectID))
	}
	cmd.Env = env
	return cmd.Output()
}
