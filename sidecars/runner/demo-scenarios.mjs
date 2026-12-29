export const DEMO_SCENARIOS = Object.freeze([
  { id: 'unregistered', label: '未注册' },
  { id: 'daily', label: '日常' },
  { id: 'wild-and-conflict', label: '冲突' },
  { id: 'error-self-heal', label: '自愈' },
  { id: 'worktree-global', label: '工作树' },
]);

const VALID_SCENARIO_IDS = new Set(DEMO_SCENARIOS.map((item) => item.id));

export const DEFAULT_DEMO_SCENARIO = 'daily';

function clone(value) {
  return JSON.parse(JSON.stringify(value));
}

function createScenarioFixtures() {
  return {
    unregistered: {
      registered: false,
      workspacePath: '/Users/demo/new-app',
      displayName: 'new-app',
      gitBranch: 'main',
      isWorktree: false,
      inheritedFrom: null,
      inheritedName: null,
      services: [],
      deliveries: [],
      otherRunning: [],
    },
    daily: {
      registered: true,
      workspacePath: '/Users/demo/studio-app',
      displayName: 'studio-app',
      gitBranch: 'main',
      isWorktree: false,
      inheritedFrom: null,
      inheritedName: null,
      services: [
        {
          id: 'web',
          name: 'Web 前端',
          command: 'pnpm dev',
          expectedPort: 5173,
          status: 'running',
          activePort: 5174,
          activeUrl: 'http://localhost:5174',
          driftedFromPort: 5173,
          external: false,
          externalPid: null,
          conflictKind: null,
          conflictOwner: null,
          errorSummary: null,
        },
        {
          id: 'api',
          name: 'API 服务',
          command: 'node src/server.mjs',
          expectedPort: 3000,
          status: 'stopped',
          activePort: null,
          activeUrl: null,
          driftedFromPort: null,
          external: false,
          externalPid: null,
          conflictKind: null,
          conflictOwner: null,
          errorSummary: null,
        },
      ],
      deliveries: [
        {
          id: 'dmg',
          name: '桌面端 DMG',
          command: 'pnpm build:dmg',
          status: 'delivered',
          durationMs: 14200,
          durationText: '14.2s',
          finishedAt: new Date().toISOString(),
          artifact: {
            name: 'AGY-Runner-0.1.0.dmg',
            path: '/Users/demo/studio-app/dist/AGY-Runner-0.1.0.dmg',
            relativePath: 'dist/AGY-Runner-0.1.0.dmg',
            sizeBytes: 40265318,
            sizeFormatted: '38.4 MB',
            mtimeMs: Date.now(),
            isAppBundle: false,
          },
          postActions: [
            { id: 'install-app', label: '安装', kind: 'install_macos_app' },
          ],
          errorSummary: null,
        },
        {
          id: 'site',
          name: '静态站',
          command: 'pnpm build',
          status: 'idle',
          durationMs: null,
          durationText: null,
          finishedAt: null,
          artifact: null,
          postActions: [
            { id: 'preview-dist', label: '预览', kind: 'preview_static', target: 'dist' },
          ],
          errorSummary: null,
        },
      ],
      otherRunning: [],
    },
    'wild-and-conflict': {
      registered: true,
      workspacePath: '/Users/demo/studio-app',
      displayName: 'studio-app',
      gitBranch: 'main',
      isWorktree: false,
      inheritedFrom: null,
      inheritedName: null,
      services: [
        {
          id: 'web',
          name: 'Web 前端',
          command: 'pnpm dev',
          expectedPort: 5173,
          status: 'running',
          activePort: 5173,
          activeUrl: 'http://localhost:5173',
          driftedFromPort: null,
          external: true,
          externalPid: 48211,
          conflictKind: null,
          conflictOwner: null,
          errorSummary: null,
        },
        {
          id: 'api',
          name: 'API 服务',
          command: 'node src/server.mjs',
          expectedPort: 8080,
          status: 'conflict',
          activePort: null,
          activeUrl: null,
          driftedFromPort: null,
          external: false,
          externalPid: 41902,
          conflictKind: 'process',
          conflictOwner: 'node',
          errorSummary: null,
        },
        {
          id: 'docs',
          name: '文档站',
          command: 'pnpm docs:dev',
          expectedPort: 5174,
          status: 'conflict',
          activePort: null,
          activeUrl: null,
          driftedFromPort: null,
          external: false,
          externalPid: 45120,
          conflictKind: 'worktree',
          conflictOwner: 'main',
          errorSummary: null,
        },
      ],
      deliveries: [
        {
          id: 'app',
          name: 'macOS App',
          command: 'pnpm build:app',
          status: 'idle',
          durationMs: null,
          durationText: null,
          finishedAt: null,
          artifact: null,
          postActions: [
            { id: 'install-app', label: '安装', kind: 'install_macos_app' },
          ],
          errorSummary: null,
        },
      ],
      otherRunning: [],
    },
    'error-self-heal': {
      registered: true,
      workspacePath: '/Users/demo/studio-app',
      displayName: 'studio-app',
      gitBranch: 'fix/startup',
      isWorktree: false,
      inheritedFrom: null,
      inheritedName: null,
      services: [
        {
          id: 'web',
          name: 'Web 前端',
          command: 'pnpm dev --port 5173',
          expectedPort: 5173,
          status: 'error',
          activePort: null,
          activeUrl: null,
          driftedFromPort: null,
          external: false,
          externalPid: null,
          conflictKind: null,
          conflictOwner: null,
          errorSummary: '启动失败 (1)',
        },
        {
          id: 'api',
          name: 'API 服务',
          command: 'node src/server.mjs',
          expectedPort: 3000,
          status: 'error',
          activePort: null,
          activeUrl: null,
          driftedFromPort: null,
          external: false,
          externalPid: null,
          conflictKind: null,
          conflictOwner: null,
          errorSummary: '探针超时',
        },
      ],
      deliveries: [
        {
          id: 'dmg',
          name: '桌面端 DMG',
          command: 'pnpm build:dmg',
          status: 'error',
          durationMs: 6800,
          durationText: '6.8s',
          finishedAt: new Date().toISOString(),
          artifact: null,
          postActions: [
            { id: 'install-app', label: '安装', kind: 'install_macos_app' },
          ],
          errorSummary: '未产出新文件',
        },
      ],
      otherRunning: [],
    },
    'worktree-global': {
      registered: true,
      workspacePath: '/Users/demo/studio-app-wt-ui',
      displayName: 'studio-app',
      gitBranch: 'feat/runner-ui',
      isWorktree: true,
      inheritedFrom: '/Users/demo/studio-app',
      inheritedName: 'studio-app',
      services: [
        {
          id: 'web',
          name: 'Web 前端',
          command: 'pnpm dev',
          expectedPort: 5173,
          status: 'running',
          activePort: 5175,
          activeUrl: 'http://localhost:5175',
          driftedFromPort: 5173,
          external: false,
          externalPid: null,
          conflictKind: null,
          conflictOwner: null,
          errorSummary: null,
        },
      ],
      deliveries: [
        {
          id: 'site',
          name: '静态站',
          command: 'pnpm build',
          status: 'delivered',
          durationMs: 4600,
          durationText: '4.6s',
          finishedAt: new Date().toISOString(),
          artifact: {
            name: 'dist',
            path: '/Users/demo/studio-app-wt-ui/dist',
            relativePath: 'dist',
            sizeBytes: 3355443,
            sizeFormatted: '3.2 MB',
            mtimeMs: Date.now(),
            isAppBundle: false,
          },
          postActions: [
            { id: 'preview-dist', label: '预览', kind: 'preview_static', target: 'dist' },
          ],
          errorSummary: null,
        },
      ],
      otherRunning: [
        {
          workspacePath: '/Users/demo/marketing-site',
          projectName: 'marketing-site',
          serviceId: 'web',
          serviceName: 'Astro',
          activePort: 4321,
          activeUrl: 'http://localhost:4321',
        },
        {
          workspacePath: '/Users/demo/billing-api',
          projectName: 'billing-api',
          serviceId: 'api',
          serviceName: 'API',
          activePort: 8787,
          activeUrl: 'http://localhost:8787',
        },
      ],
    },
  };
}

