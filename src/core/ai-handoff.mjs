import { execFile } from 'node:child_process';

const CONTROL_CHARS_RE = /[\u0000-\u001f\u007f]/;
const DEFAULT_AGENTAPI_TIMEOUT_MS = 10_000;

export function buildRegisterPrompt({ workspacePath, displayName } = {}) {
  const name = displayName || workspacePath;
  return [
    `请分析项目「${name}」（路径：${workspacePath}），识别其中的常驻开发/预览服务与核心打包交付命令。`,
    '',
    '要求：',
    '1. 只注册真正值得人类一键点击的常驻服务（services）和最终可交付打包（deliveries），不要塞入 lint / typecheck / unit test 等细碎命令。',
    '2. 为每个服务填写准确且可验证的 expectedPort、protocol、healthPath（默认 /）与 urlTemplate。',
    '3. 服务 cwd 与交付 artifactPatterns 尽量使用相对项目根目录的路径（如 dist/*.dmg、build/Release/*.app），方便配置跨项目复制复用，并填写合适的 postActions（如 install_macos_app / preview_static）。',
    '4. 完成后调用 MCP 工具 `runner_register_project`；它会自动写入项目内可携带配置文件 `.agents/agy-runner.json`（不含本机绝对路径）并同步本机缓存。',
  ].join('\n');
}

export function buildSyncPrompt({ workspacePath, displayName, currentProject } = {}) {
  const name = displayName || workspacePath;
  const services = (currentProject?.services || []).map((s) => `- [service] ${s.id}: ${s.name} — \`${s.command}\` (port: ${s.expectedPort ?? 'none'})`);
  const deliveries = (currentProject?.deliveries || []).map((d) => `- [delivery] ${d.id}: ${d.name} — \`${d.command}\` (artifacts: ${(d.artifactPatterns || []).join(', ')})`);

  return [
    `请核对项目「${name}」（路径：${workspacePath}）的 AGY Runner 注册表是否与当前仓库脚本、端口及打包输出一致。`,
    '',
    '当前已注册项：',
    ...(services.length || deliveries.length ? [...services, ...deliveries] : ['- （暂无）']),
    '',
    '如发现启动命令、端口、依赖或产物路径变化，请调用 `runner_upsert_item` 更新，移除已废弃项请调用 `runner_remove_item`。',
  ].join('\n');
}

export function buildFixPrompt({ workspacePath, kind, item, runtimeState, tailOutput } = {}) {
  const kindLabel = kind === 'delivery' ? '打包交付' : '常驻服务';
  const exitText =
    runtimeState?.exitCode !== null && runtimeState?.exitCode !== undefined
      ? String(runtimeState.exitCode)
      : '未知';
  const conflictLines = runtimeState?.conflictKind
    ? [
        `- 冲突类型：${runtimeState.conflictKind}`,
        `- 占用者：${runtimeState.conflictOwner || '未知'}`,
      ]
    : [];

  const trimmedTail = typeof tailOutput === 'string' && tailOutput.trim().length > 0
    ? tailOutput.trim()
    : '（无输出捕获）';

  return [
    `AGY Runner 执行${kindLabel}失败，请排查并完成自愈闭环。`,
    '',
    `项目路径：${workspacePath}`,
    `任务类型：${kind}`,
    `任务 ID：${item?.id ?? 'unknown'}`,
    `任务名称：${item?.name ?? 'unknown'}`,
    `执行命令：\`${item?.command ?? ''}\``,
    `当前状态：${runtimeState?.status ?? 'error'}`,
    `错误摘要：${runtimeState?.errorSummary ?? '未知错误'}`,
    `退出码：${exitText}`,
    ...conflictLines,
    '',
    '最近输出尾部（最多 80 行 / 16KB）：',
    '```',
    trimmedTail,
    '```',
    '',
    '请按以下自愈步骤执行：',
    '1. 定位并修复导致失败的根本原因（代码、依赖、端口、脚本或产物路径）。',
    '2. 若启动命令、端口或产物 glob 发生变更，调用 `runner_upsert_item` 同步更新注册表。',
    `3. 调用 \`runner_trigger_item\` 重新执行（workspacePath: "${workspacePath}", itemId: "${item?.id ?? ''}", action: "${kind === 'delivery' ? 'build' : 'restart'}"），验证结果回到绿灯状态。`,
  ].join('\n');
}

