import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { isPathEqual, readJsonFile, resolveDaemonInfoPath, resolveDataDir } from '../src/core/paths.mjs';
import { createProcessManager } from '../src/core/process-manager.mjs';
import { createRegistryStore } from '../src/core/registry-store.mjs';
import { createUiPrefsStore } from '../src/core/ui-prefs-store.mjs';

const DEFAULT_PROTOCOL_VERSION = '2024-11-05';
const SERVER_INFO = {
  name: 'agy-runner',
  version: '0.1.1',
};

const REPO_SCHEMA = {
  type: 'object',
  additionalProperties: true,
  required: ['id', 'name', 'path'],
  properties: {
    id: { type: 'string', description: 'Stable identifier for the repo/subproject (e.g. web-client).' },
    name: { type: 'string', description: 'Short display name.' },
    path: { type: 'string', description: 'Path relative to workspacePath (e.g. apps/web-client or web-client).' },
    defaultHidden: { type: 'boolean', description: 'Optional: hide this repo by default on first open.' },
  },
};

const SERVICE_SCHEMA = {
  type: 'object',
  additionalProperties: true,
  required: ['id', 'name', 'command'],
  properties: {
    id: { type: 'string', description: 'Stable identifier for the service (e.g. web, api).' },
    name: { type: 'string', description: 'Short display name (e.g. Frontend, API).' },
    command: { type: 'string', description: 'Shell command to launch the persistent service.' },
    cwd: { type: 'string', description: 'Working directory relative to workspacePath or absolute.' },
    repo: { type: 'string', description: 'Optional owning repo.id for multi-repo grouping.' },
    autoStart: { type: 'boolean', description: 'Whether this service starts with start_visible/repo start (default true).' },
    stopCommand: { type: 'string', description: 'Optional custom stop command if signals are insufficient.' },
    expectedPort: { type: 'number', description: 'Expected TCP/HTTP port.' },
    protocol: { type: 'string', enum: ['http', 'tcp'], description: 'Readiness probe protocol.' },
    healthPath: { type: 'string', description: 'Optional HTTP readiness probe path (default /).' },
    urlTemplate: { type: 'string', description: 'Optional URL template (default http://localhost:{port}).' },
    env: { type: 'object', additionalProperties: { type: 'string' } },
    dependsOn: { type: 'array', items: { type: 'string' } },
  },
};

const DELIVERY_SCHEMA = {
  type: 'object',
  additionalProperties: true,
  required: ['id', 'name', 'command', 'artifactPatterns'],
  properties: {
    id: { type: 'string', description: 'Stable identifier for the delivery item (e.g. macos-dmg).' },
    name: { type: 'string', description: 'Short display name (e.g. DMG, Web Dist).' },
    command: { type: 'string', description: 'Shell command that builds the deliverable artifact.' },
    cwd: { type: 'string', description: 'Working directory relative to workspacePath or absolute.' },
    repo: { type: 'string', description: 'Optional owning repo.id for multi-repo grouping.' },
    artifactPatterns: {
      type: 'array',
      items: { type: 'string' },
      description: 'Relative or absolute paths/globs verified by fresh mtime after build.',
    },
    env: { type: 'object', additionalProperties: { type: 'string' } },
    notifyOnFinish: { type: 'boolean' },
    postActions: {
      type: 'array',
      items: {
        type: 'object',
        additionalProperties: true,
        required: ['id', 'label', 'kind'],
        properties: {
          id: { type: 'string' },
          label: { type: 'string', description: 'Minimalist button label (e.g. 安装, 预览, 打开).' },
          kind: {
            type: 'string',
            enum: ['install_macos_app', 'preview_static', 'open_file', 'custom_command'],
          },
          target: { type: 'string' },
          command: { type: 'string' },
        },
      },
    },
  },
};

