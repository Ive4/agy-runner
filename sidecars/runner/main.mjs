import { AsyncLocalStorage } from 'node:async_hooks';
import { spawn } from 'node:child_process';
import crypto from 'node:crypto';
import fs from 'node:fs';
import http from 'node:http';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import {
  buildFixPrompt,
  buildRegisterPrompt,
  buildSyncPrompt,
  dispatchAiTask,
} from '../../src/core/ai-handoff.mjs';
import {
  computeMultiRootProjectId,
  discoverChildGitRepos,
  isPathEqual,
  normalizeWorkspacePath,
  normalizeWorkspacePaths,
  resolveDaemonInfoPath,
  resolveDataDir,
  writeJsonAtomic,
} from '../../src/core/paths.mjs';
import { createProcessManager } from '../../src/core/process-manager.mjs';
import { createRegistryStore } from '../../src/core/registry-store.mjs';
import { createStaticPreviewManager } from '../../src/core/static-preview.mjs';
import { createUiPrefsStore, makeItemPrefKey } from '../../src/core/ui-prefs-store.mjs';
import {
  createDemoController,
  DEFAULT_DEMO_SCENARIO,
  normalizeScenarioId,
} from './demo-scenarios.mjs';
import { loadSidecarSdk } from './sdk.mjs';

const INITIAL_CWD = process.cwd();
const RUNNER_DIR = path.dirname(fileURLToPath(import.meta.url));
const PUBLIC_DIR = path.join(RUNNER_DIR, 'public');
const LOGO_SVG_PATH = path.resolve(RUNNER_DIR, '..', '..', 'assets', 'logo.svg');

export const DEFAULT_STANDALONE_PORT = 17920;
export const MAX_API_BODY_BYTES = 1024 * 1024;
export const DEFAULT_POLL_TIMEOUT_MS = 20000;
export const MAX_POLL_TIMEOUT_MS = 20000;
export const MIN_POLL_TIMEOUT_MS = 500;
export const ALLOWED_HOST_PATTERN = /^(127\.0\.0\.1|localhost)(:\d+)?$/;
const APPLICATION_JSON_PATTERN = /^application\/json(?:\s*;|$)/i;

export const STATIC_WHITELIST = Object.freeze({
  '/': { file: 'index.html', contentType: 'text/html; charset=utf-8' },
  '/styles.css': { file: 'styles.css', contentType: 'text/css; charset=utf-8' },
  '/app.js': { file: 'app.js', contentType: 'text/javascript; charset=utf-8' },
  '/logo.svg': { absolutePath: LOGO_SVG_PATH, contentType: 'image/svg+xml' },
});

export const PUBLIC_API_ROUTES = Object.freeze([
  '/api/state',
  '/api/events',
  '/api/service/action',
  '/api/delivery/action',
  '/api/global/action',
  '/api/ui-prefs/update',
  '/api/item/update',
  '/api/ai/handoff',
  '/api/open-external',
  '/api/demo/action',
]);

const SCOPE_SERVICE_ACTION_MAP = Object.freeze({
  start_visible: 'start_visible',
  stop_visible: 'stop_visible',
  start_repo: 'start_repos',
  stop_repo: 'stop_repos',
  stop_hidden: 'stop_hidden',
});

const VALID_SCOPE_ACTIONS = new Set([
  'start_visible',
  'stop_visible',
  'start_repos',
  'stop_repos',
  'restart_repos',
  'stop_all_global',
  'stop_hidden',
]);

const RUNTIME_ONLY_ITEM_FIELDS = Object.freeze([
  'status',
  'activePort',
  'activeUrl',
  'driftedFromPort',
  'external',
  'externalPid',
  'conflictKind',
  'conflictOwner',
  'errorSummary',
  'durationMs',
  'durationText',
  'finishedAt',
  'artifact',
  'artifacts',
  'exitCode',
]);

const PUBLIC_API_ROUTE_SET = new Set(PUBLIC_API_ROUTES);

const SECURITY_JSON_HEADERS = Object.freeze({
  'Content-Type': 'application/json; charset=utf-8',
  'Cache-Control': 'no-store',
  'X-Content-Type-Options': 'nosniff',
});

function writeJsonResponse(res, statusCode, payload, extraHeaders = {}) {
  res.writeHead(statusCode, {
    ...SECURITY_JSON_HEADERS,
    ...extraHeaders,
  });
  res.end(JSON.stringify(payload));
}

function readJsonRequestBody(req, maxBytes = MAX_API_BODY_BYTES) {
  return new Promise((resolve, reject) => {
    const chunks = [];
    let totalBytes = 0;
    let rejectedTooLarge = false;

    req.on('data', (chunk) => {
      totalBytes += chunk.length;
      if (totalBytes > maxBytes) {
        rejectedTooLarge = true;
        chunks.length = 0;
        if (totalBytes > maxBytes * 16) {
          req.destroy();
          const err = new Error(`Request body exceeds ${maxBytes} bytes limit.`);
          err.statusCode = 413;
          reject(err);
        }
        return;
      }
      chunks.push(chunk);
    });

    req.on('end', () => {
      if (rejectedTooLarge) {
        const err = new Error(`Request body exceeds ${maxBytes} bytes limit.`);
        err.statusCode = 413;
        reject(err);
        return;
      }
      const rawText = Buffer.concat(chunks).toString('utf8');
      if (rawText.trim().length === 0) {
        resolve({});
        return;
      }
      try {
        resolve(JSON.parse(rawText));
      } catch {
        const err = new Error('Request body must be valid UTF-8 JSON.');
        err.statusCode = 400;
        reject(err);
      }
    });

    req.on('error', () => {
      const err = new Error('Failed to read request body.');
      err.statusCode = 400;
      reject(err);
    });
  });
}

function readStaticAsset(routePathname, publicDir = PUBLIC_DIR) {
  const meta = STATIC_WHITELIST[routePathname];
  if (!meta) {
    return null;
  }
  const filePath = meta.absolutePath ?? path.join(publicDir, meta.file);
  try {
    const body = fs.readFileSync(filePath, 'utf8');
    return { status: 200, contentType: meta.contentType, body };
  } catch (error) {
    if (error?.code === 'ENOENT') {
      return { status: 404, contentType: 'text/plain; charset=utf-8', body: 'Not found' };
    }
    return { status: 500, contentType: 'text/plain; charset=utf-8', body: 'Internal asset error' };
  }
}

export function parseCliOptions(cliArgs = []) {
  let demo = false;
  let port = null;
  let scenario = null;
  const positional = [];

  for (let i = 0; i < cliArgs.length; i += 1) {
    const arg = cliArgs[i];
    if (arg === '--demo') {
      demo = true;
    } else if (arg === '--port' && i + 1 < cliArgs.length) {
      port = cliArgs[i + 1];
      i += 1;
    } else if (arg.startsWith('--port=')) {
      port = arg.slice('--port='.length);
    } else if (arg === '--scenario' && i + 1 < cliArgs.length) {
      scenario = cliArgs[i + 1];
      i += 1;
    } else if (arg.startsWith('--scenario=')) {
      scenario = arg.slice('--scenario='.length);
    } else if (typeof arg === 'string' && arg.trim().length > 0 && !arg.startsWith('-')) {
      positional.push(arg);
    }
  }

  return { demo, port, scenario, positional };
}

