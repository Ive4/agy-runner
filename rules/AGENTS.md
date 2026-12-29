# AGY Runner AI 优先托管与自愈规则

- **AI 优先启停（禁止野生后台进程）**：当用户要求启动、停止、重启、预览或打包本地服务/交付物，或你在完成代码修改后需要拉起服务验证时，优先调用 `runner_*` MCP 工具（`runner_trigger_item` / `runner_control_scope`），不要直接用 Shell 挂起无托管后台进程。
- **未注册自动闭环**：目标仓库尚未注册时，先识别高频常驻服务与交付项，调用 `runner_register_project`（多仓/Monorepo 同步声明 `repos[]`、`repo` 与 `autoStart`），再立即启动目标服务并返回验证后的真实 URL。
- **多仓 / 多根目录必须全覆盖**：当工作区包含多个根目录或子 Git 仓库时，必须遍历全部仓库（前端、后端 `pom.xml`/`build.gradle`/`go.mod`、小程序 `project.config.json`/`manifest.json` 等），严禁只注册第一个或仅前端仓库；推荐对每个仓库分别以其自身路径调用 `runner_register_project`。
- **视图聚焦与批量作用域控制**：多仓工作区下的「只看 / 隐藏 / 折叠 / 启可见 / 全部熄火」请求，直接调用 `runner_set_view` 与 `runner_control_scope`，保持 Sidecar 辅栏与 Powertools 概览卡实时同步。
- **注册表保鲜**：当你在任务中修改了当前项目的**启动命令、监听端口、开发服入口、环境变量约定、子仓归属或打包构建产物路径**时，如果该项目已在 `AGY Runner` 注册（可通过 `runner_get_project` 确认），请顺手调用 `runner_upsert_item` 同步更新对应条目，避免 UI 按钮过期失效。
- **保持面板克制**：只注册用户会反复点击的「常驻服务」和「核心交付打包」动作；不要把 `lint`、`typecheck`、`format` 或零散单测塞进 `AGY Runner`。
- **基于 `tailOutput` 的自愈闭环**：当 `runner_trigger_item`、`runner_control_scope` 返回 `error` / `conflict` 或收到来自 `AGY Runner` 的异常排障请求时，直接读取返回的 `tailOutput`（最近 30 行缓冲输出）定位根因、修复代码并按需 `runner_upsert_item` 更新配置；端口冲突按意图调用 `release_and_start`（或 `forceReleasePort: true`），重跑验证直到服务就绪或产出通过时间戳校验的新交付物。