export const MCP_TOOLS = [
  {
    name: 'runner_get_project',
    description: 'Read a project registration (including Git Worktree inheritance) and live runtime view.',
    inputSchema: {
      type: 'object',
      required: ['workspacePath'],
      properties: {
        workspacePath: { type: 'string', description: 'Project root directory or file:// URI.' },
      },
    },
  },
  {
    name: 'runner_register_project',
    description: 'Register or overwrite a project with its persistent services and build deliverables.',
    inputSchema: {
      type: 'object',
      required: ['workspacePath'],
      properties: {
        workspacePath: { type: 'string', description: 'Project root directory or file:// URI.' },
        displayName: { type: 'string', description: 'Human-readable project name.' },
        repos: { type: 'array', items: REPO_SCHEMA, description: 'Optional multi-repo or monorepo logical subproject groups.' },
        services: { type: 'array', items: SERVICE_SCHEMA },
        deliveries: { type: 'array', items: DELIVERY_SCHEMA },
      },
    },
  },
  {
    name: 'runner_upsert_item',
    description: 'Create or update a single service or delivery item in a project registry.',
    inputSchema: {
      type: 'object',
      required: ['workspacePath', 'kind', 'item'],
      properties: {
        workspacePath: { type: 'string', description: 'Project root directory or file:// URI.' },
        kind: { type: 'string', enum: ['service', 'delivery'] },
        item: {
          type: 'object',
          description: 'ServiceSpec (when kind=service) or DeliverySpec (when kind=delivery).',
          additionalProperties: true,
        },
      },
    },
  },
  {
    name: 'runner_remove_item',
    description: 'Remove an obsolete service or delivery item from a project registry.',
    inputSchema: {
      type: 'object',
      required: ['workspacePath', 'itemId'],
      properties: {
        workspacePath: { type: 'string', description: 'Project root directory or file:// URI.' },
        itemId: { type: 'string', description: 'Identifier of the service or delivery to remove.' },
      },
    },
  },
  {
    name: 'runner_trigger_item',
    description: 'Trigger a service or delivery action (start, stop, restart, build, release_and_start).',
    inputSchema: {
      type: 'object',
      required: ['workspacePath', 'itemId', 'action'],
      properties: {
        workspacePath: { type: 'string', description: 'Project root directory or file:// URI.' },
        itemId: { type: 'string', description: 'Identifier of the service or delivery item.' },
        action: {
          type: 'string',
          enum: ['start', 'stop', 'restart', 'build', 'release_and_start'],
        },
      },
    },
  },
  {
    name: 'runner_list_running',
    description: 'List background services currently running across all projects.',
    inputSchema: {
      type: 'object',
      properties: {
        excludeWorkspacePath: { type: 'string', description: 'Optional workspace path to exclude.' },
      },
    },
  },
  {
    name: 'runner_control_scope',
    description: 'Batch-control services by visibility or repo scope (start_visible, stop_visible, start_repos, stop_repos, restart_repos, stop_all_global).',
    inputSchema: {
      type: 'object',
      required: ['workspacePath', 'action'],
      properties: {
        workspacePath: { type: 'string', description: 'Project root directory or file:// URI.' },
        action: {
          type: 'string',
          enum: ['start_visible', 'stop_visible', 'start_repos', 'stop_repos', 'restart_repos', 'stop_all_global'],
        },
        repoIds: {
          type: 'array',
          items: { type: 'string' },
          description: 'Target repo IDs (used for start_repos, stop_repos, restart_repos).',
        },
        respectAutoStart: {
          type: 'boolean',
          description: 'Skip services excluded from auto-start (default true).',
        },
        forceReleasePort: {
          type: 'boolean',
          description: 'Force-release conflicting ports before starting (default false).',
        },
      },
    },
  },
  {
    name: 'runner_set_view',
    description: 'Update local UI view preferences (visible/hidden/collapsed repos, auto-start overrides, or reset) and sync Sidecar + Powertools.',
    inputSchema: {
      type: 'object',
      required: ['workspacePath'],
      properties: {
        workspacePath: { type: 'string', description: 'Project root directory or file:// URI.' },
        onlyRepos: { type: 'array', items: { type: 'string' }, description: 'Show only these repo IDs and hide all others.' },
        showRepos: { type: 'array', items: { type: 'string' }, description: 'Unhide these repo IDs.' },
        hideRepos: { type: 'array', items: { type: 'string' }, description: 'Hide these repo IDs.' },
        collapseRepos: { type: 'array', items: { type: 'string' }, description: 'Collapse these repo IDs.' },
        expandRepos: { type: 'array', items: { type: 'string' }, description: 'Expand these repo IDs.' },
        setAutoStart: {
          type: 'object',
          additionalProperties: { type: 'boolean' },
          description: 'Map of item key (`repoId:itemId` or `itemId`) to boolean auto-start participation.',
        },
        reset: { type: 'boolean', description: 'Reset local UI preferences to project defaults.' },
      },
    },
  },
];