const DEMO_TAIL_LOGS = Object.freeze({
  web: [
    'vite v6.1.0 dev server starting...',
    'Error: Cannot find module "./config/runtime.mjs" imported from src/main.ts',
    'ELIFECYCLE Command failed with exit code 1.',
  ].join('\n'),
  api: [
    'Listening on unix socket /tmp/api-dev.sock',
    'WARN: PORT env not set, TCP 127.0.0.1:3000 never opened',
    'Probe timeout after 25000ms on http://127.0.0.1:3000/health',
  ].join('\n'),
  dmg: [
    'vite build completed in 6.4s',
    'Skipped hdiutil step because signing identity is empty',
    'Artifact verifier: no matching dist/*.dmg newer than build start',
  ].join('\n'),
});

export function normalizeScenarioId(scenarioId) {
  if (typeof scenarioId === 'string' && VALID_SCENARIO_IDS.has(scenarioId)) {
    return scenarioId;
  }
  return DEFAULT_DEMO_SCENARIO;
}

/**
 * Interactive demo state controller used when running with `--demo` or `?demo=1`.
 *
 * @param {{ onChange?: (reason: string) => void, initialScenario?: string }} [options]
 */
export function createDemoController(options = {}) {
  const onChange = typeof options.onChange === 'function' ? options.onChange : () => {};
  let fixtures = createScenarioFixtures();
  let activeScenario = normalizeScenarioId(options.initialScenario);
  const timers = new Set();

  function schedule(fn, ms) {
    const timer = setTimeout(() => {
      timers.delete(timer);
      fn();
    }, ms);
    timer.unref?.();
    timers.add(timer);
  }

  function clearTimers() {
    for (const timer of timers) {
      clearTimeout(timer);
    }
    timers.clear();
  }

  function getState(scenarioId) {
    const id = normalizeScenarioId(scenarioId ?? activeScenario);
    return fixtures[id];
  }

  function notify(reason) {
    onChange(reason);
  }

  function listScenarios() {
    return DEMO_SCENARIOS.map((item) => ({ ...item }));
  }

  function getScenarioId() {
    return activeScenario;
  }

  function selectScenario(scenarioId) {
    activeScenario = normalizeScenarioId(scenarioId);
    notify(`demo:select:${activeScenario}`);
    return getProjectView(activeScenario);
  }

  function reset(scenarioId) {
    clearTimers();
    const target = scenarioId ? normalizeScenarioId(scenarioId) : activeScenario;
    const fresh = createScenarioFixtures();
    fixtures[target] = fresh[target];
    activeScenario = target;
    notify(`demo:reset:${target}`);
    return getProjectView(target);
  }

  function getProjectView(scenarioId) {
    return clone(getState(scenarioId));
  }

  function findService(state, itemId) {
    return state.services.find((item) => item.id === itemId) ?? null;
  }

  function findDelivery(state, itemId) {
    return state.deliveries.find((item) => item.id === itemId) ?? null;
  }

  function markServiceRunning(service, port = null) {
    const nextPort = port ?? service.expectedPort ?? 3000;
    const drifted = service.expectedPort && nextPort !== service.expectedPort
      ? service.expectedPort
      : null;
    service.status = 'running';
    service.activePort = nextPort;
    service.activeUrl = `http://localhost:${nextPort}`;
    service.driftedFromPort = drifted;
    service.external = false;
    service.externalPid = null;
    service.conflictKind = null;
    service.conflictOwner = null;
    service.errorSummary = null;
  }

  function performServiceAction({ itemId, action, scenarioId } = {}) {
    const id = normalizeScenarioId(scenarioId ?? activeScenario);
    activeScenario = id;
    const state = getState(id);

    if (action === 'start_all') {
      for (const service of state.services) {
        if (service.status === 'stopped' || service.status === 'error') {
          service.status = 'starting';
          service.errorSummary = null;
          const targetId = service.id;
          schedule(() => {
            const current = findService(getState(id), targetId);
            if (current && current.status === 'starting') {
              markServiceRunning(current);
              notify(`demo:service-ready:${targetId}`);
            }
          }, 550);
        }
      }
      notify('demo:service-start-all');
      return { ok: true, view: getProjectView(id) };
    }

    if (action === 'stop_all') {
      for (const service of state.services) {
        service.status = 'stopped';
        service.activePort = null;
        service.activeUrl = null;
        service.driftedFromPort = null;
        service.external = false;
        service.externalPid = null;
        service.conflictKind = null;
        service.conflictOwner = null;
        service.errorSummary = null;
      }
      notify('demo:service-stop-all');
      return { ok: true, view: getProjectView(id) };
    }

    const service = findService(state, itemId);
    if (!service) {
      return { ok: false, error: '未找到服务项', view: getProjectView(id) };
    }

    if (action === 'stop') {
      service.status = 'stopped';
      service.activePort = null;
      service.activeUrl = null;
      service.driftedFromPort = null;
      service.external = false;
      service.externalPid = null;
      service.conflictKind = null;
      service.conflictOwner = null;
      service.errorSummary = null;
      notify(`demo:service-stop:${itemId}`);
      return { ok: true, view: getProjectView(id) };
    }

    if (action === 'start' || action === 'restart' || action === 'release_and_start') {
      service.status = 'starting';
      service.conflictKind = null;
      service.conflictOwner = null;
      service.external = false;
      service.externalPid = null;
      service.errorSummary = null;
      notify(`demo:service-starting:${itemId}`);
      schedule(() => {
        const current = findService(getState(id), itemId);
        if (current && current.status === 'starting') {
          const driftedPort = id === 'daily' && itemId === 'web' ? 5174 : null;
          markServiceRunning(current, driftedPort);
          notify(`demo:service-ready:${itemId}`);
        }
      }, 650);
      return { ok: true, view: getProjectView(id) };
    }

    return { ok: false, error: `不支持的操作: ${action}`, view: getProjectView(id) };
  }

  function performDeliveryAction({ itemId, action, postActionId, scenarioId } = {}) {
    const id = normalizeScenarioId(scenarioId ?? activeScenario);
    activeScenario = id;
    const state = getState(id);
    const delivery = findDelivery(state, itemId);
    if (!delivery) {
      return { ok: false, error: '未找到交付项', view: getProjectView(id) };
    }

    if (action === 'build') {
      delivery.status = 'building';
      delivery.errorSummary = null;
      notify(`demo:delivery-building:${itemId}`);
      schedule(() => {
        const current = findDelivery(getState(id), itemId);
        if (!current || current.status !== 'building') {
          return;
        }
        const isSite = current.id === 'site';
        const isApp = current.id === 'app';
        current.status = 'delivered';
        current.durationMs = isSite ? 4100 : 12800;
        current.durationText = isSite ? '4.1s' : '12.8s';
        current.finishedAt = new Date().toISOString();
        current.errorSummary = null;
        current.artifact = isSite
          ? {
              name: 'dist',
              path: `${state.workspacePath}/dist`,
              relativePath: 'dist',
              sizeBytes: 3355443,
              sizeFormatted: '3.2 MB',
              mtimeMs: Date.now(),
              isAppBundle: false,
            }
          : isApp
            ? {
                name: 'StudioApp.app',
                path: `${state.workspacePath}/build/Release/StudioApp.app`,
                relativePath: 'build/Release/StudioApp.app',
                sizeBytes: 25794969,
                sizeFormatted: '24.6 MB',
                mtimeMs: Date.now(),
                isAppBundle: true,
              }
            : {
                name: 'AGY-Runner-0.1.0.dmg',
                path: `${state.workspacePath}/dist/AGY-Runner-0.1.0.dmg`,
                relativePath: 'dist/AGY-Runner-0.1.0.dmg',
                sizeBytes: 40265318,
                sizeFormatted: '38.4 MB',
                mtimeMs: Date.now(),
                isAppBundle: false,
              };
        notify(`demo:delivery-ready:${itemId}`);
      }, 900);
      return { ok: true, view: getProjectView(id) };
    }

    if (action === 'reveal_in_finder') {
      return {
        ok: true,
        message: '已定位（演示模式）',
        view: getProjectView(id),
      };
    }

    if (action === 'open_file') {
      return {
        ok: true,
        message: '已打开（演示模式）',
        view: getProjectView(id),
      };
    }

    if (action === 'install_macos_app') {
      return {
        ok: true,
        message: '已安装（演示模式）',
        view: getProjectView(id),
      };
    }

    if (action === 'preview_static') {
      return {
        ok: true,
        previewUrl: 'https://example.com',
        message: '演示预览链接',
        view: getProjectView(id),
      };
    }

    if (action === 'post_action') {
      const matched = (delivery.postActions ?? []).find((item) => item.id === postActionId);
      if (!matched) {
        return { ok: false, error: '未找到后续动作', view: getProjectView(id) };
      }
      if (matched.kind === 'preview_static') {
        return {
          ok: true,
          previewUrl: 'https://example.com',
          message: '演示预览链接',
          view: getProjectView(id),
        };
      }
      return {
        ok: true,
        message: `${matched.label}完成（演示模式）`,
        view: getProjectView(id),
      };
    }

    return { ok: false, error: `不支持的操作: ${action}`, view: getProjectView(id) };
  }

  function performGlobalAction({ action, targetWorkspacePath, serviceId, scenarioId } = {}) {
    const id = normalizeScenarioId(scenarioId ?? activeScenario);
    activeScenario = id;
    const state = getState(id);
    if (action === 'stop_all') {
      state.otherRunning = [];
      notify('demo:global-stop-all');
      return { ok: true, view: getProjectView(id) };
    }
    if (action === 'stop_one') {
      state.otherRunning = state.otherRunning.filter(
        (item) => !(item.workspacePath === targetWorkspacePath && item.serviceId === serviceId),
      );
      notify('demo:global-stop-one');
      return { ok: true, view: getProjectView(id) };
    }
    return { ok: false, error: `不支持的操作: ${action}`, view: getProjectView(id) };
  }

  function simulateRegister(scenarioId) {
    const id = normalizeScenarioId(scenarioId ?? activeScenario);
    activeScenario = id;
    const state = getState(id);
    const freshDaily = createScenarioFixtures().daily;
    state.registered = true;
    state.services = freshDaily.services.map((service) => ({
      ...service,
      status: 'stopped',
      activePort: null,
      activeUrl: null,
      driftedFromPort: null,
    }));
    state.deliveries = freshDaily.deliveries.map((delivery) => ({
      ...delivery,
      status: 'idle',
      durationMs: null,
      durationText: null,
      finishedAt: null,
      artifact: null,
    }));
    notify(`demo:simulate-register:${id}`);
    return getProjectView(id);
  }

  function simulateAiFix({ itemId, kind, scenarioId } = {}) {
    const id = normalizeScenarioId(scenarioId ?? activeScenario);
    activeScenario = id;
    const state = getState(id);

    if (kind === 'delivery') {
      const delivery = findDelivery(state, itemId);
      if (delivery) {
        delivery.status = 'delivered';
        delivery.durationMs = 11400;
        delivery.durationText = '11.4s';
        delivery.finishedAt = new Date().toISOString();
        delivery.errorSummary = null;
        delivery.artifact = {
          name: 'AGY-Runner-0.1.0.dmg',
          path: `${state.workspacePath}/dist/AGY-Runner-0.1.0.dmg`,
          relativePath: 'dist/AGY-Runner-0.1.0.dmg',
          sizeBytes: 40265318,
          sizeFormatted: '38.4 MB',
          mtimeMs: Date.now(),
          isAppBundle: false,
        };
      }
    } else if (itemId) {
      const service = findService(state, itemId);
      if (service) {
        markServiceRunning(service);
      }
    } else {
      for (const service of state.services) {
        if (service.status === 'error' || service.status === 'conflict') {
          markServiceRunning(service);
        }
      }
      for (const delivery of state.deliveries) {
        if (delivery.status === 'error') {
          delivery.status = 'delivered';
          delivery.durationMs = 11400;
          delivery.durationText = '11.4s';
          delivery.finishedAt = new Date().toISOString();
          delivery.errorSummary = null;
          delivery.artifact = {
            name: 'AGY-Runner-0.1.0.dmg',
            path: `${state.workspacePath}/dist/AGY-Runner-0.1.0.dmg`,
            relativePath: 'dist/AGY-Runner-0.1.0.dmg',
            sizeBytes: 40265318,
            sizeFormatted: '38.4 MB',
            mtimeMs: Date.now(),
            isAppBundle: false,
          };
        }
      }
    }

    notify(`demo:simulate-fix:${id}`);
    return getProjectView(id);
  }

  function getTailOutput(itemId) {
    return DEMO_TAIL_LOGS[itemId] ?? 'Exit code 1';
  }

  function buildHandoff({ mode, kind, itemId, scenarioId } = {}) {
    const id = normalizeScenarioId(scenarioId ?? activeScenario);
    const state = getState(id);
    if (mode === 'register') {
      return {
        title: `AI 注册 · ${state.displayName}`,
        prompt: [
          `请分析项目 ${state.workspacePath}，识别常驻服务与打包交付能力。`,
          '调用 MCP 工具 runner_register_project 注册到 AGY Runner（仅注册真实可运行服务与产出交付物的打包命令）。',
          '完成后通知用户即可。',
        ].join('\n'),
      };
    }
    if (mode === 'sync') {
      return {
        title: `AI 同步 · ${state.displayName}`,
        prompt: [
          `请检查项目 ${state.workspacePath} 当前的脚本、端口与打包配置。`,
          '对比已注册项并通过 runner_upsert_item / runner_remove_item 同步 AGY Runner。',
        ].join('\n'),
      };
    }
    const target = kind === 'delivery'
      ? findDelivery(state, itemId)
      : findService(state, itemId);
    const tail = getTailOutput(itemId);
    const label = target?.name ?? itemId ?? '任务';
    return {
      title: `AI 修复 · ${label}`,
      prompt: [
        `AGY Runner 任务失败，请定位根因并完成自愈闭环：`,
        `- 项目: ${state.workspacePath}`,
        `- 类型: ${kind === 'delivery' ? 'delivery' : 'service'}`,
        `- 名称: ${label}`,
        `- 命令: ${target?.command ?? '(unknown)'}`,
        `- 结论: ${target?.errorSummary ?? '运行异常'}`,
        `- 最近输出:`,
        tail,
        '',
        '修复后请调用 runner_upsert_item（如命令或端口有变更）并调用 runner_trigger_item 重跑验证至成功。',
      ].join('\n'),
    };
  }

  return {
    listScenarios,
    getScenarioId,
    selectScenario,
    reset,
    getProjectView,
    performServiceAction,
    performDeliveryAction,
    performGlobalAction,
    simulateRegister,
    simulateAiFix,
    getTailOutput,
    buildHandoff,
    dispose: clearTimers,
  };
}
