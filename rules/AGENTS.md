# AGY Runner 注册表保鲜与自愈规则

- 当用户要求把项目的启动、停止、重启、打包或交付动作放进界面/Runner 时，激活 `agy-runner` 技能并调用 `runner_register_project` 或 `runner_upsert_item`。
- 当你在任务中修改了当前项目的**启动命令、监听端口、开发服入口、环境变量约定或打包构建产物路径**时，如果该项目已在 `AGY Runner` 注册（可通过 `runner_get_project` 确认），请顺手调用 `runner_upsert_item` 同步更新对应条目，避免 UI 按钮过期失效。
- **保持面板克制**：只注册用户会反复点击的「常驻服务」和「核心交付打包」动作；不要把 `lint`、`typecheck`、`format` 或零散单测塞进 `AGY Runner`。
- 收到来自 `AGY Runner` 的异常排障请求时，修复根因后若启动/构建命令或产物路径发生变化，必须同步调用 `runner_upsert_item`，并调用 `runner_trigger_item` 重跑验证直到状态就绪或产出通过时间戳校验的新交付物。