const VALID_TRIGGER_ACTIONS = new Set(['start', 'stop', 'restart', 'build', 'release_and_start']);
const VALID_SCOPE_ACTIONS = new Set([
  'start_visible',
  'stop_visible',
  'start_repos',
  'stop_repos',
  'restart_repos',
  'stop_all_global',
]);
const STOP_ONLY_SCOPE_ACTIONS = new Set(['stop_visible', 'stop_repos', 'stop_all_global']);

function isPlainObject(value) {
  return Boolean(value) && typeof value === 'object' && !Array.isArray(value);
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

/**
 * Call the running Sidecar daemon loopback API described by <dataDir>/daemon.json.
 * Returns { available: false } when the daemon is offline or auth is stale.
 */
export async function callDaemon(op, payload = {}, { dataDir, env = process.env, fetchImpl = fetch, timeoutMs = 4000 } = {}) {
  const resolvedDataDir = dataDir || resolveDataDir(env);
  const daemonInfoPath = resolveDaemonInfoPath(resolvedDataDir);
  const info = readJsonFile(daemonInfoPath, null);
  if (
    !info ||
    !Number.isInteger(info.port) ||
    info.port <= 0 ||
    info.port > 65535 ||
    typeof info.token !== 'string' ||
    info.token.length === 0
  ) {
    return { available: false, reason: 'missing_daemon_info' };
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
      return { available: false, reason: 'unauthorized' };
    }

    const text = await res.text();
    let data;
    try {
      data = text ? JSON.parse(text) : null;
    } catch {
      return { available: false, reason: 'invalid_json' };
    }

    if (!res.ok) {
      if (isPlainObject(data) && data.ok === false) {
        return { available: true, status: res.status, data };
      }
      return { available: false, reason: `http_${res.status}` };
    }

    if (!isPlainObject(data)) {
      return { available: false, reason: 'unexpected_payload' };
    }

    return { available: true, status: res.status, data };
  } catch (err) {
    return { available: false, reason: err?.name === 'AbortError' ? 'timeout' : 'unreachable' };
  } finally {
    clearTimeout(timer);
  }
}

export function encodeMessage(payload, framing = 'ndjson') {
  const json = JSON.stringify(payload);
  if (framing === 'content-length') {
    const byteLen = Buffer.byteLength(json, 'utf8');
    return Buffer.from(`Content-Length: ${byteLen}\r\n\r\n${json}`, 'utf8');
  }
  return Buffer.from(`${json}\n`, 'utf8');
}

function findHeaderTerminator(buf) {
  const crlf = buf.indexOf('\r\n\r\n');
  if (crlf !== -1) return { index: crlf, length: 4 };
  const lf = buf.indexOf('\n\n');
  if (lf !== -1) return { index: lf, length: 2 };
  return null;
}

/**
 * Incremental byte-safe parser supporting BOTH Content-Length framing and NDJSON framing.
 */
export function createFrameParser(onMessage) {
  let buffer = Buffer.alloc(0);

  return function pushChunk(chunk) {
    const incoming = Buffer.isBuffer(chunk) ? chunk : Buffer.from(chunk);
    if (incoming.length === 0) return;
    buffer = buffer.length === 0 ? incoming : Buffer.concat([buffer, incoming]);

    while (buffer.length > 0) {
      // Skip stray blank newlines between frames
      if (buffer[0] === 0x0d || buffer[0] === 0x0a) {
        buffer = buffer.subarray(1);
        continue;
      }

      const preview = buffer.subarray(0, Math.min(buffer.length, 32)).toString('ascii');

      if (/^(content-length|content-type)\s*:/i.test(preview)) {
        const term = findHeaderTerminator(buffer);
        if (!term) break;

        const headerText = buffer.subarray(0, term.index).toString('ascii');
        const match = /^content-length\s*:\s*(\d+)\s*$/im.exec(headerText);
        if (!match) {
          // Malformed header block: skip past terminator so stream can recover.
          buffer = buffer.subarray(term.index + term.length);
          continue;
        }

        const contentLength = Number.parseInt(match[1], 10);
        const bodyStart = term.index + term.length;
        if (buffer.length < bodyStart + contentLength) break;

        const bodyText = buffer.subarray(bodyStart, bodyStart + contentLength).toString('utf8');
        buffer = buffer.subarray(bodyStart + contentLength);
        onMessage(bodyText, 'content-length');
        continue;
      }

      // Hold back short ASCII prefixes that could still turn into "Content-Length:" / "Content-Type:"
      const nlIdx = buffer.indexOf(0x0a);
      if (
        nlIdx === -1 &&
        preview.length < 16 &&
        /^[a-z-]+$/i.test(preview) &&
        ('content-length:'.startsWith(preview.toLowerCase()) || 'content-type:'.startsWith(preview.toLowerCase()))
      ) {
        break;
      }

      if (nlIdx === -1) break;

      const line = buffer.subarray(0, nlIdx).toString('utf8').replace(/\r$/, '').trim();
      buffer = buffer.subarray(nlIdx + 1);
      if (!line) continue;
      onMessage(line, 'ndjson');
    }
  };
}