function resolveStandalonePort(rawPort) {
  if (rawPort === undefined || rawPort === null || rawPort === '') {
    return DEFAULT_STANDALONE_PORT;
  }
  const parsed = Number.parseInt(String(rawPort), 10);
  if (!Number.isInteger(parsed) || parsed < 0 || parsed > 65535) {
    return DEFAULT_STANDALONE_PORT;
  }
  return parsed;
}

function resolveDefaultWorkspacePath(positional = []) {
  if (positional.length > 0) {
    const candidate = path.isAbsolute(positional[0])
      ? positional[0]
      : path.resolve(INITIAL_CWD, positional[0]);
    return normalizeWorkspacePath(candidate);
  }
  return null;
}

function buildEmptyProjectView(workspacePath = '') {
  const name = workspacePath ? path.basename(workspacePath) : 'AGY Runner';
  return {
    registered: false,
    workspacePath,
    displayName: name || 'AGY Runner',
    gitBranch: null,
    isWorktree: false,
    inheritedFrom: null,
    inheritedName: null,
    repos: [],
    uiPrefs: {
      schemaVersion: 1,
      updatedAt: null,
      collapsedRepos: [],
      hiddenRepos: [],
      hiddenItems: [],
      startupExcludedItems: [],
      ptFilter: null,
    },
    services: [],
    deliveries: [],
    otherRunning: [],
  };
}

function isPlainObject(value) {
  return Boolean(value) && typeof value === 'object' && !Array.isArray(value);
}

function extractUiPrefsPatch(body) {
  if (isPlainObject(body?.patch)) {
    return body.patch;
  }
  if (!isPlainObject(body)) {
    return {};
  }
  const { workspacePath, demo, scenario, patch, ...rest } = body;
  return rest;
}

function extractRepoIds(body) {
  if (Array.isArray(body?.repoIds)) {
    return body.repoIds
      .filter((entry) => typeof entry === 'string' && entry.trim().length > 0)
      .map((entry) => entry.trim());
  }
  if (typeof body?.repoId === 'string' && body.repoId.trim().length > 0) {
    return [body.repoId.trim()];
  }
  return [];
}

function safeCompareBearer(headerValue, expectedToken) {
  if (typeof headerValue !== 'string' || !headerValue.startsWith('Bearer ')) {
    return false;
  }
  const actual = Buffer.from(headerValue.slice('Bearer '.length).trim(), 'utf8');
  const expected = Buffer.from(expectedToken, 'utf8');
  if (actual.length !== expected.length) {
    return false;
  }
  return crypto.timingSafeEqual(actual, expected);
}

function removeDaemonInfoIfOwned(daemonPath, expectedPid = process.pid) {
  try {
    const raw = fs.readFileSync(daemonPath, 'utf8');
    const parsed = JSON.parse(raw);
    if (Number(parsed?.pid) !== expectedPid) {
      return false;
    }
    fs.rmSync(daemonPath, { force: true });
    return true;
  } catch {
    return false;
  }
}

export function validateExternalUrl(rawUrl) {
  if (typeof rawUrl !== 'string' || rawUrl.trim().length === 0) {
    return { ok: false, error: '无效 URL' };
  }
  let parsed;
  try {
    parsed = new URL(rawUrl.trim());
  } catch {
    return { ok: false, error: 'URL 格式错误' };
  }
  if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') {
    return { ok: false, error: '仅支持 http/https 链接' };
  }
  return { ok: true, href: parsed.href };
}

function openExternalUrl(rawUrl) {
  const checked = validateExternalUrl(rawUrl);
  if (!checked.ok) {
    return Promise.resolve({ ok: false, error: checked.error, statusCode: 400 });
  }
  let bin = 'xdg-open';
  let args = [checked.href];
  let extraOpts = {};
  if (process.platform === 'darwin') {
    bin = 'open';
    args = [checked.href];
  } else if (process.platform === 'win32') {
    bin = 'rundll32.exe';
    args = ['url.dll,FileProtocolHandler', checked.href];
    extraOpts = { windowsHide: true };
  }
  return new Promise((resolve) => {
    try {
      const child = spawn(bin, args, {
        shell: false,
        detached: true,
        stdio: 'ignore',
        ...extraOpts,
      });
      child.once('error', (error) => {
        resolve({ ok: false, error: error.message || '打开失败', statusCode: 500 });
      });
      child.once('spawn', () => {
        child.unref?.();
        resolve({ ok: true, url: checked.href });
      });
    } catch (error) {
      resolve({ ok: false, error: error instanceof Error ? error.message : '打开失败', statusCode: 500 });
    }
  });
}

function buildStandalonePreloadScript() {
  return `// Standalone mode preload stub
(function () {
  if (window.sidecar) return;
})();
`;
}

