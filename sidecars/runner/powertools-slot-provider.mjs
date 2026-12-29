import { spawn } from 'node:child_process';
import fs from 'node:fs';
import path from 'node:path';
import readline from 'node:readline';
import { fileURLToPath } from 'node:url';
import {
  computeMultiRootProjectId,
  isPathEqual,
  normalizeWorkspacePath,
  normalizeWorkspacePaths,
  readJsonFile,
  resolveDaemonInfoPath,
  resolveDataDir,
} from '../../src/core/paths.mjs';
import { createProcessManager } from '../../src/core/process-manager.mjs';
import { createRegistryStore } from '../../src/core/registry-store.mjs';
import { createUiPrefsStore } from '../../src/core/ui-prefs-store.mjs';

function isZhLanguage(lang) {
  return typeof lang !== 'string' || !lang.trim() || lang.trim().toLowerCase().startsWith('zh');
}

function isPlainObject(value) {
  return Boolean(value) && typeof value === 'object' && !Array.isArray(value);
}

function isHttpUrl(url) {
  try {
    const parsed = new URL(url);
    return parsed.protocol === 'http:' || parsed.protocol === 'https:';
  } catch {
    return false;
  }
}

function spawnDetached(bin, args, options = {}) {
  return new Promise((resolve) => {
    try {
      const child = spawn(bin, args, {
        shell: false,
        detached: true,
        stdio: 'ignore',
        ...options,
      });
      child.once('error', (err) => resolve({ ok: false, error: err?.message || `${bin} failed` }));
      child.once('spawn', () => {
        child.unref?.();
        resolve({ ok: true });
      });
    } catch (err) {
      resolve({ ok: false, error: err?.message || `${bin} failed` });
    }
  });
}

function openUrlPlatform(url) {
  if (process.platform === 'darwin') {
    return spawnDetached('open', [url]);
  }
  if (process.platform === 'win32') {
    return spawnDetached('rundll32.exe', ['url.dll,FileProtocolHandler', url], { windowsHide: true });
  }
  return spawnDetached('xdg-open', [url]);
}

function revealPathPlatform(filePath) {
  if (process.platform === 'darwin') {
    return spawnDetached('open', ['-R', filePath]);
  }
  if (process.platform === 'win32') {
    const winPath = path.win32.normalize(filePath);
    return spawnDetached('explorer.exe', [`/select,${winPath}`]);
  }
  return spawnDetached('xdg-open', [path.dirname(filePath)]);
}

function buildOfflineView(project, workspacePath, uiPrefsStore = null) {
  const uiPrefs = uiPrefsStore
    ? uiPrefsStore.getPrefs(workspacePath, project)
    : {
        schemaVersion: 1,
        updatedAt: null,
        collapsedRepos: [],
        hiddenRepos: [],
        hiddenItems: [],
        startupExcludedItems: [],
        ptFilter: null,
      };
  if (!project) {
    return {
      registered: false,
      workspacePath,
      displayName: path.basename(workspacePath || '') || 'project',
      gitBranch: null,
      isWorktree: false,
      inheritedFrom: null,
      inheritedName: null,
      repos: [],
      uiPrefs,
      services: [],
      deliveries: [],
      otherRunning: [],
    };
  }
  return {
    registered: true,
    workspacePath: project.workspacePath || workspacePath,
    displayName: project.displayName || path.basename(project.workspacePath || workspacePath || '') || 'project',
    gitBranch: project.gitBranch ?? null,
    isWorktree: Boolean(project.isWorktree),
    inheritedFrom: project.inheritedFrom ?? null,
    inheritedName: project.inheritedName ?? null,
    repos: Array.isArray(project.repos) ? project.repos : [],
    uiPrefs,
    services: (Array.isArray(project.services) ? project.services : []).map((svc) => ({
      id: svc.id,
      name: svc.name,
      command: svc.command,
      cwd: svc.cwd ?? null,
      protocol: svc.protocol ?? null,
      stopCommand: svc.stopCommand ?? null,
      repo: svc.repo ?? null,
      autoStart: svc.autoStart !== false,
      expectedPort: svc.expectedPort ?? null,
      status: 'stopped',
      activePort: null,
      activeUrl: null,
      driftedFromPort: null,
      external: false,
      externalPid: null,
      conflictKind: null,
      conflictOwner: null,
      errorSummary: null,
    })),
    deliveries: (Array.isArray(project.deliveries) ? project.deliveries : []).map((del) => ({
      id: del.id,
      name: del.name,
      command: del.command,
      cwd: del.cwd ?? null,
      artifactPatterns: Array.isArray(del.artifactPatterns) ? del.artifactPatterns : [],
      repo: del.repo ?? null,
      status: 'idle',
      durationMs: null,
      durationText: null,
      finishedAt: null,
      artifact: null,
      postActions: Array.isArray(del.postActions) ? del.postActions : [],
      errorSummary: null,
    })),
    otherRunning: [],
  };
}

