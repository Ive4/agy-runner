# AGY Runner 多仓库工作区设计规范

> 面向包含多个 Git 仓库或子项目的 Antigravity 工作区，在保留「AI 自动注册、结果导向、零日志噪音」信条的前提下，提供可折叠分组、按需显隐、选择性启动与跨表面同步能力。

## 1. 背景与目标

当一个工作区根目录同时包含多个独立 Git 仓库（如 `web-client`、`api-gateway`、`desktop-app`、`admin-portal`、`docs-site`）或大型 Monorepo 下的多个逻辑子项目时，现有扁平列表存在以下问题：

- 服务与交付卡片平铺混杂，缺少按仓库/子项目边界的视觉归属与独立分支信息。
- 用户每次联调通常只关心其中 2~3 个仓库，但「全启」会拉起所有无关服务，面板也被低频项目占满。
- 仓库隐藏后如果仍有服务在后台运行，缺乏安全提醒与一键止血入口。
- 单仓工作区必须保持零回归，不增加多余工具栏噪音。

### 目标

1. **可折叠多仓分组**：按仓库/子项目聚合并支持独立展开/折叠、全折/全展，折叠后保留关键状态与活跃端口微缩操作条。
2. **按需显隐与选择性启动**：支持仓库级与服务级显隐、单仓「只看」、预设工作集、`随全启` 开关，以及 `启可见`（仅启动可见且参与全启的服务）。
3. **后台安全守卫**：隐藏仓库绝不静默杀进程；当隐藏仓库存在运行中服务时，常驻提示条支持一键查看或停止。
4. **双表面实时同步**：Sidecar 辅栏完整面板与 Powertools 右侧概览卡共享同一套显隐与运行态。
5. **单仓零回归**：仓库数量 `<= 1` 时自动退回现有扁平视图，隐藏所有多仓控制控件。

## 2. 多仓库工作区识别模式

| 模式 | 目录特征 | 归属解析方式 |
| --- | --- | --- |
| **多独立 Git 仓** | 父目录下并列多个含 `.git` 的子目录（可各自携带 `.agents/agy-runner.json`） | 每个子目录自动映射为一个 `repo`，独立读取各自 `.git/HEAD` 分支与 Worktree 信息 |
| **Monorepo 逻辑分组** | 单一 Git 仓库根下通过 `.agents/agy-runner.json` 的 `repos[]` 声明逻辑子项目 | 服务与交付项通过 `repo` 字段绑定，或按 `cwd` 前缀自动归组 |
| **单仓兼容模式** | 仅 0 或 1 个仓库分组 | 自动跳过多仓分组头部与多仓工具栏，保持原有扁平体验 |

## 3. 数据模型分层（团队可携带 vs 本机偏好）

遵循「配置可共享、视图偏好不入库」的原则，拆分两层持久化：

### 3.1 仓库内可携带配置（团队共享，入 Git）

位置：`<workspacePath>/.agents/agy-runner.json`（`schemaVersion: 1`，向后兼容）。

```ts
interface RepoGroupSpec {
  id: string;              // 稳定标识，如 'web-client'
  name: string;            // 展示名，如 'web-client' 或 'Web 客户端'
  path: string;            // 相对 workspacePath 的路径，如 'apps/web-client' 或 'web-client'
  defaultHidden?: boolean; // 可选：首次打开时默认隐藏（如低频管理后台/文档站）
}

interface PortableProjectConfig {
  schemaVersion: 1;
  displayName: string;
  repos?: RepoGroupSpec[]; // 可选：多仓/逻辑子项目定义
  services: Array<ServiceSpec & {
    repo?: string;         // 归属 repo.id；省略时根据嵌套配置或 cwd 自动推断
    autoStart?: boolean;   // 默认 true；false 表示默认不随「启可见」/仓库级全启拉起（如 Storybook）
  }>;
  deliveries: Array<DeliverySpec & {
    repo?: string;
  }>;
}
```

> 说明：现有不包含 `repos` / `repo` / `autoStart` 的配置文件无需迁移，行为完全兼容。

### 3.2 本机 UI 视图偏好（个人本地，不入 Git）

位置：`${AGY_RUNNER_DATA_DIR:-~/.gemini/antigravity/plugin_data/agy-runner}/ui-prefs/<projectId>.json`。