function createRunnerRuntime(options = {}) {
  const dataDir = options.dataDir ?? resolveDataDir(process.env);
  const daemonPath = resolveDaemonInfoPath(dataDir);
  const defaultDemo = Boolean(options.demo);
  const defaultWorkspacePath = options.defaultWorkspacePath
    ? normalizeWorkspacePath(options.defaultWorkspacePath)
    : null;

  let version = 1;
  const waiters = new Set();

  function bumpVersion() {
    version += 1;
    if (waiters.size === 0) {
      return;
    }
    const snapshot = [...waiters];
    waiters.clear();
    for (const wake of snapshot) {
      wake(true);
    }
  }

  function waitForVersion(since, timeoutMs, signal) {
    const parsedSince = Number.isFinite(Number(since)) ? Number(since) : 0;
    if (version > parsedSince) {
      return Promise.resolve({ changed: true, version });
    }
    const clampedTimeout = Math.max(
      MIN_POLL_TIMEOUT_MS,
      Math.min(MAX_POLL_TIMEOUT_MS, Number(timeoutMs) || DEFAULT_POLL_TIMEOUT_MS),
    );
    return new Promise((resolve) => {
      let settled = false;
      const done = (changed) => {
        if (settled) {
          return;
        }
        settled = true;
        clearTimeout(timer);
        waiters.delete(onChange);
        if (signal) {
          signal.removeEventListener('abort', onAbort);
        }
        resolve({ changed, version });
      };
      const onChange = () => done(true);
      const onAbort = () => done(false);
      const timer = setTimeout(() => done(false), clampedTimeout);
      timer.unref?.();
      waiters.add(onChange);
      if (signal) {
        if (signal.aborted) {
          done(false);
          return;
        }
        signal.addEventListener('abort', onAbort, { once: true });
      }
    });
  }

  const registryStore = options.registryStore ?? createRegistryStore({ dataDir });
  const uiPrefsStore = options.uiPrefsStore ?? createUiPrefsStore({ dataDir });
  const staticPreview = options.staticPreview ?? createStaticPreviewManager();
  const processManager = options.processManager ?? createProcessManager({
    dataDir,
    registryStore,
    uiPrefsStore,
    staticPreview,
    onChange: () => bumpVersion(),
  });
  const demoController = createDemoController({
    initialScenario: options.scenario ?? DEFAULT_DEMO_SCENARIO,
    onChange: () => bumpVersion(),
  });

  const daemonToken = crypto.randomBytes(24).toString('hex');
  let internalServer = null;
  let daemonInfo = null;

  function resolveWs(rawWorkspacePath) {
    if (typeof rawWorkspacePath === 'string' && rawWorkspacePath.trim().length > 0) {
      return normalizeWorkspacePath(rawWorkspacePath.trim());
    }
    return defaultWorkspacePath;
  }

  function resolveWsList(body) {
    const list = normalizeWorkspacePaths(body?.workspacePaths, body?.workspacePath);
    if (list.length > 0) {
      return list;
    }
    return defaultWorkspacePath ? [defaultWorkspacePath] : [];
  }

  async function getProjectViewSafe(wsListOrPath) {
    const list = Array.isArray(wsListOrPath)
      ? normalizeWorkspacePaths(wsListOrPath)
      : (wsListOrPath ? [normalizeWorkspacePath(wsListOrPath)] : []);
    if (list.length === 0) {
      return buildEmptyProjectView('');
    }
    if (list.length >= 2) {
      return processManager.getMultiRootProjectView(list);
    }
    return processManager.getProjectView(list[0]);
  }

  function buildAnnotatedChildGitRepos(rootWs, rootProject) {
    const childGit = discoverChildGitRepos(rootWs);
    if (childGit.length === 0) return [];
    const rootRepoIds = new Set((rootProject?.repos || []).map((r) => r.id));
    return childGit.map((repo) => ({
      ...repo,
      registered: Boolean(
        registryStore.getProject(repo.workspacePath)
        || (rootProject?.configSource === 'workspace' && rootRepoIds.has(repo.id)),
      ),
    }));
  }

  async function runAiHandoff({
    workspacePath,
    workspacePaths,
    targetWorkspacePath,
    mode,
    kind = 'service',
    itemId,
    repoId,
    conversationId,
  }) {
    const wsList = normalizeWorkspacePaths(workspacePaths, workspacePath);
    const primaryWs = wsList[0] || '';
    const focusedTarget = targetWorkspacePath ? normalizeWorkspacePath(targetWorkspacePath) : '';
    const isMultiRoot = !focusedTarget && wsList.length >= 2;

    let prompt;
    let title;

    if (mode === 'register') {
      if (isMultiRoot) {
        const { entries } = processManager.buildMultiRootEntries(wsList);
        const hostProjectName = typeof process.env.ANTIGRAVITY_PROJECT_NAME === 'string'
          ? process.env.ANTIGRAVITY_PROJECT_NAME.trim()
          : '';
        const displayName = hostProjectName || `${entries[0].name} +${entries.length - 1}`;
        prompt = buildRegisterPrompt({
          workspacePath: primaryWs,
          workspacePaths: wsList,
          displayName,
          rootEntries: entries,
        });
        title = `AI 注册 · ${displayName}`;
      } else {
        const targetWs = focusedTarget || primaryWs;
        const project = registryStore.getProject(targetWs);
        const displayName = project?.displayName ?? path.basename(targetWs);
        const discoveredGitRepos = buildAnnotatedChildGitRepos(targetWs, project);
        prompt = buildRegisterPrompt({
          workspacePath: targetWs,
          displayName,
          discoveredGitRepos: discoveredGitRepos.length >= 2 ? discoveredGitRepos : undefined,
        });
        title = `AI 注册 · ${displayName}`;
      }
    } else if (mode === 'sync') {
      if (isMultiRoot) {
        const { entries } = processManager.buildMultiRootEntries(wsList);
        const currentView = await processManager.getMultiRootProjectView(wsList);
        const displayName = currentView.displayName || `${entries[0].name} +${entries.length - 1}`;
        prompt = buildSyncPrompt({
          workspacePath: primaryWs,
          workspacePaths: wsList,
          displayName,
          currentProject: currentView,
          rootEntries: entries,
        });
        title = `AI 同步 · ${displayName}`;
      } else {
        const targetWs = focusedTarget || primaryWs;
        const project = registryStore.getProject(targetWs);
        const displayName = project?.displayName ?? path.basename(targetWs);
        const discoveredGitRepos = buildAnnotatedChildGitRepos(targetWs, project);
        prompt = buildSyncPrompt({
          workspacePath: targetWs,
          displayName,
          currentProject: project,
          discoveredGitRepos: discoveredGitRepos.length >= 2 ? discoveredGitRepos : undefined,
        });
        title = `AI 同步 · ${displayName}`;
      }
    } else if (mode === 'fix') {
      if (isMultiRoot) {
        const target = processManager.resolveMultiRootTarget(wsList, itemId, repoId);
        if (target) {
          const runtimeState = processManager.getRuntimeSnapshot(target.rootPath, target.rawItemId);
          const tailOutput = processManager.getTailOutput(target.rootPath, target.rawItemId);
          prompt = buildFixPrompt({
            workspacePath: target.rootPath,
            kind: target.kind,
            item: target.item,
            runtimeState,
            tailOutput,
          });
          title = `AI 修复 · ${target.item?.name ?? target.rawItemId}`;
        }
      }
      if (!prompt) {
        const targetWs = focusedTarget || primaryWs;
        const project = registryStore.getProject(targetWs);
        const normalizedKind = kind === 'delivery' ? 'delivery' : 'service';
        const list = normalizedKind === 'delivery' ? (project?.deliveries ?? []) : (project?.services ?? []);
        const item = list.find((entry) => entry.id === itemId) ?? { id: itemId, name: itemId };
        const runtimeState = processManager.getRuntimeSnapshot(targetWs, itemId);
        const tailOutput = processManager.getTailOutput(targetWs, itemId);
        prompt = buildFixPrompt({ workspacePath: targetWs, kind: normalizedKind, item, runtimeState, tailOutput });
        title = `AI 修复 · ${item?.name ?? itemId}`;
      }
    } else {
      return { statusCode: 400, body: { ok: false, error: `Unsupported handoff mode: ${mode}` } };
    }

    const hostProjectId = typeof process.env.ANTIGRAVITY_PROJECT_ID === 'string' && process.env.ANTIGRAVITY_PROJECT_ID.trim()
      ? process.env.ANTIGRAVITY_PROJECT_ID.trim()
      : undefined;

    const dispatchedResult = await dispatchAiTask({
      prompt,
      title,
      conversationId,
      projectId: hostProjectId,
      env: process.env,
    });
    return {
      statusCode: 200,
      body: {
        ok: true,
        demo: false,
        handoffMode: mode,
        kind,
        itemId,
        ...dispatchedResult,
      },
    };
  }

  async function handleInternalRoute(pathname, body) {
    switch (pathname) {
      case '/internal/ping':
        return { statusCode: 200, body: { ok: true, pid: process.pid } };

      case '/internal/get-project': {
        const wsList = resolveWsList(body);
        if (wsList.length === 0) {
          return { statusCode: 400, body: { ok: false, error: 'workspacePath is required' } };
        }
        const view = await getProjectViewSafe(wsList);
        return { statusCode: 200, body: { ok: true, view } };
      }

      case '/internal/register-project': {
        const workspacePath = resolveWs(body?.workspacePath);
        if (!workspacePath) {
          return { statusCode: 400, body: { ok: false, error: 'workspacePath is required' } };
        }
        const project = registryStore.registerProject({
          workspacePath,
          displayName: body?.displayName,
          ...(body?.repos !== undefined ? { repos: body.repos } : {}),
          services: body?.services,
          deliveries: body?.deliveries,
        });
        bumpVersion();
        const view = await processManager.getProjectView(workspacePath);
        return { statusCode: 200, body: { ok: true, project, view } };
      }

      case '/internal/upsert-item': {
        const workspacePath = resolveWs(body?.workspacePath);
        if (!workspacePath || !body?.kind || !body?.item) {
          return { statusCode: 400, body: { ok: false, error: 'workspacePath, kind, and item are required' } };
        }
        const project = registryStore.upsertItem({
          workspacePath,
          kind: body.kind,
          item: body.item,
        });
        bumpVersion();
        const view = await processManager.getProjectView(workspacePath);
        return { statusCode: 200, body: { ok: true, project, view } };
      }

      case '/internal/remove-item': {
        const workspacePath = resolveWs(body?.workspacePath);
        if (!workspacePath || !body?.itemId) {
          return { statusCode: 400, body: { ok: false, error: 'workspacePath and itemId are required' } };
        }
        const project = registryStore.removeItem({
          workspacePath,
          itemId: body.itemId,
        });
        bumpVersion();
        const view = await processManager.getProjectView(workspacePath);
        return { statusCode: 200, body: { ok: true, project, view } };
      }

      case '/internal/trigger-item': {
        const wsList = resolveWsList(body);
        const itemId = body?.itemId;
        const action = body?.action;
        if (wsList.length === 0 || !itemId || !action) {
          return { statusCode: 400, body: { ok: false, error: 'workspacePath, itemId, and action are required' } };
        }
        let targetWs = wsList[0];
        let targetItemId = itemId;
        if (wsList.length >= 2) {
          const resolved = processManager.resolveMultiRootTarget(wsList, itemId, body?.repoId);
          if (!resolved) {
            return { statusCode: 404, body: { ok: false, error: `Item not found: ${itemId}` } };
          }
          targetWs = resolved.rootPath;
          targetItemId = resolved.rawItemId;
        }
        let result;
        if (action === 'start') {
          result = await processManager.startService(targetWs, targetItemId);
        } else if (action === 'release_and_start') {
          result = await processManager.startService(targetWs, targetItemId, { forceReleasePort: true });
        } else if (action === 'stop') {
          result = await processManager.stopService(targetWs, targetItemId);
        } else if (action === 'restart') {
          result = await processManager.restartService(targetWs, targetItemId);
        } else if (action === 'build') {
          result = await processManager.runDelivery(targetWs, targetItemId);
        } else {
          return { statusCode: 400, body: { ok: false, error: `Unsupported action: ${action}` } };
        }
        if (result && (result.status === 'error' || result.status === 'conflict') && typeof processManager.getTailLines === 'function') {
          const tailOutput = processManager.getTailLines(targetWs, targetItemId, 30);
          result = { ...result, tailOutput };
        }
        bumpVersion();
        const view = await getProjectViewSafe(wsList);
        return { statusCode: 200, body: { ok: true, result, view } };
      }

      case '/internal/control-scope': {
        const wsList = resolveWsList(body);
        const action = body?.action;
        if (wsList.length === 0 || !action) {
          return { statusCode: 400, body: { ok: false, error: 'workspacePath and action are required' } };
        }
        if (!VALID_SCOPE_ACTIONS.has(action)) {
          return { statusCode: 400, body: { ok: false, error: `Unsupported action: ${action}` } };
        }
        const scopeOpts = {
          action,
          repoIds: extractRepoIds(body),
          respectAutoStart: body?.respectAutoStart === undefined ? true : Boolean(body.respectAutoStart),
          forceReleasePort: Boolean(body?.forceReleasePort),
        };
        const result = wsList.length >= 2
          ? await processManager.controlMultiRootScope(wsList, scopeOpts)
          : await processManager.controlScope(wsList[0], scopeOpts);
        bumpVersion();
        const view = await getProjectViewSafe(wsList);
        return { statusCode: 200, body: { ok: true, result, view } };
      }

      case '/internal/set-view': {
        const wsList = resolveWsList(body);
        if (wsList.length === 0) {
          return { statusCode: 400, body: { ok: false, error: 'workspacePath is required' } };
        }
        const patch = extractUiPrefsPatch(body);
        let uiPrefs;
        if (wsList.length >= 2) {
          const multiView = await processManager.getMultiRootProjectView(wsList);
          uiPrefs = uiPrefsStore.updatePrefsByProjectId(computeMultiRootProjectId(wsList), patch, multiView);
        } else {
          const project = registryStore.getProject(wsList[0]);
          uiPrefs = uiPrefsStore.updatePrefs(wsList[0], patch, project);
        }
        bumpVersion();
        const view = await getProjectViewSafe(wsList);
        return { statusCode: 200, body: { ok: true, uiPrefs, view } };
      }

      case '/internal/list-running': {
        const exclude = body?.excludeWorkspacePath ? normalizeWorkspacePath(body.excludeWorkspacePath) : null;
        const running = processManager.getGlobalRunning(exclude);
        return { statusCode: 200, body: { ok: true, running } };
      }

      case '/internal/ai-handoff': {
        const wsList = resolveWsList(body);
        if (wsList.length === 0) {
          return { statusCode: 400, body: { ok: false, error: 'workspacePath is required' } };
        }
        return runAiHandoff({
          workspacePath: wsList[0],
          workspacePaths: wsList,
          targetWorkspacePath: body?.targetWorkspacePath,
          mode: body?.mode,
          kind: body?.kind,
          itemId: body?.itemId,
          repoId: body?.repoId,
          conversationId: body?.conversationId,
        });
      }

      default:
        return { statusCode: 404, body: { ok: false, error: `Internal route not found: ${pathname}` } };
    }
  }

  async function startInternalServer() {
    if (options.disableInternalServer) {
      return null;
    }
    const server = http.createServer(async (req, res) => {
      if (req.method !== 'POST') {
        writeJsonResponse(res, 405, { ok: false, error: 'Method Not Allowed' }, { Allow: 'POST' });
        return;
      }
      if (!safeCompareBearer(req.headers.authorization, daemonToken)) {
        writeJsonResponse(res, 401, { ok: false, error: 'Unauthorized' });
        return;
      }
      let url;
      try {
        url = new URL(req.url || '/', 'http://127.0.0.1');
      } catch {
        writeJsonResponse(res, 400, { ok: false, error: 'Malformed URL' });
        return;
      }
      let body;
      try {
        body = await readJsonRequestBody(req, MAX_API_BODY_BYTES);
      } catch (err) {
        writeJsonResponse(res, err.statusCode ?? 400, { ok: false, error: err.message });
        return;
      }
      try {
        const result = await handleInternalRoute(url.pathname, body);
        writeJsonResponse(res, result.statusCode, result.body);
      } catch (error) {
        writeJsonResponse(res, 500, {
          ok: false,
          error: error instanceof Error ? error.message : 'Internal server error',
        });
      }
    });

    await new Promise((resolve, reject) => {
      server.once('error', reject);
      server.listen(0, '127.0.0.1', () => {
        server.removeListener('error', reject);
        resolve();
      });
    });

    const address = server.address();
    daemonInfo = {
      port: address.port,
      token: daemonToken,
      pid: process.pid,
      startedAt: new Date().toISOString(),
    };
    writeJsonAtomic(daemonPath, daemonInfo, 0o600);
    internalServer = server;
    return daemonInfo;
  }

  function isDemoRequest(body, context = {}) {
    if (defaultDemo) {
      return true;
    }
    if (body?.demo === true) {
      return true;
    }
    if (context?.queryDemo === true) {
      return true;
    }
    return false;
  }

  async function dispatchPublicApi(pathname, body = {}, context = {}) {
    const demo = isDemoRequest(body, context);
    const requestedScenario = body?.scenario ?? context?.queryScenario ?? undefined;

    try {
      if (pathname === '/api/open-external') {
        const result = await openExternalUrl(body?.url);
        return {
          statusCode: result.statusCode ?? (result.ok ? 200 : 400),
          body: result,
        };
      }

      if (pathname === '/api/demo/action') {
        const action = body?.action;
        if (action === 'select_scenario') {
          const view = demoController.selectScenario(body?.scenario);
          return {
            statusCode: 200,
            body: {
              ok: true,
              version,
              demo: true,
              activeScenario: demoController.getScenarioId(),
              scenarios: demoController.listScenarios(),
              view,
            },
          };
        }
        if (action === 'reset') {
          const view = demoController.reset(body?.scenario);
          return {
            statusCode: 200,
            body: {
              ok: true,
              version,
              demo: true,
              activeScenario: demoController.getScenarioId(),
              scenarios: demoController.listScenarios(),
              view,
            },
          };
        }
        if (action === 'simulate_register') {
          const view = demoController.simulateRegister(body?.scenario);
          return {
            statusCode: 200,
            body: {
              ok: true,
              version,
              demo: true,
              activeScenario: demoController.getScenarioId(),
              scenarios: demoController.listScenarios(),
              view,
            },
          };
        }
        if (action === 'simulate_ai_fix') {
          const view = demoController.simulateAiFix({
            itemId: body?.itemId,
            kind: body?.kind,
            scenarioId: body?.scenario,
          });
          return {
            statusCode: 200,
            body: {
              ok: true,
              version,
              demo: true,
              activeScenario: demoController.getScenarioId(),
              scenarios: demoController.listScenarios(),
              view,
            },
          };
        }
        return { statusCode: 400, body: { ok: false, error: `Unsupported demo action: ${action}` } };
      }

      if (pathname === '/api/state') {
        if (demo) {
          const scenarioId = requestedScenario
            ? normalizeScenarioId(requestedScenario)
            : demoController.getScenarioId();
          return {
            statusCode: 200,
            body: {
              ok: true,
              version,
              demo: true,
              activeScenario: scenarioId,
              scenarios: demoController.listScenarios(),
              view: demoController.getProjectView(scenarioId),
            },
          };
        }
        const wsList = resolveWsList(body);
        const view = await getProjectViewSafe(wsList);
        return {
          statusCode: 200,
          body: { ok: true, version, demo: false, view },
        };
      }

      if (pathname === '/api/events') {
        const waitResult = await waitForVersion(body?.since, body?.timeoutMs, context.signal);
        if (demo) {
          const scenarioId = requestedScenario
            ? normalizeScenarioId(requestedScenario)
            : demoController.getScenarioId();
          return {
            statusCode: 200,
            body: {
              ok: true,
              changed: waitResult.changed,
              version: waitResult.version,
              demo: true,
              activeScenario: scenarioId,
              scenarios: demoController.listScenarios(),
              view: demoController.getProjectView(scenarioId),
            },
          };
        }
        const wsList = resolveWsList(body);
        const view = await getProjectViewSafe(wsList);
        return {
          statusCode: 200,
          body: {
            ok: true,
            changed: waitResult.changed,
            version: waitResult.version,
            demo: false,
            view,
          },
        };
      }

      if (pathname === '/api/service/action') {
        const action = body?.action;
        const itemId = body?.itemId;
        const mappedScopeAction = Object.prototype.hasOwnProperty.call(SCOPE_SERVICE_ACTION_MAP, action)
          ? SCOPE_SERVICE_ACTION_MAP[action]
          : null;
        const repoIds = extractRepoIds(body);
        if (demo) {
          const result = demoController.performServiceAction({
            itemId,
            action,
            repoId: typeof body?.repoId === 'string' ? body.repoId.trim() : undefined,
            repoIds,
            scenarioId: requestedScenario,
          });
          return {
            statusCode: result.ok ? 200 : 400,
            body: {
              ...result,
              ...(mappedScopeAction ? {
                skippedCount: result?.skippedCount ?? 0,
                stoppedCount: result?.stoppedCount ?? 0,
              } : {}),
              version,
              demo: true,
              activeScenario: demoController.getScenarioId(),
              scenarios: demoController.listScenarios(),
            },
          };
        }

        const wsList = resolveWsList(body);
        if (wsList.length === 0) {
          return { statusCode: 400, body: { ok: false, error: 'workspacePath is required' } };
        }
        const isMultiRoot = wsList.length >= 2;
        let result;
        if (mappedScopeAction) {
          const scopeOpts = {
            action: mappedScopeAction,
            repoIds,
            respectAutoStart: body?.respectAutoStart === undefined ? true : Boolean(body.respectAutoStart),
            forceReleasePort: Boolean(body?.forceReleasePort),
          };
          result = isMultiRoot
            ? await processManager.controlMultiRootScope(wsList, scopeOpts)
            : await processManager.controlScope(wsList[0], scopeOpts);
        } else if (action === 'start_all' || action === 'stop_all') {
          result = isMultiRoot
            ? await processManager.controlMultiRootScope(wsList, { action })
            : (action === 'start_all'
              ? await processManager.startAllServices(wsList[0])
              : await processManager.stopAllServices(wsList[0]));
        } else if (action === 'start' || action === 'release_and_start' || action === 'stop' || action === 'restart') {
          let targetWs = wsList[0];
          let targetItemId = itemId;
          if (isMultiRoot) {
            const resolved = processManager.resolveMultiRootTarget(wsList, itemId, body?.repoId);
            if (!resolved) {
              return { statusCode: 404, body: { ok: false, error: `Service not found: ${itemId}` } };
            }
            targetWs = resolved.rootPath;
            targetItemId = resolved.rawItemId;
          }
          if (action === 'start') {
            result = await processManager.startService(targetWs, targetItemId);
          } else if (action === 'release_and_start') {
            result = await processManager.startService(targetWs, targetItemId, { forceReleasePort: true });
          } else if (action === 'stop') {
            result = await processManager.stopService(targetWs, targetItemId);
          } else {
            result = await processManager.restartService(targetWs, targetItemId);
          }
        } else {
          return { statusCode: 400, body: { ok: false, error: `Unsupported action: ${action}` } };
        }
        bumpVersion();
        const view = await getProjectViewSafe(wsList);
        return {
          statusCode: 200,
          body: {
            ok: result?.ok !== false,
            result,
            ...(mappedScopeAction ? {
              skippedCount: result?.skippedCount ?? 0,
              stoppedCount: result?.stoppedCount ?? 0,
            } : {}),
            version,
            demo: false,
            view,
          },
        };
      }

      if (pathname === '/api/ui-prefs/update') {
        const patch = extractUiPrefsPatch(body);
        if (demo) {
          const view = demoController.updateUiPrefs({
            patch,
            scenarioId: requestedScenario,
          });
          return {
            statusCode: 200,
            body: {
              ok: true,
              version,
              demo: true,
              activeScenario: demoController.getScenarioId(),
              scenarios: demoController.listScenarios(),
              uiPrefs: view?.uiPrefs ?? null,
              view,
            },
          };
        }

        const wsList = resolveWsList(body);
        if (wsList.length === 0) {
          return { statusCode: 400, body: { ok: false, error: 'workspacePath is required' } };
        }
        let uiPrefs;
        if (wsList.length >= 2) {
          const multiView = await processManager.getMultiRootProjectView(wsList);
          uiPrefs = uiPrefsStore.updatePrefsByProjectId(computeMultiRootProjectId(wsList), patch, multiView);
        } else {
          const project = registryStore.getProject(wsList[0]);
          uiPrefs = uiPrefsStore.updatePrefs(wsList[0], patch, project);
        }
        bumpVersion();
        const view = await getProjectViewSafe(wsList);
        return {
          statusCode: 200,
          body: { ok: true, version, demo: false, uiPrefs, view },
        };
      }

      if (pathname === '/api/item/update') {
        const kind = body?.kind === 'delivery' ? 'delivery' : (body?.kind === 'service' ? 'service' : '');
        if (!kind) {
          return { statusCode: 400, body: { ok: false, error: 'kind must be service or delivery' } };
        }
        const rawItem = body?.item;
        if (!isPlainObject(rawItem)) {
          return { statusCode: 400, body: { ok: false, error: 'item must be an object' } };
        }
        const itemId = typeof rawItem.id === 'string' ? rawItem.id.trim() : '';
        const itemName = typeof rawItem.name === 'string' ? rawItem.name.trim() : '';
        const itemCommand = typeof rawItem.command === 'string' ? rawItem.command.trim() : '';
        if (!itemId || !itemName || !itemCommand) {
          return { statusCode: 400, body: { ok: false, error: 'item.id, item.name, and item.command must be non-empty strings' } };
        }
        const item = { ...rawItem, id: itemId, name: itemName, command: itemCommand };
        for (const field of RUNTIME_ONLY_ITEM_FIELDS) {
          delete item[field];
        }
        const hasAutoStart = body?.autoStart !== undefined;
        const shouldRestart = body?.restart === true;

        if (demo) {
          const updated = demoController.updateItem({
            kind,
            item,
            autoStart: hasAutoStart ? Boolean(body.autoStart) : undefined,
            restart: shouldRestart,
            scenarioId: requestedScenario,
          });
          const view = updated?.view ?? updated;
          const ok = updated?.ok !== false;
          return {
            statusCode: ok ? 200 : 400,
            body: {
              ok,
              ...(updated?.error ? { error: updated.error } : {}),
              version,
              demo: true,
              activeScenario: demoController.getScenarioId(),
              scenarios: demoController.listScenarios(),
              view,
            },
          };
        }

        const wsList = resolveWsList(body);
        if (wsList.length === 0) {
          return { statusCode: 400, body: { ok: false, error: 'workspacePath is required' } };
        }
        let project;
        if (wsList.length >= 2) {
          const resolved = processManager.resolveMultiRootTarget(wsList, item.id, item.repo);
          if (!resolved) {
            return { statusCode: 404, body: { ok: false, error: `Item not found: ${item.id}` } };
          }
          const childItem = { ...item, id: resolved.rawItemId };
          delete childItem.rawId;
          delete childItem.workspacePath;
          if (resolved.project?.configSource !== 'multi-repo-discovered') {
            delete childItem.repo;
          }
          project = registryStore.upsertItem({ workspacePath: resolved.rootPath, kind, item: childItem });
          if (hasAutoStart) {
            const prefKey = makeItemPrefKey(resolved.repoId, resolved.rawItemId);
            const multiView = await processManager.getMultiRootProjectView(wsList);
            uiPrefsStore.updatePrefsByProjectId(
              computeMultiRootProjectId(wsList),
              { setAutoStart: { [prefKey]: Boolean(body.autoStart) } },
              multiView,
            );
          }
          if (shouldRestart && kind === 'service') {
            const snap = processManager.getRuntimeSnapshot?.(resolved.rootPath, resolved.rawItemId);
            if (snap?.status === 'running' || snap?.status === 'starting') {
              await processManager.restartService(resolved.rootPath, resolved.rawItemId);
            }
          }
        } else {
          const workspacePath = wsList[0];
          project = registryStore.upsertItem({ workspacePath, kind, item });
          if (hasAutoStart) {
            const prefKey = makeItemPrefKey(item.repo, item.id);
            uiPrefsStore.updatePrefs(
              workspacePath,
              { setAutoStart: { [prefKey]: Boolean(body.autoStart) } },
              project,
            );
          }
          if (shouldRestart && kind === 'service') {
            const snap = processManager.getRuntimeSnapshot?.(workspacePath, item.id);
            if (snap?.status === 'running' || snap?.status === 'starting') {
              await processManager.restartService(workspacePath, item.id);
            }
          }
        }
        bumpVersion();
        const view = await getProjectViewSafe(wsList);
        return {
          statusCode: 200,
          body: { ok: true, version, demo: false, project, view },
        };
      }

      if (pathname === '/api/delivery/action') {
        const action = body?.action;
        const itemId = body?.itemId;
        const postActionId = body?.postActionId;
        if (demo) {
          const result = demoController.performDeliveryAction({
            itemId,
            action,
            postActionId,
            scenarioId: requestedScenario,
          });
          return {
            statusCode: result.ok ? 200 : 400,
            body: {
              ...result,
              version,
              demo: true,
              activeScenario: demoController.getScenarioId(),
              scenarios: demoController.listScenarios(),
            },
          };
        }

        const wsList = resolveWsList(body);
        if (wsList.length === 0 || !itemId) {
          return { statusCode: 400, body: { ok: false, error: 'workspacePath and itemId are required' } };
        }
        let targetWs = wsList[0];
        let targetItemId = itemId;
        if (wsList.length >= 2) {
          const resolved = processManager.resolveMultiRootTarget(wsList, itemId, body?.repoId);
          if (!resolved) {
            return { statusCode: 404, body: { ok: false, error: `Delivery not found: ${itemId}` } };
          }
          targetWs = resolved.rootPath;
          targetItemId = resolved.rawItemId;
        }
        let result;
        if (action === 'build') {
          result = await processManager.runDelivery(targetWs, targetItemId);
        } else if (
          action === 'reveal_in_finder'
          || action === 'open_file'
          || action === 'install_macos_app'
          || action === 'preview_static'
          || action === 'post_action'
        ) {
          result = await processManager.runDeliveryAction(targetWs, targetItemId, {
            kind: action,
            postActionId,
          });
        } else {
          return { statusCode: 400, body: { ok: false, error: `Unsupported action: ${action}` } };
        }
        bumpVersion();
        const view = await getProjectViewSafe(wsList);
        return {
          statusCode: 200,
          body: {
            ok: result?.ok !== false,
            result,
            previewUrl: result?.previewUrl,
            message: result?.message,
            error: result?.error,
            version,
            demo: false,
            view,
          },
        };
      }

      if (pathname === '/api/global/action') {
        const action = body?.action;
        if (demo) {
          const result = demoController.performGlobalAction({
            action,
            targetWorkspacePath: body?.targetWorkspacePath,
            serviceId: body?.serviceId,
            scenarioId: requestedScenario,
          });
          return {
            statusCode: result.ok ? 200 : 400,
            body: {
              ...result,
              version,
              demo: true,
              activeScenario: demoController.getScenarioId(),
              scenarios: demoController.listScenarios(),
            },
          };
        }

        const wsList = resolveWsList(body);
        if (action === 'stop_all') {
          await processManager.stopAllGlobal(wsList.length > 0 ? wsList : null);
        } else if (action === 'stop_one') {
          if (!body?.targetWorkspacePath || !body?.serviceId) {
            return { statusCode: 400, body: { ok: false, error: 'targetWorkspacePath and serviceId are required' } };
          }
          await processManager.stopService(
            normalizeWorkspacePath(body.targetWorkspacePath),
            body.serviceId,
          );
        } else {
          return { statusCode: 400, body: { ok: false, error: `Unsupported action: ${action}` } };
        }
        bumpVersion();
        const view = await getProjectViewSafe(wsList);
        return {
          statusCode: 200,
          body: { ok: true, version, demo: false, view },
        };
      }

      if (pathname === '/api/ai/handoff') {
        const mode = body?.mode;
        const kind = body?.kind === 'delivery' ? 'delivery' : 'service';
        const itemId = body?.itemId;
        if (demo) {
          const handoff = demoController.buildHandoff({
            mode,
            kind,
            itemId,
            scenarioId: requestedScenario,
          });
          return {
            statusCode: 200,
            body: {
              ok: true,
              dispatched: false,
              demo: true,
              mode,
              kind,
              itemId,
              title: handoff.title,
              prompt: handoff.prompt,
            },
          };
        }

        const wsList = resolveWsList(body);
        if (wsList.length === 0) {
          return { statusCode: 400, body: { ok: false, error: 'workspacePath is required' } };
        }
        return runAiHandoff({
          workspacePath: wsList[0],
          workspacePaths: wsList,
          targetWorkspacePath: body?.targetWorkspacePath,
          mode,
          kind,
          itemId,
          repoId: body?.repoId,
          conversationId: body?.conversationId,
        });
      }

      return { statusCode: 404, body: { ok: false, error: `API route not found: ${pathname}` } };
    } catch (error) {
      return {
        statusCode: 500,
        body: {
          ok: false,
          error: error instanceof Error ? error.message : 'Internal server error',
        },
      };
    }
  }

  async function close() {
    for (const wake of waiters) {
      wake(false);
    }
    waiters.clear();
    demoController.dispose();
    if (daemonInfo) {
      removeDaemonInfoIfOwned(daemonPath, process.pid);
      daemonInfo = null;
    }
    if (internalServer) {
      const serverToClose = internalServer;
      internalServer = null;
      await new Promise((resolve) => {
        serverToClose.closeAllConnections?.();
        serverToClose.close(() => resolve());
      });
    }
    await processManager.dispose?.();
    await staticPreview.closeAll?.();
  }

  return {
    dataDir,
    daemonPath,
    registryStore,
    uiPrefsStore,
    staticPreview,
    processManager,
    demoController,
    startInternalServer,
    dispatchPublicApi,
    close,
  };
}