function isItemHidden(item, uiPrefs) {
  if (!uiPrefs) return false;
  const hiddenRepos = new Set(Array.isArray(uiPrefs.hiddenRepos) ? uiPrefs.hiddenRepos : []);
  const hiddenItems = new Set(Array.isArray(uiPrefs.hiddenItems) ? uiPrefs.hiddenItems : []);
  if (item.repo && hiddenRepos.has(item.repo)) return true;
  if (hiddenItems.has(item.id)) return true;
  if (item.repo && hiddenItems.has(`${item.repo}:${item.id}`)) return true;
  return false;
}

function buildRepoNameMap(view) {
  const map = new Map();
  for (const repo of Array.isArray(view?.repos) ? view.repos : []) {
    if (repo?.id) {
      map.set(repo.id, repo.name || repo.id);
    }
  }
  return map;
}

function normalizeWorkspaceCandidate(raw) {
  if (typeof raw !== 'string') return '';
  try {
    return normalizeWorkspacePath(raw);
  } catch {
    return '';
  }
}

function resolveWorkspacePaths(req) {
  return normalizeWorkspacePaths(req?.workspacePaths, req?.workspacePath);
}

function buildOfflineMultiRootView(wsList, registryStore, uiPrefsStore) {
  const pm = createProcessManager({ registryStore, uiPrefsStore });
  return pm.getMultiRootProjectView(wsList);
}

async function callDaemon(op, payload, { dataDir, fetchImpl = fetch, timeoutMs = 4000 }) {
  const daemonInfoPath = resolveDaemonInfoPath(dataDir);
  const info = readJsonFile(daemonInfoPath, null);
  if (
    !info ||
    !Number.isInteger(info.port) ||
    info.port <= 0 ||
    info.port > 65535 ||
    typeof info.token !== 'string' ||
    info.token.length === 0
  ) {
    return { available: false };
  }

  const controller = new AbortController();
  const timer = setTimeout(() => controller.abort(), timeoutMs);
  timer.unref?.();

  try {
    const res = await fetchImpl(`http://127.0.0.1:${info.port}/internal/${op}`, {
      method: 'POST',
      headers: {
        'Content-Type': 'application/json',
        Authorization: `Bearer ${info.token}`,
      },
      body: JSON.stringify(payload ?? {}),
      signal: controller.signal,
    });
    if (res.status === 401 || res.status === 403) {
      return { available: false };
    }
    const text = await res.text();
    let data;
    try {
      data = text ? JSON.parse(text) : null;
    } catch {
      return { available: false };
    }
    if (!isPlainObject(data)) return { available: false };
    if (!res.ok && data.ok !== false) return { available: false };
    return { available: true, data };
  } catch {
    return { available: false };
  } finally {
    clearTimeout(timer);
  }
}

function summarizeBadge(view, isZh) {
  if (!view?.registered) {
    return {
      badge: isZh ? '未注册' : 'Setup',
      badgeTone: 'neutral',
    };
  }
  const services = Array.isArray(view.services) ? view.services : [];
  const deliveries = Array.isArray(view.deliveries) ? view.deliveries : [];
  const errorCount = services.filter((s) => s.status === 'error').length + deliveries.filter((d) => d.status === 'error').length;
  const conflictCount = services.filter((s) => s.status === 'conflict').length;
  const runningCount = services.filter((s) => s.status === 'running').length;

  if (errorCount > 0) {
    return {
      badge: isZh ? `异常 ${errorCount}` : `${errorCount} error`,
      badgeTone: 'critical',
    };
  }
  if (conflictCount > 0) {
    return {
      badge: isZh ? `冲突 ${conflictCount}` : `${conflictCount} conflict`,
      badgeTone: 'warning',
    };
  }
  if (runningCount > 0 && services.length > 0) {
    return {
      badge: `${runningCount}/${services.length}`,
      badgeTone: 'ok',
    };
  }
  if (services.length > 0) {
    return {
      badge: `0/${services.length}`,
      badgeTone: 'neutral',
    };
  }
  return {
    badge: isZh ? '就绪' : 'Ready',
    badgeTone: 'neutral',
  };
}

