# AGY Runner 设计规范

> 面向 AI 时代的 Antigravity 项目级运行与交付控制台插件。
> 核心信条：**AI 负责理解、注册与排障自愈，人类只在 UI 上点按钮并获取可用结果。**

## 1. 背景与目标

传统 IDE 的 Runner 是「给人看终端日志的」，而 AI 时代的 Runner 应该是「只给人交付可用结果，把过程噪音和排障全留给 AI 的」：

- **零人工配置**：用户不手写命令、不维护配置文件；由 AI 通过 MCP 工具分析仓库并自动注册项目级服务与打包交付能力。
- **结果导向、零日志噪音**：默认界面不渲染终端日志流。后台仅在每个任务的环形内存缓冲（最多 80 行 / 16 KiB）中静默保留最近输出供 AI 排障读取。
  - 常驻服务运行态：突出展示经真实探针验证的 **可用端口与访问地址**（支持内置预览 / 外部浏览器 / 复制 URL）及重启、停止操作。
  - 打包交付完成态：突出展示经时间戳校验的 **新产出交付物卡片**（文件名、体积、完成时间、Finder 定位及后续快捷动作）。
  - 异常态：仅展示一句简明结论（如 `启动异常 · 退出码 1` 或 `未检测到本次新生成的交付物`）与主按钮 **`✨ 一键让 AI 处理`**。

### 非目标与反目标

- 不做通用终端模拟器或复杂任务编排 DAG 编辑器。
- 不把细碎的 `lint` / `typecheck` / `unit test` 塞满 UI 面板。
- 项目配置以仓库内可携带文件 `.agents/agy-runner.json` 为主（仅保存相对路径，方便跨项目复制与团队共享），本机 `~/.gemini/antigravity/plugin_data/agy-runner/` 仅作索引缓存与旧记录兼容。

## 2. 系统架构

```mermaid
flowchart LR
  User["用户 (UI 点击)"] --> AuxPane["Sidecar 辅栏面板"]
  User --> Slot["Powertools 右侧概览快捷卡"]
  AI["Antigravity Agent"] --> MCP["MCP Server (stdio)"]
  AI --> Rules["rules/AGENTS.md & Skill"]
  MCP -->|"优先转发 daemon.json"| Daemon["Sidecar 守护进程"]
  AuxPane --> Daemon
  Slot --> Registry["RegistryStore (JSON)"]
  Daemon --> Registry
  Daemon --> PM["ProcessManager"]
  PM --> Env["EnvLoader (zsh -lic + .env)"]
  PM --> Probe["PortProbe (URL 嗅探 + lsof)"]
  PM --> Artifact["ArtifactVerifier (mtime + .app)"]
  Daemon --> Handoff["AI Handoff (ConversationService)"]
```

### 选型依据（方案 A）

- **Sidecar 常驻辅栏面板 + MCP 注册工具 + Powertools 概览快捷卡**：
  - `window.sidecar.onWorkspaceChange` 毫秒级跟随当前对话切换项目能力。
  - 独立守护进程托管服务生命周期，切对话或关闭面板不中断正在运行的服务。
  - MCP Server 与 Sidecar 通过 `daemon.json`（权限 `0o600`）本地回环联动，AI 注册后 UI 立即同步；Sidecar 未启动时 MCP 可直接写入 `RegistryStore`。
  - 未连接宿主或启动 `--demo` 时可独立以 Standalone HTTP 模式运行交互原型。

## 3. 数据模型

主配置（可携带、无本机绝对路径）：`<workspacePath>/.agents/agy-runner.json`。
本机索引缓存：`${AGY_RUNNER_DATA_DIR:-~/.gemini/antigravity/plugin_data/agy-runner}/projects/<projectId>.json`。

读取优先级：`.agents/agy-runner.json` > 本机 `plugin_data` 缓存 > Git Worktree 继承（优先读主仓库 `.agents/agy-runner.json`）。

```ts
// 写入 <workspacePath>/.agents/agy-runner.json 的可携带结构
interface PortableProjectConfig {
  schemaVersion: 1;
  displayName: string;
  services: ServiceSpec[];
  deliveries: DeliverySpec[];
}

// 本机 plugin_data 索引缓存结构
interface ProjectRegistry {
  projectId: string;           // workspacePath 的 SHA-1 前 12 位
  workspacePath: string;       // 规范化绝对路径
  gitCommonDir?: string;       // 用于 Git Worktree 自动继承
  displayName: string;
  updatedAt: string;           // ISO 8601
  services: ServiceSpec[];
  deliveries: DeliverySpec[];
}

interface ServiceSpec {
  id: string;
  name: string;
  command: string;
  cwd?: string;                // 相对 workspacePath 或绝对路径
  stopCommand?: string;
  expectedPort?: number;
  protocol?: 'http' | 'tcp';
  healthPath?: string;         // 默认 '/'
  urlTemplate?: string;        // 默认 'http://localhost:{port}'
  env?: Record<string, string>;
  dependsOn?: string[];        // 依赖的其他 service id
}

interface DeliverySpec {
  id: string;
  name: string;
  command: string;
  cwd?: string;
  artifactPatterns: string[];  // 如 ['dist/*.dmg', 'build/Release/*.app']
  env?: Record<string, string>;
  notifyOnFinish?: boolean;
  postActions?: Array<{
    id: string;
    label: string;
    kind: 'install_macos_app' | 'preview_static' | 'open_file' | 'custom_command';
    target?: string;
    command?: string;
  }>;
}
```