```ts
interface LocalUiPreferences {
  schemaVersion: 1;
  updatedAt: string;
  collapsedRepos: string[];        // 当前折叠的 repo.id 列表
  hiddenRepos: string[];           // 当前隐藏的 repo.id 列表
  hiddenItems: string[];           // 单独隐藏的 item 键列表（`${repoId}:${itemId}`）
  startupExcludedItems: string[];  // 用户覆写「不随全启」的 item 键列表
}
```

**优先级规则**：
- 项目首次加载无本地 `ui-prefs` 时，用 `repos[].defaultHidden` 初始化 `hiddenRepos`，用 `services[].autoStart === false` 初始化 `startupExcludedItems`。
- 一旦用户在本机调整显隐或「随全启」开关，以本地 `ui-prefs` 为准，避免污染团队共享的 `.agents/agy-runner.json`。

## 4. 紧凑交互与视觉规范（适配 `320px` 窄辅栏）

辅助面板可用空间有限，多仓视图以「单层边框、单行条目、低噪音折叠」为第一原则：

### 4.1 顶部极简双层结构（多仓模式）

1. **Header 栏（`38px` 单行）**：左侧仅显示工作区名（去掉多余的 `N 仓` 胶囊，单仓模式保留分支胶囊）；右侧为显隐管理按钮（`sliders` 图标 + `3/5`）与图标化 `同步` 按钮。
2. **极窄控制条（`28px`）**：替代三栏 Tab（`可见 / 运行中 / 已隐藏`）。
   - 左侧：单个 `仅运行 N` 筛选切换芯片。
   - 右侧：一键 `折叠 / 展开` 图标按钮 + 紧凑 `启可见` / `全停` 文字链接。
3. **底部静默隐藏条（`28px`）**：取消顶部琥珀色警告横幅，改为列表底部（全局底栏上方）一行虚线静默条（如 `已隐藏 2 仓 · 1 运行`）。点击该条打开显隐浮层；若隐藏仓存在运行中服务，右侧附带一键 **`停`** 按钮。

### 4.2 单层紧凑仓库分组（`.repo-group`）

取消「外框包内卡片」的双层边框，每个仓库是一个带细线分隔行的单层容器：

- **Header 行（`32px`）**：折叠箭头、聚合状态圆点、仓库名、紧凑数量/状态（`1/2`、`异常`、`冲突`）。**独立 Git 分支移至 `title` 悬停提示**，避免窄栏下挤压仓库名。右侧为快捷 `启动 / 停止` 图标与弱化的 `隐藏`（`eyeOff`）图标（隐藏后弹出含 **`撤销`** 的 Toast）。
- **聚合状态圆点优先级**：`error > conflict > starting/building > running > stopped`。
- **智能折叠态**：
  - 空闲折叠仓：严格占 **1 行（`32px`）**，不展示冗余交付产物芯片。
  - 含 **1 个**运行端口 / 冲突 / 异常项：直接将可点击微缩芯片 **内联显示在 Header 行内**（如 `:5174 ↗`、`⚡:8080`、`✨修复`），仍保持 `32px` 单行。
  - 含 **2 个及以上**活跃或告警项：在 Header 下方展开一条紧凑微缩行（`.repo-collapsed-strip`）。
- **展开态单行条目（`32px`）**：
  - **停止态服务**：`[● 名称 :端口]`（关闭全启时仅显示弱化 `手动`）+ `▶` 启动按钮。
  - **运行态服务（压成单行）**：`[● 名称 :5174↗]`（漂移端口呈琥珀色，悬停显示 `5173→5174`）+ 图标化 `[复制] [重启] [停止]`。
  - **冲突 / 异常服务**：`[● 名称 :8080占用]` + `⚡接管`；`[● 名称 探针超时]` + `✨修复`。
  - **交付项**：以 `package` 图标区分（取消独立 `交付` 子标题行）；交付完成单行显示 `[● 名称 38.4M]`（完整文件名放入 `title`）+ 主动作（`安装` / `预览`）+ 图标化 `定位` / `重打`。

### 4.3 轻量显隐浮层（`.visibility-popover`）

点击 Header 的 `X/Y` 或底部 `已隐藏 N 仓` 条弹出（锚定在 Header 下方，`max-height: 280px`），**去掉搜索框与自定义预设表单**：

- 顶栏：`仓库显隐` + `全显` / `仅运行` 快捷链接 + 关闭按钮。
- 仓库行（`28px`）：显隐复选框、状态圆点、仓库名、`只看` 链接（悬停高亮）；仅在细项 `> 1` 时显示展开箭头 `▸`。
- 细项行（`24px`）：逐项显隐复选框 + 名称 + 服务级紧凑 **`⚡ 全启 / 手动`** 切换按钮。