/**
 * Start AGY Runner in Antigravity Sidecar mode using the official `sidecar_sdk`.
 *
 * @param {object} [options]
 */
export async function startSidecarServer(options = {}) {
  const sdkLoader = options.loadSdk ?? loadSidecarSdk;
  const { SidecarApp, Response: SdkResponse } = await sdkLoader();
  const publicDir = options.publicDir ?? PUBLIC_DIR;
  const runtime = createRunnerRuntime({
    ...options,
    demo: Boolean(options.demo),
  });
  await runtime.startInternalServer();

  const requestAbortStorage = new AsyncLocalStorage();
  const app = new SidecarApp();

  for (const routePathname of Object.keys(STATIC_WHITELIST)) {
    app.page(routePathname, () => {
      const asset = readStaticAsset(routePathname, publicDir);
      return new SdkResponse(asset.body, {
        status: asset.status,
        contentType: asset.contentType,
        headers: {
          'Cache-Control': 'no-store',
          'X-Content-Type-Options': 'nosniff',
        },
      });
    });
  }

  for (const apiRoute of PUBLIC_API_ROUTES) {
    app.api(apiRoute, async (data) => {
      const signal = requestAbortStorage.getStore();
      const result = await runtime.dispatchPublicApi(apiRoute, data, { signal });
      return new SdkResponse(JSON.stringify(result.body), {
        status: result.statusCode,
        contentType: 'application/json; charset=utf-8',
        headers: {
          'Cache-Control': 'no-store',
          'X-Content-Type-Options': 'nosniff',
        },
      });
    }, 'POST');
  }

  const server = await app.run();
  if (typeof server?.prependListener === 'function') {
    server.prependListener('request', (_req, res) => {
      const abortController = new AbortController();
      const onResClose = () => {
        if (!res.writableEnded) {
          abortController.abort();
        }
      };
      res.once('close', onResClose);
      res.once('finish', () => res.removeListener('close', onResClose));
      requestAbortStorage.enterWith(abortController.signal);
    });
  }

  const close = async () => {
    await runtime.close();
    server?.closeAllConnections?.();
    await app.close();
  };

  return {
    mode: 'sidecar',
    app,
    server,
    runtime,
    close,
  };
}