function buildHeaderActions(isZh, { registered = false, ptFilter = null } = {}) {
  const actions = [];
  if (registered) {
    actions.push(
      {
        id: 'filter:service',
        label: isZh ? '运行' : 'Run',
        ...(ptFilter === 'service' ? { tone: 'active' } : {}),
        tooltip: isZh ? '仅显示运行项（再次点击恢复全部）' : 'Filter services',
      },
      {
        id: 'filter:delivery',
        label: isZh ? '交付' : 'Build',
        ...(ptFilter === 'delivery' ? { tone: 'active' } : {}),
        tooltip: isZh ? '仅显示交付项（再次点击恢复全部）' : 'Filter deliveries',
      },
    );
  }
  actions.push(
    {
      id: 'open-panel',
      label: isZh ? '面板' : 'Panel',
      icon: 'panel',
      tooltip: isZh ? '打开面板' : 'Open Panel',
    },
    {
      id: 'refresh',
      label: '',
      icon: 'refresh',
      tooltip: isZh ? '刷新' : 'Refresh',
    },
  );
  return actions;
}

function buildServiceRow(svc, isZh, { repoPrefix = '' } = {}) {
  const portNum = svc.activePort ?? svc.expectedPort;
  const baseName = svc.name || svc.id;
  let title = portNum ? `${baseName} :${portNum}` : baseName;
  let icon = 'commit';
  let iconTone = 'neutral';
  const actions = [];
  let tooltip = baseName;

  if (svc.status === 'running') {
    icon = 'check';
    iconTone = 'ok';
    if (svc.driftedFromPort && svc.activePort) {
      tooltip = `${baseName} (${svc.driftedFromPort}→${svc.activePort})`;
    } else if (svc.activeUrl) {
      tooltip = svc.activeUrl;
    }
    if (svc.activeUrl) {
      actions.push({
        id: `open-url:${svc.id}`,
        label: isZh ? '预览' : 'Open',
        tone: 'info',
        tooltip: isZh ? `预览 ${svc.activeUrl}` : `Preview ${svc.activeUrl}`,
      });
    }
    actions.push({
      id: `stop:${svc.id}`,
      label: isZh ? '停止' : 'Stop',
      tone: 'error',
      tooltip: isZh ? '停止' : 'Stop',
    });
  } else if (svc.status === 'starting') {
    title = isZh ? `${baseName} 启动中…` : `${baseName} Starting…`;
    icon = 'refresh';
    iconTone = 'info';
    actions.push({
      id: `stop:${svc.id}`,
      label: isZh ? '停止' : 'Stop',
      tone: 'neutral',
      tooltip: isZh ? '停止' : 'Stop',
    });
  } else if (svc.status === 'conflict') {
    title = portNum
      ? (isZh ? `${baseName} :${portNum} 占用` : `${baseName} :${portNum} busy`)
      : (isZh ? `${baseName} 占用` : `${baseName} busy`);
    icon = 'alert';
    iconTone = 'warn';
    if (svc.conflictOwner) {
      tooltip = `${portNum ? `:${portNum} ` : ''}${svc.conflictOwner}`;
    }
    actions.push({
      id: `takeover:${svc.id}`,
      label: isZh ? '接管' : 'Takeover',
      icon: 'alert',
      tone: 'warn',
      tooltip: isZh ? '接管并启动' : 'Takeover and start',
    });
  } else if (svc.status === 'error') {
    const errText = svc.errorSummary || (isZh ? '异常' : 'Error');
    title = `${baseName} ${errText}`;
    icon = 'alert';
    iconTone = 'error';
    tooltip = errText;
    actions.push({
      id: `ai-fix:${svc.id}`,
      label: isZh ? 'AI 修复' : 'AI Fix',
      icon: 'sparkles',
      tone: 'active',
      tooltip: isZh ? 'AI 修复' : 'AI Fix',
    });
    actions.push({
      id: `start:${svc.id}`,
      label: isZh ? '重试' : 'Retry',
      icon: 'refresh',
      tone: 'neutral',
      tooltip: isZh ? '重试' : 'Retry',
    });
  } else {
    actions.push({
      id: `start:${svc.id}`,
      label: isZh ? '启动' : 'Start',
      tone: 'active',
      tooltip: isZh ? '启动' : 'Start',
    });
  }

  return {
    id: svc.id,
    title: repoPrefix ? `${repoPrefix}${title}` : title,
    icon,
    ...(iconTone !== 'neutral' ? { iconTone } : {}),
    titleActionId: 'open-panel',
    tooltip,
    badges: [],
    actions,
  };
}