### 4.4 「启可见」与仓库级批量启动语义

- **工作区 `启可见`**：仅启动同时满足「所属仓库可见、服务本身可见、未排除出全启」的服务，执行后 Toast 提示启动数与跳过数（如 `已启动 2 项，跳过 1 个手动项`）。
- **工作区 `全停`**：停止当前可见仓库中所有运行中或启动中的服务，不影响隐藏仓库进程。
- **仓库级 `启动 / 停止`**：仅作用于当前仓库。

### 4.5 Powertools 右侧概览卡联动（`272px`）

- 标题 `运行与交付` 右侧提供极简二选一筛选切换 **`运行 | 交付`**（默认都不选表示展示全部；点击其一仅展示服务或仅展示交付，再次点击恢复全部）。
- 自动过滤 `hiddenRepos` 与 `hiddenItems`，多仓模式使用无分支标签的紧凑分组标题行。
- 存在隐藏仓库时底部显示 `+N 仓已隐藏`，点击打开 Sidecar 显隐浮层。
- 单仓模式保持原有无分组紧凑列表。

### 4.6 单个项设置（人工微调运行/打包脚本）

- **低噪音入口**：Sidecar 辅栏中每个服务与交付行右侧均提供一个弱化齿轮图标按钮（悬停或聚焦时高亮，宽度 `20px`，保证 `320px` 窄栏下不换行、不溢出）。
- **可编辑字段**：
  - 服务项：`名称 (name)`、`运行脚本 (command)`、`工作目录 (cwd)`、`预期端口 (expectedPort)`、`探针协议 (http/tcp)`、`停止命令 (stopCommand)` 及 **`参与「启可见」` (`autoStart`)** 开关（同步至本机 `startupExcludedItems`）。
  - 交付项：`名称 (name)`、`打包脚本 (command)`、`工作目录 (cwd)`、`产物路径 (artifactPatterns)`（逗号分隔）。
- **保存语义**：直接通过 `registryStore.upsertItem` 持久化回 `.agents/agy-runner.json`；若编辑的是运行中服务，弹窗底部提供 **`保存并重启`** 与 **`仅保存`** 双选项。

## 5. AI 主导启停与视图控制协议（免人工操作）

核心目标：**日常启停、端口接管、视图聚焦与异常自愈默认由 AI 通过 MCP 完成**；Sidecar 辅栏与 Powertools 概览卡主要作为「结果看板 + 极少人工微调入口」。

### 5.1 AI 优先托管原则

1. **禁止野生后台进程**：当用户要求「启动 / 停止 / 重启 / 预览 / 打包」某个服务，或 AI 完成代码修改需要启动服务做运行验证时，优先调用 AGY Runner MCP 工具，而不是直接用 Shell 挂起无托管进程。
2. **未注册自动闭环**：目标仓库未注册时，AI 先自动识别服务/打包项并调用 `runner_register_project`，随后立即拉起目标服务并返回验证后的真实 URL。
3. **冲突与异常自愈**：遇到端口冲突时按意图调用 `release_and_start` 接管；遇到启动失败或探针超时，直接读取返回的 `tailOutput` 定位根因、修复代码、同步更新配置并重跑验证至绿灯。

### 5.2 MCP 工具扩展契约

| 工具名 | 变更 | 参数与返回要点 |
| --- | --- | --- |
| `runner_control_scope` | **新增** | `{ workspacePath, action: 'start_visible' \| 'stop_visible' \| 'start_repos' \| 'stop_repos' \| 'restart_repos' \| 'stop_all_global', repoIds?, respectAutoStart?, forceReleasePort? }` — 批量作用域启停，返回每项最新状态、真实 URL 与失败项 `tailOutput` |
| `runner_set_view` | **新增** | `{ workspacePath, onlyRepos?, showRepos?, hideRepos?, collapseRepos?, expandRepos?, setAutoStart?, reset? }` — 直接修改本机 `ui-prefs/<projectId>.json` 并广播版本号，实时同步刷新 Sidecar 与 Powertools |
| `runner_trigger_item` | **增强** | 当目标进入 `error` 或 `conflict` 时，返回值附带 `tailOutput`（最近 30 行缓冲输出），支持 AI 单轮自愈无需用户复制日志 |