function sanitizeConversationId(raw) {
  if (typeof raw !== 'string') return '';
  const trimmed = raw.trim();
  if (!trimmed || trimmed.startsWith('-') || CONTROL_CHARS_RE.test(trimmed)) {
    return '';
  }
  return trimmed;
}

function sanitizeTitle(raw) {
  const cleaned = typeof raw === 'string' ? raw.replace(/[\r\n\t]+/g, ' ').trim() : '';
  return (cleaned || 'AGY Runner').slice(0, 80);
}

function invokeExecFile(execFileFn, exe, args, opts) {
  return new Promise((resolve) => {
    try {
      execFileFn(exe, args, opts, (error) => {
        resolve(!error);
      });
    } catch {
      resolve(false);
    }
  });
}

function normalizeLsEndpoint(rawAddress) {
  if (typeof rawAddress !== 'string') return '';
  const trimmed = rawAddress.trim().replace(/\/+$/, '');
  if (!trimmed) return '';
  if (/^https?:\/\//i.test(trimmed)) {
    return `${trimmed}/product.v1.ConversationService/CreateConversation`;
  }
  return `http://${trimmed}/product.v1.ConversationService/CreateConversation`;
}

export async function dispatchAiTask({
  prompt,
  title,
  conversationId,
  projectId,
  env = process.env,
  fetchImpl = fetch,
  execFileFn = execFile,
} = {}) {
  const safeTitle = sanitizeTitle(title);
  const cleanCid = sanitizeConversationId(conversationId);

  // Tier 1: send straight into the current conversation via official agentapi CLI
  if (cleanCid) {
    const execOpts = {
      env,
      shell: false,
      windowsHide: true,
      timeout: DEFAULT_AGENTAPI_TIMEOUT_MS,
    };
    const agentApiExe = typeof env?.ANTIGRAVITY_AGENTAPI_EXE === 'string'
      ? env.ANTIGRAVITY_AGENTAPI_EXE.trim()
      : '';
    if (agentApiExe) {
      const ok = await invokeExecFile(
        execFileFn,
        agentApiExe,
        ['agentapi', 'send-message', '--title', safeTitle, cleanCid, prompt],
        execOpts,
      );
      if (ok) {
        return {
          dispatched: true,
          mode: 'current_conversation',
          conversationId: cleanCid,
          prompt,
          title: safeTitle,
        };
      }
    } else {
      const ok = await invokeExecFile(
        execFileFn,
        'agentapi',
        ['send-message', cleanCid, prompt],
        execOpts,
      );
      if (ok) {
        return {
          dispatched: true,
          mode: 'current_conversation',
          conversationId: cleanCid,
          prompt,
          title: safeTitle,
        };
      }
    }
  }

  // Tier 2: create a new Antigravity conversation via Connect RPC
  const endpoint = normalizeLsEndpoint(env?.ANTIGRAVITY_LS_ADDRESS);
  if (endpoint) {
    const headers = {
      'Content-Type': 'application/json',
      'Connect-Protocol-Version': '1',
    };
    if (typeof env?.ANTIGRAVITY_CSRF_TOKEN === 'string' && env.ANTIGRAVITY_CSRF_TOKEN.trim()) {
      headers['x-antigravity-csrf-token'] = env.ANTIGRAVITY_CSRF_TOKEN.trim();
    }

    const body = {
      title: safeTitle,
      prompt: [{ text: prompt }],
    };
    const hostProjectId = typeof projectId === 'string' && projectId.trim()
      ? projectId.trim()
      : (typeof env?.ANTIGRAVITY_PROJECT_ID === 'string' ? env.ANTIGRAVITY_PROJECT_ID.trim() : '');
    if (hostProjectId && !/^[a-f0-9]{12}$/i.test(hostProjectId)) {
      body.projectId = hostProjectId;
    }

    try {
      const response = await fetchImpl(endpoint, {
        method: 'POST',
        headers,
        body: JSON.stringify(body),
      });
      if (response && response.ok) {
        const data = await response.json().catch(() => ({}));
        const newCid = data?.conversation?.id || data?.conversationId || data?.id || undefined;
        if (newCid) {
          return {
            dispatched: true,
            mode: 'new_conversation',
            conversationId: newCid,
            prompt,
            title: safeTitle,
          };
        }
      }
    } catch {
      // Fall through to modal fallback
    }
  }

  // Tier 3: offline standalone fallback
  return {
    dispatched: false,
    mode: 'modal',
    prompt,
    title: safeTitle,
  };
}