function makeJsonRpcResult(id, result) {
  return { jsonrpc: '2.0', id, result };
}

function makeJsonRpcError(id, code, message, data) {
  return {
    jsonrpc: '2.0',
    id: id ?? null,
    error: data === undefined ? { code, message } : { code, message, data },
  };
}

function formatToolResult(payload, isError = false) {
  return {
    ...(isError ? { isError: true } : {}),
    content: [{ type: 'text', text: JSON.stringify(payload, null, 2) }],
    structuredContent: payload,
  };
}

function requireString(args, key) {
  const val = typeof args?.[key] === 'string' ? args[key].trim() : '';
  if (!val) throw new Error(`Missing required argument: ${key}`);
  return val;
}

export function createMcpServer(deps = {}) {
  const env = deps.env || process.env;
  const resolveDir = () => deps.dataDir || resolveDataDir(env);
  const fetchImpl = deps.fetchImpl || fetch;
  let cachedRegistryStore = deps.registryStore || null;
  let cachedRegistryDir = deps.registryStore ? resolveDir() : null;
  let cachedUiPrefsStore = deps.uiPrefsStore || null;
  let cachedUiPrefsDir = deps.uiPrefsStore ? resolveDir() : null;

  const getRegistryStore = () => {
    const dir = resolveDir();
    if (!cachedRegistryStore || cachedRegistryDir !== dir) {
      cachedRegistryStore = deps.registryStore || createRegistryStore({ dataDir: dir });
      cachedRegistryDir = dir;
    }
    return cachedRegistryStore;
  };

  const getUiPrefsStore = () => {
    const dir = resolveDir();
    if (!cachedUiPrefsStore || cachedUiPrefsDir !== dir) {
      cachedUiPrefsStore = deps.uiPrefsStore || createUiPrefsStore({ dataDir: dir });
      cachedUiPrefsDir = dir;
    }
    return cachedUiPrefsStore;
  };

  const makeProcessManager = (registryStore, dataDir, uiPrefsStore) => {
    if (typeof deps.processManagerFactory === 'function') {
      return deps.processManagerFactory({ registryStore, dataDir, uiPrefsStore });
    }
    return createProcessManager({ registryStore, dataDir, uiPrefsStore });
  };

  const invokeDaemon = (op, payload, timeoutMs) =>
    callDaemon(op, payload, { dataDir: resolveDir(), env, fetchImpl, timeoutMs });

  async function handleToolCall(name, rawArgs = {}) {
    const args = isPlainObject(rawArgs) ? rawArgs : {};
    const dataDir = resolveDir();
    const store = getRegistryStore();
    const uiPrefsStore = getUiPrefsStore();

    if (name === 'runner_get_project') {
      const workspacePath = requireString(args, 'workspacePath');
      const daemonRes = await invokeDaemon('get-project', { workspacePath }, 4000);
      if (daemonRes.available) {
        if (daemonRes.data.ok === false) {
          return { ok: false, error: daemonRes.data.error || 'Daemon error', daemonOnline: true };
        }
        return { ok: true, view: daemonRes.data.view, daemonOnline: true };
      }
      const project = store.getProject(workspacePath);
      return {
        ok: true,
        view: buildOfflineView(project, workspacePath, uiPrefsStore),
        daemonOnline: false,
      };
    }

    if (name === 'runner_register_project') {
      const workspacePath = requireString(args, 'workspacePath');
      const payload = {
        workspacePath,
        ...(args.displayName !== undefined ? { displayName: args.displayName } : {}),
        ...(args.repos !== undefined ? { repos: args.repos } : {}),
        ...(args.services !== undefined ? { services: args.services } : {}),
        ...(args.deliveries !== undefined ? { deliveries: args.deliveries } : {}),
      };
      const daemonRes = await invokeDaemon('register-project', payload, 5000);
      if (daemonRes.available) {
        if (daemonRes.data.ok === false) {
          return { ok: false, error: daemonRes.data.error || 'Daemon error', daemonOnline: true };
        }
        return {
          ok: true,
          project: daemonRes.data.project,
          view: daemonRes.data.view,
          daemonOnline: true,
        };
      }
      const project = store.registerProject(payload);
      return {
        ok: true,
        project,
        view: buildOfflineView(project, workspacePath, uiPrefsStore),
        daemonOnline: false,
      };
    }

    if (name === 'runner_upsert_item') {
      const workspacePath = requireString(args, 'workspacePath');
      const kind = requireString(args, 'kind');
      if (kind !== 'service' && kind !== 'delivery') {
        throw new Error(`Invalid kind: ${kind}. Expected 'service' or 'delivery'.`);
      }
      if (!isPlainObject(args.item)) {
        throw new Error('Missing required argument: item (must be an object)');
      }
      const payload = { workspacePath, kind, item: args.item };
      const daemonRes = await invokeDaemon('upsert-item', payload, 5000);
      if (daemonRes.available) {
        if (daemonRes.data.ok === false) {
          return { ok: false, error: daemonRes.data.error || 'Daemon error', daemonOnline: true };
        }
        return {
          ok: true,
          project: daemonRes.data.project,
          view: daemonRes.data.view,
          daemonOnline: true,
        };
      }
      const project = store.upsertItem(payload);
      return {
        ok: true,
        project,
        view: buildOfflineView(project, workspacePath, uiPrefsStore),
        daemonOnline: false,
      };
    }

    if (name === 'runner_remove_item') {
      const workspacePath = requireString(args, 'workspacePath');
      const itemId = requireString(args, 'itemId');
      const payload = { workspacePath, itemId };
      const daemonRes = await invokeDaemon('remove-item', payload, 5000);
      if (daemonRes.available) {
        if (daemonRes.data.ok === false) {
          return { ok: false, error: daemonRes.data.error || 'Daemon error', daemonOnline: true };
        }
        return {
          ok: true,
          project: daemonRes.data.project,
          view: daemonRes.data.view,
          daemonOnline: true,
        };
      }
      const project = store.removeItem(payload);
      return {
        ok: true,
        project,
        view: buildOfflineView(project, workspacePath, uiPrefsStore),
        daemonOnline: false,
      };
    }

    if (name === 'runner_trigger_item') {
      const workspacePath = requireString(args, 'workspacePath');
      const itemId = requireString(args, 'itemId');
      const action = requireString(args, 'action');
      if (!VALID_TRIGGER_ACTIONS.has(action)) {
        throw new Error(`Invalid action: ${action}`);
      }
      const timeoutMs = action === 'build' ? 120_000 : 40_000;
      const daemonRes = await invokeDaemon('trigger-item', { workspacePath, itemId, action }, timeoutMs);
      if (daemonRes.available) {
        if (daemonRes.data.ok === false) {
          return {
            ok: false,
            error: daemonRes.data.error || 'Daemon error',
            result: daemonRes.data.result ?? null,
            view: daemonRes.data.view ?? null,
            daemonOnline: true,
          };
        }
        return {
          ok: true,
          result: daemonRes.data.result,
          view: daemonRes.data.view,
          daemonOnline: true,
        };
      }

      const pm = makeProcessManager(store, dataDir, uiPrefsStore);
      let result;
      let view;
      let note;
      try {
        if (action === 'build') {
          result = await pm.runDelivery(workspacePath, itemId);
          view = await pm.getProjectView(workspacePath);
          if (result && (result.status === 'error' || result.status === 'conflict') && typeof pm.getTailLines === 'function') {
            result = { ...result, tailOutput: pm.getTailLines(workspacePath, itemId, 30) };
          }
          await pm.dispose?.();
        } else if (action === 'stop') {
          result = await pm.stopService(workspacePath, itemId);
          view = await pm.getProjectView(workspacePath);
          await pm.dispose?.();
        } else if (action === 'restart') {
          result = await pm.restartService(workspacePath, itemId);
          view = await pm.getProjectView(workspacePath);
          note = 'Sidecar daemon offline; detached service left running without calling dispose().';
        } else if (action === 'release_and_start') {
          result = await pm.startService(workspacePath, itemId, { forceReleasePort: true });
          view = await pm.getProjectView(workspacePath);
          note = 'Sidecar daemon offline; detached service left running without calling dispose().';
        } else {
          result = await pm.startService(workspacePath, itemId);
          view = await pm.getProjectView(workspacePath);
          note = 'Sidecar daemon offline; detached service left running without calling dispose().';
        }
        if (action !== 'build' && result && (result.status === 'error' || result.status === 'conflict') && typeof pm.getTailLines === 'function') {
          result = { ...result, tailOutput: pm.getTailLines(workspacePath, itemId, 30) };
        }
      } catch (err) {
        if (action === 'build' || action === 'stop') {
          await pm.dispose?.().catch(() => {});
        }
        throw err;
      }

      return {
        ok: result?.ok !== false,
        result,
        view,
        daemonOnline: false,
        ...(note ? { note } : {}),
      };
    }

    if (name === 'runner_list_running') {
      const payload = {};
      if (typeof args.excludeWorkspacePath === 'string' && args.excludeWorkspacePath.trim()) {
        payload.excludeWorkspacePath = args.excludeWorkspacePath.trim();
      }
      const daemonRes = await invokeDaemon('list-running', payload, 4000);
      if (daemonRes.available) {
        if (daemonRes.data.ok === false) {
          return { ok: false, error: daemonRes.data.error || 'Daemon error', daemonOnline: true };
        }
        return { ok: true, running: daemonRes.data.running || [], daemonOnline: true };
      }
      return {
        ok: true,
        running: [],
        daemonOnline: false,
        note: 'Sidecar daemon offline; no managed background services are tracked.',
      };
    }

    if (name === 'runner_control_scope') {
      const workspacePath = requireString(args, 'workspacePath');
      const action = requireString(args, 'action');
      if (!VALID_SCOPE_ACTIONS.has(action)) {
        throw new Error(`Invalid action: ${action}`);
      }
      const payload = {
        workspacePath,
        action,
        ...(Array.isArray(args.repoIds) ? { repoIds: args.repoIds } : {}),
        ...(args.respectAutoStart !== undefined ? { respectAutoStart: Boolean(args.respectAutoStart) } : {}),
        ...(args.forceReleasePort !== undefined ? { forceReleasePort: Boolean(args.forceReleasePort) } : {}),
      };
      const daemonRes = await invokeDaemon('control-scope', payload, 60_000);
      if (daemonRes.available) {
        if (daemonRes.data.ok === false) {
          return {
            ok: false,
            error: daemonRes.data.error || 'Daemon error',
            result: daemonRes.data.result ?? null,
            view: daemonRes.data.view ?? null,
            daemonOnline: true,
          };
        }
        return {
          ok: daemonRes.data.result?.ok !== false,
          result: daemonRes.data.result,
          view: daemonRes.data.view,
          daemonOnline: true,
        };
      }

      const pm = makeProcessManager(store, dataDir, uiPrefsStore);
      const isStopOnly = STOP_ONLY_SCOPE_ACTIONS.has(action);
      let result;
      let view;
      let note;
      try {
        result = await pm.controlScope(workspacePath, {
          action,
          repoIds: Array.isArray(args.repoIds) ? args.repoIds : [],
          respectAutoStart: args.respectAutoStart === undefined ? true : Boolean(args.respectAutoStart),
          forceReleasePort: Boolean(args.forceReleasePort),
        });
        view = await pm.getProjectView(workspacePath);
        if (isStopOnly) {
          await pm.dispose?.();
        } else {
          note = 'Sidecar daemon offline; detached services left running without calling dispose().';
        }
      } catch (err) {
        if (isStopOnly) {
          await pm.dispose?.().catch(() => {});
        }
        throw err;
      }

      return {
        ok: result?.ok !== false,
        result,
        view,
        daemonOnline: false,
        ...(note ? { note } : {}),
      };
    }

    if (name === 'runner_set_view') {
      const workspacePath = requireString(args, 'workspacePath');
      const patch = {};
      for (const key of [
        'onlyRepos',
        'showRepos',
        'hideRepos',
        'collapseRepos',
        'expandRepos',
        'setAutoStart',
        'reset',
      ]) {
        if (args[key] !== undefined) {
          patch[key] = args[key];
        }
      }
      const daemonRes = await invokeDaemon('set-view', { workspacePath, patch }, 4000);
      if (daemonRes.available) {
        if (daemonRes.data.ok === false) {
          return {
            ok: false,
            error: daemonRes.data.error || 'Daemon error',
            uiPrefs: daemonRes.data.uiPrefs ?? null,
            view: daemonRes.data.view ?? null,
            daemonOnline: true,
          };
        }
        return {
          ok: true,
          uiPrefs: daemonRes.data.uiPrefs ?? null,
          view: daemonRes.data.view ?? null,
          daemonOnline: true,
        };
      }
      const project = store.getProject(workspacePath);
      const uiPrefs = uiPrefsStore.updatePrefs(workspacePath, patch, project);
      return {
        ok: true,
        uiPrefs,
        view: buildOfflineView(project, workspacePath, uiPrefsStore),
        daemonOnline: false,
      };
    }

    throw new Error(`Unknown tool: ${name}`);
  }

  async function handleMessage(msg) {
    if (!isPlainObject(msg)) {
      return makeJsonRpcError(null, -32600, 'Invalid Request');
    }

    const hasId = Object.prototype.hasOwnProperty.call(msg, 'id') && msg.id !== undefined;
    const id = hasId ? msg.id : undefined;
    const method = msg.method;

    if (typeof method !== 'string' || !method) {
      return hasId ? makeJsonRpcError(id, -32600, 'Invalid Request: missing method') : null;
    }

    // Notifications (no id) require no response.
    if (!hasId) {
      return null;
    }

    if (method === 'initialize') {
      const requestedVersion = typeof msg.params?.protocolVersion === 'string' && msg.params.protocolVersion.trim()
        ? msg.params.protocolVersion.trim()
        : DEFAULT_PROTOCOL_VERSION;
      return makeJsonRpcResult(id, {
        protocolVersion: requestedVersion,
        capabilities: {
          tools: {},
        },
        serverInfo: SERVER_INFO,
      });
    }

    if (method === 'ping') {
      return makeJsonRpcResult(id, {});
    }

    if (method === 'tools/list') {
      return makeJsonRpcResult(id, { tools: MCP_TOOLS });
    }

    if (method === 'tools/call') {
      const toolName = msg.params?.name;
      const toolArgs = msg.params?.arguments;
      if (typeof toolName !== 'string' || !toolName.trim()) {
        return makeJsonRpcError(id, -32602, 'Invalid params: missing tool name');
      }
      try {
        const result = await handleToolCall(toolName.trim(), toolArgs);
        return makeJsonRpcResult(id, formatToolResult(result, result?.ok === false));
      } catch (err) {
        const message = typeof err?.message === 'string' && err.message.trim() ? err.message.trim() : 'Tool execution failed';
        return makeJsonRpcResult(id, formatToolResult({ ok: false, error: message }, true));
      }
    }

    return makeJsonRpcError(id, -32601, `Method not found: ${method}`);
  }

  return {
    tools: MCP_TOOLS,
    handleMessage,
    handleToolCall,
  };
}