/**
 * Start AGY Runner in Standalone HTTP mode bound strictly to `127.0.0.1`.
 *
 * @param {object} [options]
 */
export async function startStandaloneServer(options = {}) {
  const port = resolveStandalonePort(options.port ?? process.env.AGY_RUNNER_PORT);
  const publicDir = options.publicDir ?? PUBLIC_DIR;
  const runtime = createRunnerRuntime(options);
  await runtime.startInternalServer();

  const server = http.createServer(async (req, res) => {
    const host = req.headers.host;
    if (typeof host !== 'string' || !ALLOWED_HOST_PATTERN.test(host)) {
      writeJsonResponse(res, 403, { ok: false, error: 'Forbidden Host header.' });
      return;
    }

    let url;
    try {
      url = new URL(req.url || '/', `http://${host}`);
    } catch {
      writeJsonResponse(res, 400, { ok: false, error: 'Malformed request URL.' });
      return;
    }

    if (url.pathname === '/preload.js') {
      if (req.method !== 'GET') {
        writeJsonResponse(res, 405, { ok: false, error: 'Method Not Allowed.' }, { Allow: 'GET' });
        return;
      }
      res.writeHead(200, {
        'Content-Type': 'text/javascript; charset=utf-8',
        'Cache-Control': 'no-store',
        'X-Content-Type-Options': 'nosniff',
      });
      res.end(buildStandalonePreloadScript());
      return;
    }

    if (url.pathname.startsWith('/api/')) {
      if (!PUBLIC_API_ROUTE_SET.has(url.pathname)) {
        writeJsonResponse(res, 404, { ok: false, error: `API route not found: ${url.pathname}` });
        return;
      }
      if (req.method !== 'POST') {
        writeJsonResponse(res, 405, { ok: false, error: 'API endpoints only accept POST.' }, { Allow: 'POST' });
        return;
      }
      const origin = req.headers.origin;
      if (origin !== `http://${host}`) {
        writeJsonResponse(res, 403, { ok: false, error: 'Forbidden cross-origin or missing Origin header.' });
        return;
      }
      const contentType = req.headers['content-type'];
      if (typeof contentType !== 'string' || !APPLICATION_JSON_PATTERN.test(contentType)) {
        writeJsonResponse(res, 400, { ok: false, error: 'Content-Type must start with application/json.' });
        return;
      }

      let parsedBody;
      try {
        parsedBody = await readJsonRequestBody(req, MAX_API_BODY_BYTES);
      } catch (bodyError) {
        writeJsonResponse(res, bodyError.statusCode ?? 400, {
          ok: false,
          error: bodyError.message || 'Invalid request payload.',
        });
        return;
      }

      const abortController = new AbortController();
      const onResClose = () => {
        if (!res.writableEnded) {
          abortController.abort();
        }
      };
      res.once('close', onResClose);

      try {
        let queryDemo = url.searchParams.get('demo') === '1';
        let queryScenario = url.searchParams.get('scenario') || undefined;
        const referer = req.headers.referer;
        if (typeof referer === 'string' && referer.length > 0) {
          try {
            const refUrl = new URL(referer);
            if (refUrl.origin === `http://${host}`) {
              if (!queryDemo && refUrl.searchParams.get('demo') === '1') {
                queryDemo = true;
              }
              if (!queryScenario && refUrl.searchParams.get('scenario')) {
                queryScenario = refUrl.searchParams.get('scenario');
              }
            }
          } catch {
            // ignore invalid referer
          }
        }
        const result = await runtime.dispatchPublicApi(url.pathname, parsedBody, {
          signal: abortController.signal,
          queryDemo,
          queryScenario,
        });
        if (!res.writableEnded) {
          writeJsonResponse(res, result.statusCode, result.body);
        }
      } finally {
        res.removeListener('close', onResClose);
      }
      return;
    }

    if (req.method === 'GET' && Object.prototype.hasOwnProperty.call(STATIC_WHITELIST, url.pathname)) {
      const asset = readStaticAsset(url.pathname, publicDir);
      res.writeHead(asset.status, {
        'Content-Type': asset.contentType,
        'Cache-Control': 'no-store',
        'X-Content-Type-Options': 'nosniff',
      });
      res.end(asset.body);
      return;
    }

    res.writeHead(404, {
      'Content-Type': 'text/plain; charset=utf-8',
      'X-Content-Type-Options': 'nosniff',
    });
    res.end('Not found');
  });

  await new Promise((resolve, reject) => {
    server.once('error', reject);
    server.listen(port, '127.0.0.1', () => {
      server.removeListener('error', reject);
      resolve();
    });
  });

  const boundPort = server.address().port;
  const close = async () => {
    await runtime.close();
    await new Promise((resolve) => {
      server.closeAllConnections?.();
      server.close(() => resolve());
    });
  };

  return {
    mode: 'standalone',
    port: boundPort,
    url: `http://127.0.0.1:${boundPort}`,
    server,
    runtime,
    close,
  };
}