function buildDeliveryRow(del, isZh, { repoPrefix = '' } = {}) {
  const baseName = del.name || del.id;
  let title = baseName;
  let icon = 'folder';
  let iconTone = 'neutral';
  const actions = [];
  let tooltip = baseName;

  if (del.status === 'building') {
    title = isZh ? `${baseName} 打包中…` : `${baseName} Building…`;
    icon = 'refresh';
    iconTone = 'info';
  } else if (del.status === 'delivered') {
    title = del.artifact?.sizeFormatted ? `${baseName} ${del.artifact.sizeFormatted}` : baseName;
    icon = 'check';
    iconTone = 'ok';
    if (del.artifact?.name) {
      tooltip = del.artifact.name;
    }
    if (del.artifact?.path) {
      actions.push({
        id: `reveal:${del.id}`,
        label: isZh ? '定位' : 'Reveal',
        icon: 'folder',
        tone: 'info',
        tooltip: isZh ? '定位产物' : 'Reveal artifact',
      });
    }
    actions.push({
      id: `build:${del.id}`,
      label: isZh ? '重打' : 'Rebuild',
      icon: 'refresh',
      tone: 'neutral',
      tooltip: isZh ? '重新打包' : 'Rebuild',
    });
  } else if (del.status === 'error') {
    const errText = del.errorSummary || (isZh ? '失败' : 'Failed');
    title = `${baseName} ${errText}`;
    icon = 'alert';
    iconTone = 'error';
    tooltip = errText;
    actions.push({
      id: `ai-fix:${del.id}`,
      label: isZh ? 'AI 修复' : 'AI Fix',
      icon: 'sparkles',
      tone: 'active',
      tooltip: isZh ? 'AI 修复' : 'AI Fix',
    });
    actions.push({
      id: `build:${del.id}`,
      label: isZh ? '重试' : 'Retry',
      icon: 'refresh',
      tone: 'neutral',
      tooltip: isZh ? '重试打包' : 'Retry build',
    });
  } else {
    actions.push({
      id: `build:${del.id}`,
      label: isZh ? '打包' : 'Build',
      tone: 'active',
      tooltip: isZh ? '打包' : 'Build',
    });
  }

  return {
    id: del.id,
    title: repoPrefix ? `${repoPrefix}${title}` : title,
    icon,
    ...(iconTone !== 'neutral' ? { iconTone } : {}),
    titleActionId: 'open-panel',
    tooltip,
    badges: [],
    actions,
  };
}

function parseActionTarget(actionId, fallbackRowId) {
  const colonIdx = actionId.indexOf(':');
  if (colonIdx === -1) {
    return { verb: actionId, itemId: typeof fallbackRowId === 'string' ? fallbackRowId.trim() : '' };
  }
  return {
    verb: actionId.slice(0, colonIdx),
    itemId: actionId.slice(colonIdx + 1).trim() || (typeof fallbackRowId === 'string' ? fallbackRowId.trim() : ''),
  };
}

function findService(view, itemId) {
  return (Array.isArray(view?.services) ? view.services : []).find((s) => s.id === itemId) || null;
}

function findDelivery(view, itemId) {
  return (Array.isArray(view?.deliveries) ? view.deliveries : []).find((d) => d.id === itemId) || null;
}

/**
 * Create the Powertools UI Slots v1 NDJSON handler for AGY Runner.
 */