export function startStdioServer(deps = {}) {
  const input = deps.input || process.stdin;
  const output = deps.output || process.stdout;
  const server = createMcpServer(deps);
  const pending = new Set();

  const writeResponse = (response, framing) => {
    if (!response) return;
    output.write(encodeMessage(response, framing));
  };

  const onMessage = (rawText, framing) => {
    let parsed;
    try {
      parsed = JSON.parse(rawText);
    } catch {
      writeResponse(makeJsonRpcError(null, -32700, 'Parse error'), framing);
      return;
    }

    const work = Promise.resolve()
      .then(() => server.handleMessage(parsed))
      .then((response) => writeResponse(response, framing))
      .catch((err) => {
        const id = isPlainObject(parsed) && parsed.id !== undefined ? parsed.id : null;
        if (id !== null) {
          writeResponse(
            makeJsonRpcError(id, -32603, typeof err?.message === 'string' ? err.message : 'Internal error'),
            framing,
          );
        }
      })
      .finally(() => {
        pending.delete(work);
      });

    pending.add(work);
  };

  const pushChunk = createFrameParser(onMessage);
  input.on('data', pushChunk);

  return {
    server,
    close: async () => {
      input.off('data', pushChunk);
      await Promise.allSettled([...pending]);
    },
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
  startStdioServer();
}
