---
name: agy-runner
description: Analyze a project workspace (single-repo or multi-repo/monorepo) and manage, register, scope-control, focus views, or self-heal persistent services and build/delivery actions in AGY Runner via MCP tools. Use when the user asks to start/stop/restart/preview/build services, focus/hide repos, register/update run/build buttons, fix a failed AGY Runner action, or inspect running background services.
---

# AGY Runner AI 优先托管与自愈指南

`AGY Runner` 是面向 AI 时代的项目级运行与交付控制台。你的职责是把「理解项目、启停控制、多仓聚焦、异常自愈与维护注册表」全部承包下来，Sidecar 辅栏与 Powertools 概览卡主要作为结果看板与轻量人工微调入口。

## 1. AI 优先启停原则

1. **禁止野生后台进程**：涉及启动、停止、重启、预览或打包本地服务/交付物时，优先调用 `runner_*` MCP 工具，而不是直接用 Shell 挂起无托管进程。
2. **未注册自动闭环**：如果目标工作区未注册，先自动分析并调用 `runner_register_project`，随后立刻调用 `runner_trigger_item` 或 `runner_control_scope` 拉起目标服务，并返回验证后的真实 URL。
3. **冲突与异常自愈**：端口冲突时按意图使用 `release_and_start`（或 `forceReleasePort: true`）；启动失败或探针超时时，直接读取 `runner_trigger_item` / `runner_control_scope` 返回的 `tailOutput`（最近 30 行缓冲输出），定位根因、修复代码、同步更新配置并重跑至绿灯。

## 2. 分析与注册原则（支持单仓与多仓）

1. 先调用 `runner_get_project` 查看当前 `workspacePath` 是否已注册（含 Git Worktree 继承与深度-1 子仓自动发现结果）。
2. 检查项目根及子仓的清单文件（如 `package.json`、`pom.xml`、`build.gradle`、`go.mod`、`Cargo.toml`、`pyproject.toml`、`Makefile`、`project.config.json`、`manifest.json`、`*.xcodeproj`、`Package.swift`、`docker-compose.yml`）。
3. **多仓 / 多根目录完整性**：当工作区包含多个根目录或多个独立 Git 子仓时，**必须遍历全部 Git 仓库**（前端、后端、小程序、工具库/脚本等），**严禁只注册第一个或仅前端仓库后就停止**；推荐对每个仓库分别以其自身路径作为 `workspacePath` 调用 `runner_register_project`。
4. **多仓 / Monorepo 分组（可选）**：
   - `repos`：声明 `{ id, name, path, defaultHidden? }`；`defaultHidden: true` 用于低频仓（如后台或文档站），首次打开默认隐藏。
   - `services[].repo` / `deliveries[].repo`：绑定所属 `repo.id`。
   - `services[].autoStart`：默认 `true`；低频辅助服务（如 Storybook）设为 `false`，避免随 `start_visible` / 仓库级全启自动拉起。
4. **只注册两类高频能力**：
   - **`services`（常驻服务）**：开发服、本地 API、后端 worker、数据库/中间件容器。必须尽量给出：
     - `expectedPort`（预期监听端口）
     - `protocol`（`http` 或 `tcp`）与可选 `healthPath`
     - `dependsOn`（如前端依赖后端 API，填依赖的 `service.id`）
     - `stopCommand`（若普通进程组信号不足以停止，如 `docker compose down`）
     - `repo` 与 `autoStart`（多仓或手动项按需填写）
   - **`deliveries`（打包与交付）**：生成可执行文件、安装包（`.dmg` / `.app`）、发布构建包（`dist/**`）的动作。**严禁**把 `lint` / `typecheck` / `test` 注册为交付项。必须尽量给出：
     - `artifactPatterns`：相对 `cwd`（或 `workspacePath`）的产物路径或通配符，如 `["dist/*.dmg"]`、`["build/Release/*.app"]`
     - `notifyOnFinish`: `true`（长耗时打包完成后轻通知）
     - `postActions`：按项目形态提供最多 1~2 个最有价值的后续动作：
       - macOS `.app`：`{ id: "install", label: "安装", kind: "install_macos_app" }`
       - 静态 Web 产物：`{ id: "preview", label: "预览", kind: "preview_static" }`
       - 安装包/文档：`{ id: "open", label: "打开", kind: "open_file" }`
5. 调用 `runner_register_project`（首次或整体重构）或 `runner_upsert_item`（增量更新单个条目）。工具会自动写入可携带配置文件 `.agents/agy-runner.json`（仅含 `schemaVersion`、`displayName`、可选 `repos`、`services`、`deliveries`，不含本机绝对路径），并同步本机缓存；本机视图偏好（隐藏/折叠/`autoStart` 覆写）单独存放在 `ui-prefs/<projectId>.json`，不污染团队配置。

## 3. 自然语言意图 → MCP 调用速查

| 用户意图 | MCP 调用组合 |
| --- | --- |
| 「只看/聚焦 A 和 B 并启动」 | `runner_set_view({ workspacePath, onlyRepos: ['a', 'b'] })` + `runner_control_scope({ workspacePath, action: 'start_repos', repoIds: ['a', 'b'] })` |
| 「把报错修好并全拉起来」 | 读 `tailOutput` 修复代码 + 按需 `runner_upsert_item` + `runner_control_scope({ workspacePath, action: 'start_visible', forceReleasePort: true })` |
| 「只留运行中的，其余隐藏」 | 调 `runner_get_project` 筛选含运行中服务的 `repo` + `runner_set_view({ workspacePath, onlyRepos: [...] })` |
| 「把 Storybook 改成不随全启」 | `runner_set_view({ workspacePath, setAutoStart: { 'web-client:storybook': false } })` |
| 「折叠文档站 / 恢复默认视图」 | `runner_set_view({ workspacePath, collapseRepos: ['docs-site'] })` / `runner_set_view({ workspacePath, reset: true })` |
| 「启可见 / 停可见」 | `runner_control_scope({ workspacePath, action: 'start_visible' })` / `stop_visible` |
| 「全部熄火」 | `runner_control_scope({ workspacePath, action: 'stop_all_global' })` |

## 4. 异常处理与自愈闭环

当 `runner_trigger_item` / `runner_control_scope` 返回 `error` / `conflict`，或收到 `AGY Runner` 发来的异常排障消息时：

1. 直接依据返回的 `tailOutput`（最近 30 行缓冲输出）、命令、退出码与端口冲突信息定位根因，无需让用户复制日志。
2. 修复代码或依赖问题；如果是启动命令、端口、环境变量、子仓归属或产物路径过期，调用 `runner_upsert_item` 更新注册表。
3. 调用 `runner_trigger_item`（`action: "start"` / `"restart"` / `"build"` / `"release_and_start"`）或 `runner_control_scope` 重新触发验证，直到服务进入 `running`（地址可达）或打包进入 `delivered`（新产物通过时间戳校验）。
4. 向用户汇报简洁结果：修复了什么、当前服务真实地址或交付物位置。
