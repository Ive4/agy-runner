export const DEMO_SCENARIOS = Object.freeze([
  { id: 'unregistered', label: '未注册' },
  { id: 'daily', label: '日常' },
  { id: 'wild-and-conflict', label: '冲突' },
  { id: 'error-self-heal', label: '自愈' },
  { id: 'worktree-global', label: '工作树' },
  { id: 'multi-repo', label: '多仓库' },
]);

const VALID_SCENARIO_IDS = new Set(DEMO_SCENARIOS.map((item) => item.id));

export const DEFAULT_DEMO_SCENARIO = 'daily';

function clone(value) {
  return JSON.parse(JSON.stringify(value));
}

function dedupeStrings(values) {
  if (!Array.isArray(values)) {
    return [];
  }
  const seen = new Set();
  const out = [];
  for (const val of values) {
    if (typeof val !== 'string') {
      continue;
    }
    const trimmed = val.trim();
    if (!trimmed || seen.has(trimmed)) {
      continue;
    }
    seen.add(trimmed);
    out.push(trimmed);
  }
  return out;
}

function createEmptyUiPrefs(overrides = {}) {
  return {
    schemaVersion: 1,
    updatedAt: new Date().toISOString(),
    collapsedRepos: dedupeStrings(overrides.collapsedRepos),
    hiddenRepos: dedupeStrings(overrides.hiddenRepos),
    hiddenItems: dedupeStrings(overrides.hiddenItems),
    startupExcludedItems: dedupeStrings(overrides.startupExcludedItems),
    ptFilter: overrides.ptFilter === 'service' || overrides.ptFilter === 'delivery'
      ? overrides.ptFilter
      : null,
  };
}