export function createSlotProviderHandler(deps = {}) {
  const env = deps.env || process.env;
  const fetchImpl = deps.fetchImpl || fetch;
  const openUrlFn = deps.openUrl || openUrlPlatform;
  const revealPathFn = deps.revealPath || revealPathPlatform;

  const resolveDir = (req) => {
    if (deps.dataDir) return deps.dataDir;
    if (typeof req?.dataDir === 'string' && req.dataDir.trim()) return req.dataDir.trim();
    return resolveDataDir(env);
  };

  const getStore = (dataDir) => deps.registryStore || createRegistryStore({ dataDir });
  const getUiPrefsStore = (dataDir) => deps.uiPrefsStore || createUiPrefsStore({ dataDir });
  const getProcessManager = (registryStore, dataDir, uiPrefsStore) => {
    if (typeof deps.processManagerFactory === 'function') {
      return deps.processManagerFactory({ registryStore, dataDir, uiPrefsStore });
    }
    return createProcessManager({ registryStore, dataDir, uiPrefsStore });
  };

  const loadProjectView = async (wsList, dataDir) => {
    const primary = wsList[0] || '';
    if (typeof deps.getProjectView === 'function') {
      return deps.getProjectView(primary, { dataDir, workspacePaths: wsList });
    }
    const daemonRes = await callDaemon(
      'get-project',
      { workspacePath: primary, workspacePaths: wsList },
      { dataDir, fetchImpl, timeoutMs: 3000 },
    );
    if (daemonRes.available && daemonRes.data?.ok !== false && daemonRes.data?.view) {
      return daemonRes.data.view;
    }
    const store = getStore(dataDir);
    const prefs = getUiPrefsStore(dataDir);
    if (wsList.length >= 2) {
      return buildOfflineMultiRootView(wsList, store, prefs);
    }
    const project = store.getProject(primary);
    return buildOfflineView(project, primary, prefs);
  };

  const triggerItem = async (wsList, itemId, action, dataDir) => {
    const primary = wsList[0] || '';
    if (typeof deps.triggerItem === 'function') {
      return deps.triggerItem({ workspacePath: primary, workspacePaths: wsList, itemId, action, dataDir });
    }
    const timeoutMs = action === 'build' ? 120_000 : 40_000;
    const daemonRes = await callDaemon(
      'trigger-item',
      { workspacePath: primary, workspacePaths: wsList, itemId, action },
      { dataDir, fetchImpl, timeoutMs },
    );
    if (daemonRes.available) {
      if (daemonRes.data?.ok === false) {
        return { ok: false, error: daemonRes.data.error || 'Action failed', view: daemonRes.data.view };
      }
      return { ok: true, result: daemonRes.data.result, view: daemonRes.data.view };
    }

    const store = getStore(dataDir);
    const pm = getProcessManager(store, dataDir, getUiPrefsStore(dataDir));
    let targetWs = primary;
    let targetItemId = itemId;
    if (wsList.length >= 2 && typeof pm.resolveMultiRootTarget === 'function') {
      const resolved = pm.resolveMultiRootTarget(wsList, itemId);
      if (resolved) {
        targetWs = resolved.rootPath;
        targetItemId = resolved.rawItemId;
      }
    }
    let result;
    if (action === 'build') {
      result = await pm.runDelivery(targetWs, targetItemId);
      await pm.dispose?.().catch(() => {});
    } else if (action === 'stop') {
      result = await pm.stopService(targetWs, targetItemId);
      await pm.dispose?.().catch(() => {});
    } else if (action === 'release_and_start') {
      result = await pm.startService(targetWs, targetItemId, { forceReleasePort: true });
    } else if (action === 'restart') {
      result = await pm.restartService(targetWs, targetItemId);
    } else {
      result = await pm.startService(targetWs, targetItemId);
    }
    return { ok: result?.ok !== false, result, error: result?.errorSummary || result?.error };
  };

  return async function handleSlotRequest(req = {}) {
    const id = req.id;
    const op = req.op;
    const slot = req.slot || 'overview';
    const isZh = isZhLanguage(req.language);
    const dataDir = resolveDir(req);

    try {
      if (op === 'render') {
        if (slot !== 'overview') {
          return { id, ok: true, hidden: true };
        }
        const wsList = resolveWorkspacePaths(req);
        if (wsList.length === 0) {
          return { id, ok: true, hidden: true };
        }

        const view = await loadProjectView(wsList, dataDir);
        const { badge, badgeTone } = summarizeBadge(view, isZh);
        const uiPrefs = view?.uiPrefs || {};
        const ptFilter = uiPrefs.ptFilter === 'service' || uiPrefs.ptFilter === 'delivery' ? uiPrefs.ptFilter : null;
        const headerActions = buildHeaderActions(isZh, { registered: Boolean(view?.registered), ptFilter });

        if (!view?.registered) {
          const repoCount = Array.isArray(view?.repos) ? view.repos.length : 0;
          const emptyTitle = repoCount > 1
            ? (isZh ? `检测到 ${repoCount} 个仓库未注册` : `${repoCount} repos unregistered`)
            : (isZh ? '暂未注册运行项' : 'No registered items');
          return {
            id,
            ok: true,
            hidden: false,
            title: isZh ? '运行与交付' : 'Runner',
            badge,
            badgeTone,
            defaultOpen: true,
            headerActions,
            rows: [
              {
                id: 'ai-register',
                title: emptyTitle,
                icon: 'sparkles',
                iconTone: 'info',
                titleActionId: 'ai-register',
                tooltip: isZh ? 'AI 注册' : 'AI Register',
                badges: [],
                actions: [
                  {
                    id: 'ai-register',
                    label: isZh ? 'AI 注册' : 'AI Register',
                    icon: 'sparkles',
                    tone: 'active',
                    tooltip: isZh ? 'AI 注册' : 'AI Register',
                  },
                ],
              },
            ],
            emptyText: emptyTitle,
          };
        }

        const repos = Array.isArray(view.repos) ? view.repos : [];
        const isMultiRepo = repos.length > 1;
        const repoNameMap = buildRepoNameMap(view);
        const services = (Array.isArray(view.services) ? view.services : []).filter((svc) => !isItemHidden(svc, uiPrefs));
        const deliveries = (Array.isArray(view.deliveries) ? view.deliveries : []).filter((del) => !isItemHidden(del, uiPrefs));
        const rows = [];
        if (ptFilter !== 'delivery') {
          for (const svc of services) {
            const repoPrefix = isMultiRepo && svc.repo ? `[${repoNameMap.get(svc.repo) || svc.repo}] ` : '';
            rows.push(buildServiceRow(svc, isZh, { repoPrefix }));
          }
        }
        if (ptFilter !== 'service') {
          for (const del of deliveries) {
            const repoPrefix = isMultiRepo && del.repo ? `[${repoNameMap.get(del.repo) || del.repo}] ` : '';
            rows.push(buildDeliveryRow(del, isZh, { repoPrefix }));
          }
        }
        if (isMultiRepo) {
          const hiddenRepoSet = new Set(Array.isArray(uiPrefs.hiddenRepos) ? uiPrefs.hiddenRepos : []);
          const hiddenCount = repos.filter((r) => hiddenRepoSet.has(r.id)).length;
          if (hiddenCount > 0) {
            rows.push({
              id: 'hidden-repos',
              title: isZh ? `+${hiddenCount} 仓已隐藏` : `+${hiddenCount} hidden`,
              icon: 'panel',
              titleActionId: 'open-panel',
              tooltip: isZh ? '点击打开面板管理显示' : 'Open panel to manage hidden repos',
              badges: [],
              actions: [],
            });
          }
          const unregRepos = repos.filter((r) => r.unregistered);
          if (unregRepos.length > 0) {
            const unregNames = unregRepos.map((r) => r.name || r.id).join(', ');
            rows.push({
              id: 'unregistered-repos',
              title: isZh ? `+${unregRepos.length} 仓未注册` : `+${unregRepos.length} unregistered`,
              icon: 'sparkles',
              iconTone: 'info',
              titleActionId: 'ai-register',
              tooltip: unregNames,
              badges: [],
              actions: [
                {
                  id: 'ai-register',
                  label: isZh ? 'AI 注册' : 'AI Register',
                  icon: 'sparkles',
                  tone: 'active',
                  tooltip: isZh ? 'AI 注册全部仓库' : 'AI Register all repos',
                },
              ],
            });
          }
        }

        return {
          id,
          ok: true,
          hidden: false,
          title: isZh ? '运行与交付' : 'Runner',
          badge,
          badgeTone,
          defaultOpen: true,
          headerActions,
          rows,
          emptyText: isZh ? '暂未注册运行项' : 'No registered items',
        };
      }

      if (op === 'action') {
        const actionId = typeof req.actionId === 'string' ? req.actionId.trim() : '';
        const wsList = resolveWorkspacePaths(req);
        const workspacePath = wsList[0] || '';

        if (actionId === 'open-panel') {
          return {
            id,
            ok: true,
            openSidecar: { title: 'AGY Runner', sidecarId: 'runner' },
            refresh: false,
          };
        }

        if (actionId === 'refresh') {
          return {
            id,
            ok: true,
            message: isZh ? '已刷新' : 'Refreshed',
            refresh: true,
          };
        }

        if (actionId === 'filter:service' || actionId === 'filter:delivery') {
          if (wsList.length === 0) {
            return {
              id,
              ok: false,
              error: isZh ? '缺少工作区路径' : 'Missing workspace path',
              refresh: false,
            };
          }
          const target = actionId === 'filter:service' ? 'service' : 'delivery';
          const view = await loadProjectView(wsList, dataDir);
          const currentFilter = view?.uiPrefs?.ptFilter === 'service' || view?.uiPrefs?.ptFilter === 'delivery'
            ? view.uiPrefs.ptFilter
            : null;
          const nextFilter = currentFilter === target ? null : target;
          const patch = { ptFilter: nextFilter };
          const daemonRes = await callDaemon(
            'set-view',
            { workspacePath, workspacePaths: wsList, patch },
            { dataDir, fetchImpl, timeoutMs: 3000 },
          );
          if (daemonRes.available) {
            if (daemonRes.data?.ok === false) {
              return {
                id,
                ok: false,
                error: daemonRes.data.error || (isZh ? '筛选失败' : 'Filter failed'),
                refresh: false,
              };
            }
            return { id, ok: true, refresh: true };
          }
          const store = getStore(dataDir);
          const prefs = getUiPrefsStore(dataDir);
          if (wsList.length >= 2) {
            prefs.updatePrefsByProjectId(computeMultiRootProjectId(wsList), patch, view);
          } else {
            const project = store.getProject(workspacePath);
            prefs.updatePrefs(workspacePath, patch, project);
          }
          return { id, ok: true, refresh: true };
        }

        if (actionId === 'ai-register') {
          if (typeof deps.onAiRegister === 'function') {
            const res = await deps.onAiRegister({
              workspacePath,
              workspacePaths: wsList,
              dataDir,
              isZh,
              conversationId: req.conversationId,
            });
            return {
              id,
              ok: res?.ok !== false,
              message: res?.message || (isZh ? '已发给 AI' : 'Sent to AI'),
              openSidecar: res?.dispatched ? null : { title: 'AGY Runner', sidecarId: 'runner' },
              refresh: true,
            };
          }
          if (wsList.length > 0) {
            const daemonRes = await callDaemon(
              'ai-handoff',
              {
                workspacePath,
                workspacePaths: wsList,
                mode: 'register',
                conversationId: typeof req.conversationId === 'string' ? req.conversationId.trim() : '',
              },
              { dataDir, fetchImpl, timeoutMs: 12_000 },
            );
            if (daemonRes.available && daemonRes.data?.dispatched) {
              return {
                id,
                ok: true,
                message: daemonRes.data.mode === 'new_conversation'
                  ? (isZh ? '已新建 AI 对话' : 'Opened AI chat')
                  : (isZh ? '已发给当前对话' : 'Sent to chat'),
                refresh: true,
              };
            }
          }
          return {
            id,
            ok: true,
            message: isZh ? 'AI 注册' : 'AI Register',
            openSidecar: { title: 'AGY Runner', sidecarId: 'runner' },
            refresh: false,
          };
        }

        if (wsList.length === 0) {
          return {
            id,
            ok: false,
            error: isZh ? '缺少工作区路径' : 'Missing workspace path',
            refresh: false,
          };
        }

        const { verb, itemId } = parseActionTarget(actionId, req.rowId);

        if (verb === 'start' || verb === 'stop' || verb === 'takeover' || verb === 'build') {
          if (!itemId) {
            return {
              id,
              ok: false,
              error: isZh ? '缺少目标项 ID' : 'Missing item id',
              refresh: false,
            };
          }
          const triggerAction = verb === 'takeover' ? 'release_and_start' : verb;
          const res = await triggerItem(wsList, itemId, triggerAction, dataDir);
          const ok = res?.ok !== false;
          const labels = {
            start: isZh ? '启动' : 'Start',
            stop: isZh ? '停止' : 'Stop',
            takeover: isZh ? '接管' : 'Takeover',
            build: isZh ? '打包' : 'Build',
          };
          return {
            id,
            ok,
            message: ok ? labels[verb] : '',
            error: ok ? '' : (res?.error || (isZh ? '操作失败' : 'Operation failed')),
            refresh: true,
          };
        }

        if (verb === 'open-url') {
          const view = await loadProjectView(wsList, dataDir);
          const svc = findService(view, itemId);
          const url = svc?.activeUrl || '';
          if (!url || !isHttpUrl(url)) {
            return {
              id,
              ok: false,
              error: isZh ? '无可用地址' : 'No active URL',
              refresh: false,
            };
          }
          const opened = await openUrlFn(url);
          if (opened?.ok === false) {
            return {
              id,
              ok: false,
              error: opened.error || (isZh ? '打开失败' : 'Open failed'),
              refresh: false,
            };
          }
          return {
            id,
            ok: true,
            message: isZh ? '预览' : 'Preview',
            refresh: false,
          };
        }

        if (verb === 'reveal') {
          const view = await loadProjectView(wsList, dataDir);
          const del = findDelivery(view, itemId);
          const artifactPath = del?.artifact?.path || '';
          if (!artifactPath) {
            return {
              id,
              ok: false,
              error: isZh ? '无交付产物' : 'No artifact',
              refresh: false,
            };
          }
          const revealed = await revealPathFn(artifactPath);
          if (revealed?.ok === false) {
            return {
              id,
              ok: false,
              error: revealed.error || (isZh ? '定位失败' : 'Reveal failed'),
              refresh: false,
            };
          }
          return {
            id,
            ok: true,
            message: isZh ? '定位' : 'Reveal',
            refresh: false,
          };
        }

        if (verb === 'ai-fix') {
          const view = await loadProjectView(wsList, dataDir);
          const isDelivery = Boolean(findDelivery(view, itemId));
          const daemonRes = await callDaemon(
            'ai-handoff',
            {
              workspacePath,
              workspacePaths: wsList,
              mode: 'fix',
              kind: isDelivery ? 'delivery' : 'service',
              itemId,
              conversationId: typeof req.conversationId === 'string' ? req.conversationId.trim() : '',
            },
            { dataDir, fetchImpl, timeoutMs: 12_000 },
          );
          if (daemonRes.available && daemonRes.data?.dispatched) {
            return {
              id,
              ok: true,
              message: daemonRes.data.mode === 'new_conversation'
                ? (isZh ? '已新建 AI 对话' : 'Opened AI chat')
                : (isZh ? '已发给当前对话' : 'Sent to chat'),
              refresh: true,
            };
          }
          return {
            id,
            ok: true,
            message: isZh ? 'AI 修复' : 'AI Fix',
            openSidecar: { title: 'AGY Runner', sidecarId: 'runner' },
            refresh: false,
          };
        }

        return {
          id,
          ok: false,
          error: `Unsupported action: ${actionId}`,
          refresh: false,
        };
      }

      return { id, ok: false, error: `Unsupported op: ${String(op || '')}` };
    } catch (err) {
      return {
        id,
        ok: false,
        error: typeof err?.message === 'string' && err.message.trim() ? err.message.trim() : (isZh ? '操作失败' : 'Operation failed'),
        refresh: op === 'action',
      };
    }
  };
}

function safeRealPath(filePath) {
  try {
    return fs.realpathSync(filePath);
  } catch {
    return path.resolve(filePath);
  }
}

function isDirectInvocation() {
  const entryArg = process.argv[1];
  if (!entryArg) return false;
  return isPathEqual(safeRealPath(entryArg), safeRealPath(fileURLToPath(import.meta.url)));
}

if (isDirectInvocation()) {
  const handler = createSlotProviderHandler();
  const rl = readline.createInterface({ input: process.stdin, crlfDelay: Infinity });
  rl.on('line', async (line) => {
    const trimmed = line.trim();
    if (!trimmed) return;
    let req;
    try {
      req = JSON.parse(trimmed);
    } catch {
      return;
    }
    const response = await handler(req);
    process.stdout.write(`${JSON.stringify(response)}\n`);
  });
}