/**
 * Boot AGY Runner automatically selecting Sidecar or Standalone mode.
 *
 * @param {string[]} [cliArgs=process.argv.slice(2)]
 */
export async function bootRunnerServer(cliArgs = process.argv.slice(2)) {
  const opts = parseCliOptions(cliArgs);
  const isSidecar = Boolean(process.env.ANTIGRAVITY_SIDECAR_WEB_PORT);

  // Release plugin directory handle on Windows while preserving INITIAL_CWD for CLI arg resolution.
  if (isSidecar) {
    try {
      process.chdir(os.tmpdir());
    } catch {
      // ignore chdir failure
    }
  }

  const instance = isSidecar
    ? await startSidecarServer({
        demo: opts.demo,
        scenario: opts.scenario,
      })
    : await startStandaloneServer({
        port: opts.port,
        demo: opts.demo,
        scenario: opts.scenario,
        defaultWorkspacePath: resolveDefaultWorkspacePath(opts.positional),
      });

  if (!isSidecar) {
    const suffix = opts.demo ? '/?demo=1' : '';
    console.log(`[agy-runner] Standalone server listening at ${instance.url}${suffix}`);
  }

  let shuttingDown = false;
  const shutdown = async () => {
    if (shuttingDown) {
      return;
    }
    shuttingDown = true;
    try {
      await instance.close();
    } finally {
      process.exit(0);
    }
  };

  process.once('SIGINT', shutdown);
  process.once('SIGTERM', shutdown);
  process.once('exit', () => {
    removeDaemonInfoIfOwned(instance.runtime.daemonPath, process.pid);
  });

  return instance;
}

function isDirectEntryInvocation() {
  const entryArg = process.argv[1];
  if (!entryArg) {
    return false;
  }
  const resolvedEntry = path.resolve(INITIAL_CWD, entryArg);
  const selfPath = fileURLToPath(import.meta.url);
  try {
    return isPathEqual(fs.realpathSync(resolvedEntry), fs.realpathSync(selfPath));
  } catch {
    return isPathEqual(resolvedEntry, selfPath);
  }
}

if (isDirectEntryInvocation()) {
  bootRunnerServer().catch((error) => {
    console.error('[agy-runner] Fatal startup error:', error);
    process.exit(1);
  });
}