function makeItemKey(repoId, itemId) {
  return repoId ? `${repoId}:${itemId}` : String(itemId || '');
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
      repos: [],
      uiPrefs: createEmptyUiPrefs(),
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
      repos: [],
      uiPrefs: createEmptyUiPrefs(),
      services: [
        {
          id: 'web',
          name: 'Web 前端',
          command: 'pnpm dev',
          cwd: '.',
          expectedPort: 5173,
          protocol: 'http',
          stopCommand: '',
          autoStart: true,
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
          cwd: '.',
          expectedPort: 3000,
          protocol: 'http',
          stopCommand: '',
          autoStart: true,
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
          cwd: '.',
          artifactPatterns: ['dist/*.dmg'],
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
          cwd: '.',
          artifactPatterns: ['dist/**'],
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
      repos: [],
      uiPrefs: createEmptyUiPrefs(),
      services: [
        {
          id: 'web',
          name: 'Web 前端',
          command: 'pnpm dev',
          cwd: '.',
          expectedPort: 5173,
          protocol: 'http',
          stopCommand: '',
          autoStart: true,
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
          cwd: '.',
          expectedPort: 8080,
          protocol: 'http',
          stopCommand: '',
          autoStart: true,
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
          cwd: '.',
          expectedPort: 5174,
          protocol: 'http',
          stopCommand: '',
          autoStart: true,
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
          cwd: '.',
          artifactPatterns: ['build/Release/*.app'],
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
      repos: [],
      uiPrefs: createEmptyUiPrefs(),
      services: [
        {
          id: 'web',
          name: 'Web 前端',
          command: 'pnpm dev --port 5173',
          cwd: '.',
          expectedPort: 5173,
          protocol: 'http',
          stopCommand: '',
          autoStart: true,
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
          cwd: '.',
          expectedPort: 3000,
          protocol: 'http',
          stopCommand: '',
          autoStart: true,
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
          cwd: '.',
          artifactPatterns: ['dist/*.dmg'],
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
      repos: [],
      uiPrefs: createEmptyUiPrefs(),
      services: [
        {
          id: 'web',
          name: 'Web 前端',
          command: 'pnpm dev',
          cwd: '.',
          expectedPort: 5173,
          protocol: 'http',
          stopCommand: '',
          autoStart: true,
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
          cwd: '.',
          artifactPatterns: ['dist/**'],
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
    'multi-repo': {
      registered: true,
      workspacePath: '/Users/demo/acme-platform',
      displayName: 'acme-platform',
      gitBranch: null,
      isWorktree: false,
      inheritedFrom: null,
      inheritedName: null,
      repos: [
        { id: 'web-client', name: 'web-client', path: 'web-client', branch: 'feat/nav-refresh' },
        { id: 'api-gateway', name: 'api-gateway', path: 'api-gateway', branch: 'main' },
        { id: 'desktop-app', name: 'desktop-app', path: 'desktop-app', branch: 'release/0.9' },
        { id: 'admin-portal', name: 'admin-portal', path: 'admin-portal', branch: 'main', defaultHidden: true },
        { id: 'docs-site', name: 'docs-site', path: 'docs-site', branch: 'chore/guides', defaultHidden: true },
      ],
      uiPrefs: createEmptyUiPrefs({
        collapsedRepos: ['desktop-app'],
        hiddenRepos: ['admin-portal', 'docs-site'],
        hiddenItems: [],
        startupExcludedItems: ['web-client:storybook'],
        ptFilter: null,
      }),
      services: [
        {
          id: 'vite-web',
          repo: 'web-client',
          name: 'Web 前端',
          command: 'pnpm dev',
          cwd: 'web-client',
          expectedPort: 5173,
          protocol: 'http',
          stopCommand: '',
          autoStart: true,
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
          id: 'storybook',
          repo: 'web-client',
          name: 'Storybook',
          command: 'pnpm storybook',
          cwd: 'web-client',
          expectedPort: 6006,
          protocol: 'http',
          stopCommand: '',
          autoStart: false,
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
        {
          id: 'gateway',
          repo: 'api-gateway',
          name: 'API 网关',
          command: 'pnpm start:dev',
          cwd: 'api-gateway',
          expectedPort: 3000,
          protocol: 'http',
          stopCommand: '',
          autoStart: true,
          status: 'running',
          activePort: 3000,
          activeUrl: 'http://localhost:3000',
          driftedFromPort: null,
          external: false,
          externalPid: null,
          conflictKind: null,
          conflictOwner: null,
          errorSummary: null,
        },
        {
          id: 'worker',
          repo: 'api-gateway',
          name: 'Worker',
          command: 'pnpm worker:dev',
          cwd: 'api-gateway',
          expectedPort: 3001,
          protocol: 'http',
          stopCommand: '',
          autoStart: true,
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
        {
          id: 'admin-web',
          repo: 'admin-portal',
          name: '管理后台',
          command: 'pnpm dev',
          cwd: 'admin-portal',
          expectedPort: 5180,
          protocol: 'http',
          stopCommand: '',
          autoStart: true,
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
        {
          id: 'docs-dev',
          repo: 'docs-site',
          name: '文档站',
          command: 'pnpm docs:dev',
          cwd: 'docs-site',
          expectedPort: 4321,
          protocol: 'http',
          stopCommand: '',
          autoStart: true,
          status: 'running',
          activePort: 4321,
          activeUrl: 'http://localhost:4321',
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
          id: 'web-dist',
          repo: 'web-client',
          name: '静态站',
          command: 'pnpm build',
          cwd: 'web-client',
          artifactPatterns: ['dist/**'],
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
        {
          id: 'dmg',
          repo: 'desktop-app',
          name: '桌面端 DMG',
          command: 'pnpm build:dmg',
          cwd: 'desktop-app',
          artifactPatterns: ['dist/*.dmg'],
          status: 'delivered',
          durationMs: 14200,
          durationText: '14.2s',
          finishedAt: new Date().toISOString(),
          artifact: {
            name: 'Acme-0.9.0.dmg',
            path: '/Users/demo/acme-platform/desktop-app/dist/Acme-0.9.0.dmg',
            relativePath: 'dist/Acme-0.9.0.dmg',
            sizeBytes: 40265318,
            sizeFormatted: '38.4M',
            mtimeMs: Date.now(),
            isAppBundle: false,
          },
          postActions: [
            { id: 'install-app', label: '安装', kind: 'install_macos_app' },
          ],
          errorSummary: null,
        },
      ],
      otherRunning: [
        {
          workspacePath: '/Users/demo/marketing',
          projectName: 'marketing',
          serviceId: 'web',
          serviceName: 'Astro',
          activePort: 4322,
          activeUrl: 'http://localhost:4322',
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
    const state = fixtures[id];
    if (!Array.isArray(state.repos)) {
      state.repos = [];
    }
    if (!state.uiPrefs) {
      state.uiPrefs = createEmptyUiPrefs();
    }
    return state;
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

  function isExcluded(state, service) {
    const excluded = state.uiPrefs.startupExcludedItems;
    const key = makeItemKey(service.repo, service.id);
    return excluded.includes(key) || excluded.includes(service.id);
  }

  function isItemHidden(state, item) {
    const hidden = state.uiPrefs.hiddenItems;
    const key = makeItemKey(item.repo, item.id);
    return hidden.includes(key) || hidden.includes(item.id);
  }

  function isRepoHidden(state, repoId) {
    if (!repoId) {
      return false;
    }
    return state.uiPrefs.hiddenRepos.includes(repoId);
  }

  function markServiceStopped(service) {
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

  function scheduleServiceReady(id, targetId) {
    schedule(() => {
      const current = findService(getState(id), targetId);
      if (current && current.status === 'starting') {
        const driftedPort = (id === 'daily' && targetId === 'web')
          || (id === 'multi-repo' && targetId === 'vite-web')
          ? 5174
          : null;
        markServiceRunning(current, driftedPort);
        notify(`demo:service-ready:${targetId}`);
      }
    }, 550);
  }

  function setExcludedState(state, key, autoStart) {
    const next = new Set(state.uiPrefs.startupExcludedItems);
    if (autoStart) {
      next.delete(key);
    } else {
      next.add(key);
    }
    state.uiPrefs.startupExcludedItems = [...next];
    for (const svc of state.services) {
      const svcKey = makeItemKey(svc.repo, svc.id);
      if (svcKey === key || svc.id === key) {
        svc.autoStart = Boolean(autoStart);
      }
    }
  }

  function updateUiPrefs({ patch = {}, scenarioId } = {}) {
    const id = normalizeScenarioId(scenarioId ?? activeScenario);
    activeScenario = id;
    const state = getState(id);
    const p = patch && typeof patch === 'object' ? patch : {};
    const repoIds = state.repos.map((r) => r.id);

    if (p.reset) {
      const fresh = createScenarioFixtures()[id];
      state.uiPrefs = clone(fresh.uiPrefs);
      // Sync service autoStart flags back to fresh defaults
      for (const svc of state.services) {
        const svcKey = makeItemKey(svc.repo, svc.id);
        svc.autoStart = !state.uiPrefs.startupExcludedItems.includes(svcKey);
      }
      notify('demo:ui-prefs-reset');
      return getProjectView(id);
    }

    const prefs = state.uiPrefs;

    if (Array.isArray(p.collapsedRepos)) {
      prefs.collapsedRepos = dedupeStrings(p.collapsedRepos);
    }
    if (Array.isArray(p.hiddenRepos)) {
      prefs.hiddenRepos = dedupeStrings(p.hiddenRepos);
    }
    if (Array.isArray(p.hiddenItems)) {
      prefs.hiddenItems = dedupeStrings(p.hiddenItems);
    }
    if (Array.isArray(p.startupExcludedItems)) {
      prefs.startupExcludedItems = dedupeStrings(p.startupExcludedItems);
      for (const svc of state.services) {
        const svcKey = makeItemKey(svc.repo, svc.id);
        svc.autoStart = !prefs.startupExcludedItems.includes(svcKey)
          && !prefs.startupExcludedItems.includes(svc.id);
      }
    }

    if (p.ptFilter === null || p.ptFilter === 'service' || p.ptFilter === 'delivery') {
      prefs.ptFilter = p.ptFilter;
    }

    if (Array.isArray(p.onlyRepos)) {
      const keep = new Set(dedupeStrings(p.onlyRepos));
      prefs.hiddenRepos = repoIds.filter((repoId) => !keep.has(repoId));
      prefs.collapsedRepos = prefs.collapsedRepos.filter((repoId) => !keep.has(repoId));
    }

    if (Array.isArray(p.showRepos)) {
      const show = new Set(dedupeStrings(p.showRepos));
      prefs.hiddenRepos = prefs.hiddenRepos.filter((repoId) => !show.has(repoId));
    }

    if (Array.isArray(p.hideRepos)) {
      prefs.hiddenRepos = dedupeStrings([...prefs.hiddenRepos, ...p.hideRepos]);
    }

    if (Array.isArray(p.collapseRepos)) {
      prefs.collapsedRepos = dedupeStrings([...prefs.collapsedRepos, ...p.collapseRepos]);
    }

    if (Array.isArray(p.expandRepos)) {
      const expand = new Set(dedupeStrings(p.expandRepos));
      prefs.collapsedRepos = prefs.collapsedRepos.filter((repoId) => !expand.has(repoId));
    }

    if (Array.isArray(p.hideItems)) {
      prefs.hiddenItems = dedupeStrings([...prefs.hiddenItems, ...p.hideItems]);
    }

    if (Array.isArray(p.showItems)) {
      const show = new Set(dedupeStrings(p.showItems));
      prefs.hiddenItems = prefs.hiddenItems.filter((itemKey) => !show.has(itemKey));
    }

    if (p.setAutoStart && typeof p.setAutoStart === 'object' && !Array.isArray(p.setAutoStart)) {
      if (typeof p.setAutoStart.key === 'string' && typeof p.setAutoStart.autoStart === 'boolean') {
        setExcludedState(state, p.setAutoStart.key, p.setAutoStart.autoStart);
      } else {
        for (const [key, enabled] of Object.entries(p.setAutoStart)) {
          if (typeof enabled === 'boolean') {
            setExcludedState(state, key, enabled);
          }
        }
      }
    }

    prefs.updatedAt = new Date().toISOString();
    notify('demo:ui-prefs-update');
    return getProjectView(id);
  }

  function updateItem({ kind, item, autoStart, restart = false, scenarioId } = {}) {
    const id = normalizeScenarioId(scenarioId ?? activeScenario);
    activeScenario = id;
    const state = getState(id);
    const normalizedKind = kind === 'delivery' ? 'delivery' : 'service';

    if (!item || typeof item !== 'object' || typeof item.id !== 'string' || !item.id.trim()) {
      return { ok: false, error: '无效的运行项标识', view: getProjectView(id) };
    }

    const nextName = typeof item.name === 'string' ? item.name.trim() : '';
    const nextCommand = typeof item.command === 'string' ? item.command.trim() : '';
    if (!nextName || !nextCommand) {
      return { ok: false, error: '名称和脚本不能为空', view: getProjectView(id) };
    }

    if (normalizedKind === 'service') {
      const target = findService(state, item.id);
      if (!target) {
        return { ok: false, error: '未找到服务项', view: getProjectView(id) };
      }
      target.name = nextName;
      target.command = nextCommand;
      if (item.cwd !== undefined) {
        target.cwd = typeof item.cwd === 'string' && item.cwd.trim() ? item.cwd.trim() : '.';
      }
      if (item.expectedPort !== undefined) {
        const parsed = item.expectedPort === null || item.expectedPort === ''
          ? null
          : Number.parseInt(String(item.expectedPort), 10);
        target.expectedPort = Number.isInteger(parsed) && parsed > 0 && parsed <= 65535 ? parsed : null;
      }
      if (item.protocol !== undefined) {
        target.protocol = item.protocol === 'tcp' ? 'tcp' : 'http';
      }
      if (item.stopCommand !== undefined) {
        target.stopCommand = typeof item.stopCommand === 'string' ? item.stopCommand.trim() : '';
      }
      if (autoStart !== undefined) {
        const key = makeItemKey(target.repo, target.id);
        setExcludedState(state, key, Boolean(autoStart));
        state.uiPrefs.updatedAt = new Date().toISOString();
      }
      if (restart && target.status === 'running') {
        target.status = 'starting';
        target.errorSummary = null;
        notify(`demo:service-restarting:${target.id}`);
        scheduleServiceReady(id, target.id);
      } else {
        notify(`demo:item-update:${target.id}`);
      }
      return { ok: true, view: getProjectView(id) };
    }

    const target = findDelivery(state, item.id);
    if (!target) {
      return { ok: false, error: '未找到交付项', view: getProjectView(id) };
    }
    target.name = nextName;
    target.command = nextCommand;
    if (item.cwd !== undefined) {
      target.cwd = typeof item.cwd === 'string' && item.cwd.trim() ? item.cwd.trim() : '.';
    }
    if (item.artifactPatterns !== undefined) {
      if (Array.isArray(item.artifactPatterns)) {
        target.artifactPatterns = dedupeStrings(item.artifactPatterns);
      } else if (typeof item.artifactPatterns === 'string') {
        target.artifactPatterns = dedupeStrings(item.artifactPatterns.split(','));
      }
    }
    notify(`demo:item-update:${target.id}`);
    return { ok: true, view: getProjectView(id) };
  }

  function performServiceAction({ itemId, action, repoId, repoIds, scenarioId } = {}) {
    const id = normalizeScenarioId(scenarioId ?? activeScenario);
    activeScenario = id;
    const state = getState(id);
    let skippedCount = 0;
    let stoppedCount = 0;
    let startedCount = 0;

    if (action === 'start_all') {
      for (const service of state.services) {
        if (service.status === 'stopped' || service.status === 'error') {
          service.status = 'starting';
          service.errorSummary = null;
          startedCount += 1;
          scheduleServiceReady(id, service.id);
        }
      }
      notify('demo:service-start-all');
      return { ok: true, startedCount, skippedCount, stoppedCount, view: getProjectView(id) };
    }

    if (action === 'stop_all') {
      for (const service of state.services) {
        if (service.status === 'running' || service.status === 'starting') {
          stoppedCount += 1;
        }
        markServiceStopped(service);
      }
      notify('demo:service-stop-all');
      return { ok: true, startedCount, skippedCount, stoppedCount, view: getProjectView(id) };
    }

    if (action === 'start_visible') {
      for (const service of state.services) {
        if (isRepoHidden(state, service.repo) || isItemHidden(state, service)) {
          continue;
        }
        if (service.status !== 'stopped' && service.status !== 'error') {
          continue;
        }
        if (isExcluded(state, service)) {
          skippedCount += 1;
          continue;
        }
        service.status = 'starting';
        service.errorSummary = null;
        startedCount += 1;
        scheduleServiceReady(id, service.id);
      }
      notify('demo:service-start-visible');
      return { ok: true, startedCount, skippedCount, stoppedCount, view: getProjectView(id) };
    }

    if (action === 'stop_visible') {
      for (const service of state.services) {
        if (isRepoHidden(state, service.repo)) {
          continue;
        }
        if (service.status === 'running' || service.status === 'starting') {
          markServiceStopped(service);
          stoppedCount += 1;
        }
      }
      notify('demo:service-stop-visible');
      return { ok: true, startedCount, skippedCount, stoppedCount, view: getProjectView(id) };
    }

    if (action === 'start_repo') {
      const targetRepos = new Set(
        Array.isArray(repoIds) && repoIds.length > 0
          ? dedupeStrings(repoIds)
          : (repoId ? [repoId] : []),
      );
      for (const service of state.services) {
        if (!targetRepos.has(service.repo) || isItemHidden(state, service)) {
          continue;
        }
        if (service.status !== 'stopped' && service.status !== 'error') {
          continue;
        }
        if (isExcluded(state, service)) {
          skippedCount += 1;
          continue;
        }
        service.status = 'starting';
        service.errorSummary = null;
        startedCount += 1;
        scheduleServiceReady(id, service.id);
      }
      notify('demo:service-start-repo');
      return { ok: true, startedCount, skippedCount, stoppedCount, view: getProjectView(id) };
    }

    if (action === 'stop_repo') {
      const targetRepos = new Set(
        Array.isArray(repoIds) && repoIds.length > 0
          ? dedupeStrings(repoIds)
          : (repoId ? [repoId] : []),
      );
      for (const service of state.services) {
        if (!targetRepos.has(service.repo)) {
          continue;
        }
        if (service.status === 'running' || service.status === 'starting') {
          markServiceStopped(service);
          stoppedCount += 1;
        }
      }
      notify('demo:service-stop-repo');
      return { ok: true, startedCount, skippedCount, stoppedCount, view: getProjectView(id) };
    }

    if (action === 'stop_hidden') {
      for (const service of state.services) {
        if (!isRepoHidden(state, service.repo)) {
          continue;
        }
        if (service.status === 'running' || service.status === 'starting') {
          markServiceStopped(service);
          stoppedCount += 1;
        }
      }
      notify('demo:service-stop-hidden');
      return { ok: true, startedCount, skippedCount, stoppedCount, view: getProjectView(id) };
    }

    const service = findService(state, itemId);
    if (!service) {
      return { ok: false, error: '未找到服务项', skippedCount, stoppedCount, view: getProjectView(id) };
    }

    if (action === 'stop') {
      if (service.status === 'running' || service.status === 'starting') {
        stoppedCount = 1;
      }
      markServiceStopped(service);
      notify(`demo:service-stop:${itemId}`);
      return { ok: true, startedCount, skippedCount, stoppedCount, view: getProjectView(id) };
    }

    if (action === 'start' || action === 'restart' || action === 'release_and_start') {
      service.status = 'starting';
      service.conflictKind = null;
      service.conflictOwner = null;
      service.external = false;
      service.externalPid = null;
      service.errorSummary = null;
      startedCount = 1;
      notify(`demo:service-starting:${itemId}`);
      scheduleServiceReady(id, itemId);
      return { ok: true, startedCount, skippedCount, stoppedCount, view: getProjectView(id) };
    }

    return { ok: false, error: `不支持的操作: ${action}`, skippedCount, stoppedCount, view: getProjectView(id) };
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
        const isSite = current.id === 'site' || current.id === 'web-dist';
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
    state.repos = [];
    state.uiPrefs = createEmptyUiPrefs();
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
      const isMulti = state.repos.length > 1;
      return {
        title: `AI 同步 · ${state.displayName}`,
        prompt: isMulti
          ? [
              `请扫描 ${state.workspacePath} 下的子仓库与 .agents/agy-runner.json。`,
              '更新 repos[]、repo 归属与默认 autoStart，并通过 runner_register_project / runner_upsert_item / runner_remove_item 同步到 AGY Runner。',
            ].join('\n')
          : [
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
        target?.repo ? `- 子仓库: ${target.repo}` : null,
        `- 类型: ${kind === 'delivery' ? 'delivery' : 'service'}`,
        `- 名称: ${label}`,
        `- 命令: ${target?.command ?? '(unknown)'}`,
        `- 结论: ${target?.errorSummary ?? '运行异常'}`,
        `- 最近输出:`,
        tail,
        '',
        '修复后请调用 runner_upsert_item（如命令或端口有变更）并调用 runner_trigger_item 重跑验证至成功。',
      ].filter((line) => line !== null).join('\n'),
    };
  }

  return {
    listScenarios,
    getScenarioId,
    selectScenario,
    reset,
    getProjectView,
    updateUiPrefs,
    updateItem,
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