### 5.3 规则与技能联动（`rules/AGENTS.md` & `skills/agy-runner/SKILL.md`）

- 在 `rules/AGENTS.md` 新增 **AI 优先启停规则**：涉及本地服务启停、预览、打包或多仓聚焦时优先走 `runner_*` 工具。
- 在 `skills/agy-runner/SKILL.md` 补充自然语言意图映射：
  - 「只看/聚焦 A 和 B 并启动」 → `runner_set_view(onlyRepos: ['a', 'b'])` + `runner_control_scope(action: 'start_repos', repoIds: ['a', 'b'])`
  - 「把报错修好并全拉起来」 → 读 `tailOutput` 修复代码 + `runner_upsert_item`（如有变更）+ `runner_control_scope(action: 'start_visible', forceReleasePort: true)`
  - 「只留运行中的，其余隐藏」 → 查 `runner_get_project` 过滤运行仓 + `runner_set_view(onlyRepos: [...])`
  - 「全部熄火」 → `runner_control_scope(action: 'stop_all_global')`

## 6. 交互原型

独立交互原型文件：[multi-repo-prototype.html](file:///Users/ive4/Projects/agy-runner/docs/prototypes/multi-repo-prototype.html)。

双击或在浏览器打开即可体验，默认以 `320px` 窄辅栏 + `272px` Powertools 概览卡并排展示，内置 4 个场景：

- `multi-daily`（日常多仓）：5 个仓库（3 可见、2 隐藏且含 1 运行中），展示端口漂移、手动项、单行运行/交付条目与底部静默隐藏条。
- `multi-issues`（异常与冲突）：4 个仓库，展示折叠态单行内联告警芯片（`✨修复` / `⚡:8080`）、一键接管与 AI 自愈模拟。
- `multi-many`（6仓密集）：6 个仓库，演示高密度折叠与按需显隐在 `320px` 窄栏下的空间效率。
- `single-repo`（单仓兼容）：1 个仓库，验证自动隐藏所有多仓控件、零视觉回归。

支持切换：`并排 / 仅辅栏 / 仅概览`、辅栏宽度 `320px / 380px`、`深色 / 浅色` 主题与 `重置`。

## 7. 后续落地路线图（待原型确认后执行）

| 阶段 | 模块 / 文件 | 改动摘要 |
| --- | --- | --- |
| 1 | `src/core/paths.mjs` | 新增 `resolveUiPrefsPath(dataDir, projectId)` |
| 2 | `src/core/registry-store.mjs` | 扫描并合并嵌套 `.agents/agy-runner.json`，解析 `repos[]`、`repo`、`autoStart` 与各子仓 `.git/HEAD` 分支 |
| 3 | `src/core/ui-prefs-store.mjs`（新增） | 读写本机 `ui-prefs/<projectId>.json`（原子写入，管理折叠、显隐与全启排除） |
| 4 | `src/core/process-manager.mjs` | `getProjectView` 返回 `repos`、`uiPrefs` 与各分组聚合状态；`startAllServices` / `stopAllServices` 支持 `repoId`、`visibleOnly`、`respectAutoStart` 与 `forceReleasePort` |
| 5 | `sidecars/runner/main.mjs` | 新增 `/api/ui-prefs/update`、`POST /api/item/update`、`/internal/control-scope`、`/internal/set-view` 与作用域批量控制；同步广播版本变化 |
| 6 | `sidecars/runner/public/*` | 实现紧凑单层多仓折叠分组、显隐浮层、单个项设置弹窗、底部静默隐藏条与单仓自动退回 |
| 7 | `sidecars/runner/powertools-slot-provider.mjs` | 读取 `uiPrefs` 过滤隐藏仓/项，增加 `运行 \| 交付` 筛选切换与 `+N 仓已隐藏` 行 |
| 8 | `mcp/server.mjs` | 新增 `runner_control_scope` 与 `runner_set_view`；增强 `runner_trigger_item` 失败时附带 `tailOutput`；更新 Schema 支持 `repos` / `repo` / `autoStart` |
| 9 | `rules/AGENTS.md` & `skills/agy-runner/SKILL.md` | 写入 AI 优先启停规则与多仓自然语言意图 → MCP 调用指引 |
| 10 | `test/` | 补充多仓合并、本地偏好持久化、选择性 `启可见`、AI 作用域控制工具与单仓向后兼容测试 |