## 4. 六大补全机制

1. **防假启动 & 防假打包**
   - 服务状态机：`stopped → starting → running | conflict | error`。`starting` 期间轮询 stdout/stderr 嗅探漂移 URL（如 `5173 → 5174`）并用 TCP/HTTP 探针确认端口真实连通后才切为 `running`。
   - 打包状态机：`idle → building → delivered | error`。启动时记录基准时间 `startedAtMs`，命令退出码为 0 后校验至少一个匹配产物满足 `mtimeMs >= startedAtMs - 1000`（macOS `.app` Bundle 按目录及 `Contents/MacOS/*` 最大 `mtimeMs` 计算并递归统计体积），否则判定为 `error`。
2. **野生进程认领 & 端口冲突一键接管**
   - 启动前调用 `lsof` 检查目标端口监听者与 `cwd`。
   - 属于当前项目目录 → 自动认领为 `running (external)`，支持直接点击地址、停止或重启。
   - 属于其他进程或兄弟 Worktree → 进入 `conflict`，提供 **`⚡ 释放占用并启动`**。
3. **交付后续快捷动作 & 系统通知**
   - 交付成功后展示 `Finder 中定位` 以及注册的 `postActions`（如 `安装到 Applications 并打开`、`本地预览产物`），并支持 macOS 非阻塞系统通知。
4. **注册表无感保鲜 & 自愈闭环**
   - 插件 `rules/AGENTS.md` 提醒 AI 在改动启动脚本、端口或打包流程时顺手调用 `runner_upsert_item` 同步。
   - 点击 **`✨ 一键让 AI 处理`** 自动生成包含命令、退出码、端口冲突详情、环形缓冲尾部报错的结构化载荷，要求 AI 修复代码后同步更新注册表并调用 `runner_trigger_item` 重跑验证至绿灯。
5. **跨项目后台运行总览 & Git Worktree 自动继承**
   - 底栏常驻 `⚡ 其他项目有 N 个服务运行中` 抽屉，支持单停与一键全部熄火。
   - 未单独注册的 Worktree 通过 `gitCommonDir` 自动继承主仓库能力清单，执行 `cwd` 与产物校验仍绑定当前 Worktree。
6. **macOS 桌面端环境变量兜底**
   - 启动时通过登录态 `zsh -lic` 快照真实环境变量并补齐 `mise` / `Homebrew` / `Cargo` / `~/.local/bin`，按项目合并 `.env` 与 `.env.local`（不覆盖显式 `item.env`）。

## 5. MCP 工具契约

| 工具名 | 用途 |
| --- | --- |
| `runner_get_project` | 读取项目（含 Worktree 继承）的服务、交付项与当前运行状态 |
| `runner_register_project` | 批量注册/覆盖项目的服务与打包交付能力 |
| `runner_upsert_item` | 增量新增或更新单个服务或打包交付项（用于保鲜与自愈） |
| `runner_remove_item` | 移除过期的服务或打包交付项 |
| `runner_trigger_item` | 触发 `start` / `stop` / `restart` / `build` / `release_and_start` |
| `runner_list_running` | 查询所有项目正在运行的后台服务列表 |

## 6. 原型与验证模式

通过 `npm run proto`（或 `node sidecars/runner/main.mjs --demo --port 17920`）启动独立交互原型，内置 5 大可切换场景：

1. `unregistered` — 未注册新项目空状态与 AI 自动注册演示
2. `daily` — 日常工作台（端口漂移 `5173 → 5174` 探针 + macOS DMG 时间戳校验与安装交付）
3. `wild-and-conflict` — 野生进程认领与端口冲突一键释放接管
4. `error-self-heal` — 零日志报错卡片与 AI 一键自愈闭环
5. `worktree-global` — Git Worktree 自动继承与跨项目后台一键熄火

同时支持在预览顶栏一键切换「深色 / 浅色主题」与「辅栏完整面板 / Powertools 右侧概览快捷卡」双形态。
