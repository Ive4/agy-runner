---
name: agy-runner
description: Analyze a project workspace and register, refresh, or self-heal its persistent services and build/delivery actions in AGY Runner via MCP tools. Use when the user asks to register/update run/build buttons, fix a failed AGY Runner action, or inspect running background services.
---

# AGY Runner 注册与自愈指南

`AGY Runner` 是面向 AI 时代的项目级运行与交付控制台。你的职责是把「理解项目并维护注册表」全部承包下来，让用户只在 UI 上点击按钮并获取可用结果。

## 1. 分析与注册原则

1. 先调用 `runner_get_project` 查看当前 `workspacePath` 是否已注册（或已通过 Git Worktree 继承主仓库）。
2. 检查项目根及常见子目录的清单文件（如 `package.json`、`Cargo.toml`、`pyproject.toml`、`Makefile`、`*.xcodeproj`、`Package.swift`、`docker-compose.yml`）。
3. **只注册两类高频能力**：
   - **`services`（常驻服务）**：开发服、本地 API、后端 worker、数据库/中间件容器。必须尽量给出：
     - `expectedPort`（预期监听端口）
     - `protocol`（`http` 或 `tcp`）与可选 `healthPath`
     - `dependsOn`（如前端依赖后端 API，填依赖的 `service.id`）
     - `stopCommand`（若普通进程组信号不足以停止，如 `docker compose down`）
   - **`deliveries`（打包与交付）**：生成可执行文件、安装包（`.dmg` / `.app`）、发布构建包（`dist/**`）的动作。**严禁**把 `lint` / `typecheck` / `test` 注册为交付项。必须尽量给出：
     - `artifactPatterns`：相对 `cwd`（或 `workspacePath`）的产物路径或通配符，如 `["dist/*.dmg"]`、`["build/Release/*.app"]`
     - `notifyOnFinish`: `true`（长耗时打包完成后轻通知）
     - `postActions`：按项目形态提供最多 1~2 个最有价值的后续动作：
       - macOS `.app`：`{ id: "install", label: "安装", kind: "install_macos_app" }`
       - 静态 Web 产物：`{ id: "preview", label: "预览", kind: "preview_static" }`
       - 安装包/文档：`{ id: "open", label: "打开", kind: "open_file" }`
4. 调用 `runner_register_project`（首次或整体重构）或 `runner_upsert_item`（增量更新单个条目）。工具会自动写入项目目录内的可携带配置文件 `.agents/agy-runner.json`（仅含 `schemaVersion`、`displayName`、`services`、`deliveries`，不含本机绝对路径），并同步本机缓存；因此服务 `cwd` 与交付 `artifactPatterns` 应优先填写相对项目根目录的路径，方便跨项目复制复用。

## 2. 异常处理与自愈闭环

当收到 `AGY Runner` 发来的异常排障消息时：

1. 根据消息中附带的命令、退出码、端口冲突信息与尾部输出定位根因。
2. 修复代码或依赖问题；如果是启动命令、端口、环境变量或产物路径过期，调用 `runner_upsert_item` 更新注册表。
3. 调用 `runner_trigger_item`（`action: "start"` / `"restart"` / `"build"` / `"release_and_start"`）重新触发验证，直到服务进入 `running`（地址可达）或打包进入 `delivered`（新产物通过时间戳校验）。
4. 向用户汇报简洁结果：修复了什么、当前服务地址或交付物位置。
