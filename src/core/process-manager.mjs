import { execFile, spawn } from 'node:child_process';
import path from 'node:path';
import * as defaultArtifactVerifier from './artifact-verifier.mjs';
import * as defaultEnvLoader from './env-loader.mjs';
import {
  computeMultiRootProjectId,
  computeProjectId,
  isPathEqual,
  normalizeWorkspacePath,
  normalizeWorkspacePaths,
  resolveDataDir,
  resolveGitInfo,
} from './paths.mjs';
import * as defaultPortProbe from './port-probe.mjs';
import { createRegistryStore } from './registry-store.mjs';
import { createStaticPreviewManager } from './static-preview.mjs';
import { createUiPrefsStore, makeItemPrefKey } from './ui-prefs-store.mjs';

const LSOF_TTL_MS = 1500;
const RING_MAX_LINES = 80;
const RING_MAX_BYTES = 16 * 1024;

function createRingBuffer(maxLines = RING_MAX_LINES, maxBytes = RING_MAX_BYTES) {
  let text = '';
  return {
    append(chunk) {
      if (!chunk) return;
      text += String(chunk);
      const lines = text.split(/\r?\n/);
      if (lines.length > maxLines) {
        text = lines.slice(lines.length - maxLines).join('\n');
      }
      const buf = Buffer.from(text, 'utf8');
      if (buf.length > maxBytes) {
        text = buf.subarray(buf.length - maxBytes).toString('utf8');
      }
    },
    read() {
      return text;
    },
    clear() {
      text = '';
    },
  };
}

function formatDuration(ms) {
  if (!Number.isFinite(ms) || ms < 0) return null;
  if (ms < 1000) return `${Math.round(ms)}ms`;
  const totalSec = ms / 1000;
  if (totalSec < 60) return `${totalSec.toFixed(1)}s`;
  const mins = Math.floor(totalSec / 60);
  const secs = Math.round(totalSec % 60);
  return `${mins}m ${secs}s`;
}

function sleep(ms) {
  return new Promise((resolve) => setTimeout(resolve, ms));
}

function formatServiceUrl(service, port) {
  if (!port) return null;
  const tpl = service.urlTemplate || 'http://localhost:{port}';
  return tpl.replaceAll('{port}', String(port));
}

function spawnShellCommand(command, { cwd, env }) {
  if (process.platform === 'win32') {
    return spawn(command, {
      cwd,
      env,
      shell: true,
      windowsHide: true,
      detached: false,
      stdio: ['ignore', 'pipe', 'pipe'],
    });
  }
  return spawn('/bin/sh', ['-c', command], {
    cwd,
    env,
    detached: true,
    stdio: ['ignore', 'pipe', 'pipe'],
  });
}

function execShellCommand(command, { cwd, timeout = 5000 }) {
  return new Promise((resolve) => {
    if (process.platform === 'win32') {
      execFile(
        process.env.ComSpec || 'cmd.exe',
        ['/d', '/s', '/c', command],
        { cwd, timeout, windowsHide: true },
        () => resolve(),
      );
      return;
    }
    execFile('/bin/sh', ['-c', command], { cwd, timeout }, () => resolve());
  });
}

function notifyMacOS(title, message) {
  if (process.platform !== 'darwin') return;
  const safeTitle = String(title || 'AGY Runner').replace(/"/g, '\\"');
  const safeMsg = String(message || '').replace(/"/g, '\\"');
  execFile(
    'osascript',
    ['-e', `display notification "${safeMsg}" with title "${safeTitle}"`],
    { timeout: 3000 },
    () => {},
  );
}

export function createProcessManager({
  dataDir = resolveDataDir(),
  registryStore = createRegistryStore({ dataDir }),
  uiPrefsStore = createUiPrefsStore({ dataDir }),
  envLoader = defaultEnvLoader,
  portProbe = defaultPortProbe,
  artifactVerifier = defaultArtifactVerifier,
  staticPreview = createStaticPreviewManager(),
  onChange = () => {},
  readinessTimeoutMs = 25000,
  pollIntervalMs = 150,
  skipLoginShell = false,
} = {}) {
  const serviceStates = new Map();
  const deliveryStates = new Map();
  const outputBuffers = new Map();
  const lsofCache = new Map();

  function keyFor(workspacePath, itemId) {
    return `${computeProjectId(workspacePath)}:${itemId}`;
  }

  function getBuffer(workspacePath, itemId) {
    const key = keyFor(workspacePath, itemId);
    let buf = outputBuffers.get(key);
    if (!buf) {
      buf = createRingBuffer();
      outputBuffers.set(key, buf);
    }
    return buf;
  }

  function getOrCreateServiceState(workspacePath, serviceId) {
    const key = keyFor(workspacePath, serviceId);
    let state = serviceStates.get(key);
    if (!state) {
      state = {
        workspacePath: normalizeWorkspacePath(workspacePath),
        projectId: computeProjectId(workspacePath),
        serviceId,
        status: 'stopped',
        activePort: null,
        activeUrl: null,
        driftedFromPort: null,
        external: false,
        externalPid: null,
        conflictKind: null,
        conflictOwner: null,
        errorSummary: null,
        exitCode: null,
        child: null,
        pid: null,
        intentionalStop: false,
        startedAtMs: null,
      };
      serviceStates.set(key, state);
    }
    return state;
  }

  function getOrCreateDeliveryState(workspacePath, deliveryId) {
    const key = keyFor(workspacePath, deliveryId);
    let state = deliveryStates.get(key);
    if (!state) {
      state = {
        workspacePath: normalizeWorkspacePath(workspacePath),
        projectId: computeProjectId(workspacePath),
        deliveryId,
        status: 'idle',
        durationMs: null,
        durationText: null,
        finishedAt: null,
        artifact: null,
        artifacts: [],
        errorSummary: null,
        exitCode: null,
      };
      deliveryStates.set(key, state);
    }
    return state;
  }

  function emitChange(workspacePath) {
    try {
      onChange(normalizeWorkspacePath(workspacePath));
    } catch {
      // Never break runtime state updates from listener errors.
    }
  }

  async function inspectPortCached(port, workspacePath, forceFresh = false) {
    const cacheKey = `${computeProjectId(workspacePath)}:${port}`;
    const now = Date.now();
    if (!forceFresh) {
      const cached = lsofCache.get(cacheKey);
      if (cached && now - cached.at < LSOF_TTL_MS) {
        return cached.info;
      }
    }
    const info = await portProbe.inspectPortOwner({ port, workspacePath });
    lsofCache.set(cacheKey, { at: now, info });
    return info;
  }

  function invalidatePortCache(workspacePath, port) {
    if (!port) return;
    lsofCache.delete(`${computeProjectId(workspacePath)}:${port}`);
  }

  function buildServiceView(spec, state) {
    return {
      id: spec.id,
      name: spec.name,
      command: spec.command,
      cwd: spec.cwd ?? null,
      expectedPort: spec.expectedPort ?? null,
      protocol: spec.protocol ?? null,
      stopCommand: spec.stopCommand ?? null,
      repo: spec.repo ?? null,
      autoStart: spec.autoStart !== false,
      status: state.status,
      activePort: state.activePort ?? null,
      activeUrl: state.activeUrl ?? null,
      driftedFromPort: state.driftedFromPort ?? null,
      external: Boolean(state.external),
      externalPid: state.externalPid ?? null,
      conflictKind: state.conflictKind ?? null,
      conflictOwner: state.conflictOwner ?? null,
      errorSummary: state.errorSummary ?? null,
    };
  }

  function buildDeliveryView(spec, state) {
    return {
      id: spec.id,
      name: spec.name,
      command: spec.command,
      cwd: spec.cwd ?? null,
      artifactPatterns: Array.isArray(spec.artifactPatterns) ? spec.artifactPatterns : [],
      repo: spec.repo ?? null,
      status: state.status,
      durationMs: state.durationMs ?? null,
      durationText: state.durationText ?? null,
      finishedAt: state.finishedAt ?? null,
      artifact: state.artifact ?? null,
      postActions: Array.isArray(spec.postActions) ? spec.postActions : [],
      errorSummary: state.errorSummary ?? null,
    };
  }

  function getGlobalRunning(excludeWorkspacePaths = null) {
    const excludes = Array.isArray(excludeWorkspacePaths)
      ? normalizeWorkspacePaths(excludeWorkspacePaths)
      : (excludeWorkspacePaths ? [normalizeWorkspacePath(excludeWorkspacePaths)] : []);
    const running = [];
    for (const state of serviceStates.values()) {
      if (state.status !== 'running') continue;
      if (excludes.some((ex) => isPathEqual(state.workspacePath, ex))) continue;
      const project = registryStore.getProject(state.workspacePath);
      const spec = project?.services?.find((s) => s.id === state.serviceId);
      running.push({
        workspacePath: state.workspacePath,
        projectName: project?.displayName || path.basename(state.workspacePath),
        serviceId: state.serviceId,
        serviceName: spec?.name || state.serviceId,
        activePort: state.activePort ?? null,
        activeUrl: state.activeUrl ?? null,
      });
    }
    return running;
  }

  async function reconcileServiceState(normWs, spec, state) {
    if (!spec.expectedPort) return;
    if (state.status === 'starting') return;
    if (state.status === 'running' && state.child && !state.external) return;

    const info = await inspectPortCached(spec.expectedPort, normWs, false);
    if (info.occupied) {
      if (info.relation === 'same-project') {
        state.status = 'running';
        state.external = true;
        state.externalPid = info.pid ?? null;
        state.activePort = spec.expectedPort;
        state.activeUrl = formatServiceUrl(spec, spec.expectedPort);
        state.driftedFromPort = null;
        state.conflictKind = null;
        state.conflictOwner = null;
        state.errorSummary = null;
      } else if (state.status !== 'running') {
        state.status = 'conflict';
        state.external = false;
        state.externalPid = info.pid ?? null;
        state.activePort = null;
        state.activeUrl = null;
        state.driftedFromPort = null;
        state.conflictKind = info.relation === 'sibling-worktree' ? 'worktree' : 'process';
        state.conflictOwner =
          info.relation === 'sibling-worktree'
            ? info.cwd || info.command || `PID ${info.pid}`
            : info.command || (info.pid ? `PID ${info.pid}` : 'unknown');
        state.errorSummary =
          info.relation === 'sibling-worktree' ? '兄弟 Worktree 占用端口' : '端口被其他进程占用';
      }
    } else if (state.external && state.status === 'running') {
      state.status = 'stopped';
      state.external = false;
      state.externalPid = null;
      state.activePort = null;
      state.activeUrl = null;
      state.driftedFromPort = null;
      state.conflictKind = null;
      state.conflictOwner = null;
      state.errorSummary = null;
    } else if (state.status === 'conflict') {
      state.status = 'stopped';
      state.externalPid = null;
      state.conflictKind = null;
      state.conflictOwner = null;
      state.errorSummary = null;
    }
  }

  async function getProjectView(workspacePath) {
    const normWs = normalizeWorkspacePath(workspacePath);
    const project = registryStore.getProject(normWs);
    const otherRunning = getGlobalRunning(normWs);

    if (!project) {
      const gitInfo = resolveGitInfo(normWs);
      return {
        registered: false,
        workspacePath: normWs,
        displayName: path.basename(normWs) || normWs,
        gitBranch: gitInfo.branch,
        isWorktree: gitInfo.isWorktree,
        inheritedFrom: null,
        inheritedName: null,
        repos: [],
        uiPrefs: uiPrefsStore.getPrefs(normWs, null),
        services: [],
        deliveries: [],
        otherRunning,
      };
    }

    const services = [];
    for (const spec of project.services || []) {
      const state = getOrCreateServiceState(normWs, spec.id);
      await reconcileServiceState(normWs, spec, state);
      services.push(buildServiceView(spec, state));
    }

    const deliveries = (project.deliveries || []).map((spec) => {
      const state = getOrCreateDeliveryState(normWs, spec.id);
      return buildDeliveryView(spec, state);
    });

    return {
      registered: true,
      workspacePath: normWs,
      displayName: project.displayName,
      gitBranch: project.gitBranch ?? null,
      isWorktree: Boolean(project.isWorktree),
      inheritedFrom: project.inheritedFrom ?? null,
      inheritedName: project.inheritedName ?? null,
      repos: Array.isArray(project.repos) ? project.repos : [],
      uiPrefs: uiPrefsStore.getPrefs(normWs, project),
      services,
      deliveries,
      otherRunning: getGlobalRunning(normWs),
    };
  }

  async function startServiceInternal(normWs, serviceId, { forceReleasePort = false, visited = new Set() } = {}) {
    if (visited.has(serviceId)) {
      throw new Error(`Circular service dependency detected: ${serviceId}`);
    }
    visited.add(serviceId);

    const project = registryStore.getProject(normWs);
    if (!project) {
      throw new Error(`Project is not registered: ${normWs}`);
    }
    const spec = (project.services || []).find((s) => s.id === serviceId);
    if (!spec) {
      throw new Error(`Service not found: ${serviceId}`);
    }

    if (Array.isArray(spec.dependsOn)) {
      for (const depId of spec.dependsOn) {
        const depState = getOrCreateServiceState(normWs, depId);
        if (depState.status !== 'running') {
          await startServiceInternal(normWs, depId, { forceReleasePort, visited });
        }
      }
    }

    const state = getOrCreateServiceState(normWs, serviceId);
    if (state.status === 'running' && (state.child || state.external)) {
      return buildServiceView(spec, state);
    }

    if (spec.expectedPort) {
      const owner = await inspectPortCached(spec.expectedPort, normWs, true);
      if (owner.occupied) {
        if (owner.relation === 'same-project' && !forceReleasePort) {
          state.status = 'running';
          state.external = true;
          state.externalPid = owner.pid ?? null;
          state.activePort = spec.expectedPort;
          state.activeUrl = formatServiceUrl(spec, spec.expectedPort);
          state.driftedFromPort = null;
          state.conflictKind = null;
          state.conflictOwner = null;
          state.errorSummary = null;
          state.exitCode = null;
          emitChange(normWs);
          return buildServiceView(spec, state);
        }

        if (forceReleasePort) {
          await portProbe.terminatePortOwner(spec.expectedPort);
          invalidatePortCache(normWs, spec.expectedPort);
          await sleep(100);
        } else {
          state.status = 'conflict';
          state.external = false;
          state.externalPid = owner.pid ?? null;
          state.activePort = null;
          state.activeUrl = null;
          state.driftedFromPort = null;
          state.conflictKind = owner.relation === 'sibling-worktree' ? 'worktree' : 'process';
          state.conflictOwner =
            owner.relation === 'sibling-worktree'
              ? owner.cwd || owner.command || `PID ${owner.pid}`
              : owner.command || (owner.pid ? `PID ${owner.pid}` : 'unknown');
          state.errorSummary =
            owner.relation === 'sibling-worktree' ? '兄弟 Worktree 占用端口' : '端口被其他进程占用';
          emitChange(normWs);
          return buildServiceView(spec, state);
        }
      }
    }

    const cwd = spec.cwd ? path.resolve(normWs, spec.cwd) : normWs;
    const env = await envLoader.loadExecutionEnv({
      workspacePath: normWs,
      cwd,
      itemEnv: spec.env || {},
      skipLoginShell,
    });

    const buf = getBuffer(normWs, serviceId);
    buf.clear();

    state.status = 'starting';
    state.activePort = null;
    state.activeUrl = null;
    state.driftedFromPort = null;
    state.external = false;
    state.externalPid = null;
    state.conflictKind = null;
    state.conflictOwner = null;
    state.errorSummary = null;
    state.exitCode = null;
    state.intentionalStop = false;
    state.startedAtMs = Date.now();
    emitChange(normWs);

    const sniffed = [];
    const child = spawnShellCommand(spec.command, { cwd, env });

    state.child = child;
    state.pid = child.pid ?? null;

    let exited = false;
    const onData = (chunk) => {
      const str = chunk.toString('utf8');
      buf.append(str);
      const found = portProbe.extractUrlsFromText(str);
      for (const entry of found) {
        sniffed.push(entry);
      }
    };

    child.stdout?.on('data', onData);
    child.stderr?.on('data', onData);

    child.once('error', (err) => {
      exited = true;
      state.child = null;
      state.pid = null;
      if (!state.intentionalStop) {
        state.status = 'error';
        state.errorSummary = `启动失败 (${err?.code || 'ERR'})`;
        emitChange(normWs);
      }
    });

    child.once('exit', (code, signal) => {
      exited = true;
      state.child = null;
      state.pid = null;
      state.exitCode = code;
      invalidatePortCache(normWs, spec.expectedPort);
      if (state.intentionalStop) {
        state.status = 'stopped';
        state.activePort = null;
        state.activeUrl = null;
        state.driftedFromPort = null;
        state.errorSummary = null;
      } else {
        state.status = 'error';
        state.activePort = null;
        state.activeUrl = null;
        state.errorSummary = `启动失败 (${code ?? signal ?? 'ERR'})`;
      }
      emitChange(normWs);
    });

    const deadline = Date.now() + readinessTimeoutMs;
    const probeProtocol = spec.protocol || (spec.expectedPort ? 'http' : 'tcp');

    while (Date.now() < deadline) {
      if (exited || state.intentionalStop) {
        return buildServiceView(spec, state);
      }

      const candidates = [];
      for (let i = sniffed.length - 1; i >= 0; i -= 1) {
        const entry = sniffed[i];
        if (!candidates.some((c) => c.port === entry.port)) {
          candidates.push(entry);
        }
      }
      if (spec.expectedPort && !candidates.some((c) => c.port === spec.expectedPort)) {
        candidates.push({
          port: spec.expectedPort,
          protocol: probeProtocol,
          url: formatServiceUrl(spec, spec.expectedPort),
        });
      }

      if (candidates.length === 0) {
        if (Date.now() - state.startedAtMs >= Math.min(500, readinessTimeoutMs)) {
          state.status = 'running';
          state.errorSummary = null;
          emitChange(normWs);
          return buildServiceView(spec, state);
        }
        await sleep(pollIntervalMs);
        continue;
      }

      for (const candidate of candidates) {
        const ready = await portProbe.probePortReady({
          port: candidate.port,
          protocol: candidate.protocol || probeProtocol,
          healthPath: spec.healthPath || '/',
          timeoutMs: 600,
        });
        if (ready && !exited && !state.intentionalStop) {
          const drifted =
            spec.expectedPort && candidate.port !== spec.expectedPort
              ? spec.expectedPort
              : null;
          state.status = 'running';
          state.activePort = candidate.port;
          state.activeUrl =
            candidate.url || formatServiceUrl(spec, candidate.port);
          state.driftedFromPort = drifted;
          state.external = false;
          state.errorSummary = null;
          invalidatePortCache(normWs, spec.expectedPort);
          emitChange(normWs);
          return buildServiceView(spec, state);
        }
      }

      await sleep(pollIntervalMs);
    }

    if (!exited && !state.intentionalStop) {
      state.intentionalStop = true;
      await portProbe.terminatePid(child.pid);
      state.child = null;
      state.pid = null;
      state.status = 'error';
      state.activePort = null;
      state.activeUrl = null;
      state.errorSummary = '探针超时';
      emitChange(normWs);
    }

    return buildServiceView(spec, state);
  }

  async function startService(workspacePath, serviceId, options = {}) {
    const normWs = normalizeWorkspacePath(workspacePath);
    return startServiceInternal(normWs, serviceId, {
      forceReleasePort: Boolean(options.forceReleasePort),
      visited: new Set(),
    });
  }

  async function stopService(workspacePath, serviceId) {
    const normWs = normalizeWorkspacePath(workspacePath);
    const project = registryStore.getProject(normWs);
    const spec = project?.services?.find((s) => s.id === serviceId);
    const state = getOrCreateServiceState(normWs, serviceId);
    state.intentionalStop = true;

    if (spec?.stopCommand) {
      const cwd = spec.cwd ? path.resolve(normWs, spec.cwd) : normWs;
      await execShellCommand(spec.stopCommand, { cwd, timeout: 5000 });
    }

    const targetPid = state.child?.pid ?? state.pid ?? state.externalPid;
    if (targetPid) {
      await portProbe.terminatePid(targetPid);
    }

    state.child = null;
    state.pid = null;
    state.external = false;
    state.externalPid = null;
    state.status = 'stopped';
    state.activePort = null;
    state.activeUrl = null;
    state.driftedFromPort = null;
    state.conflictKind = null;
    state.conflictOwner = null;
    state.errorSummary = null;
    invalidatePortCache(normWs, spec?.expectedPort);
    emitChange(normWs);

    return spec ? buildServiceView(spec, state) : { id: serviceId, status: 'stopped' };
  }

  async function restartService(workspacePath, serviceId) {
    await stopService(workspacePath, serviceId);
    return startService(workspacePath, serviceId);
  }

  async function startAllServices(workspacePath) {
    const normWs = normalizeWorkspacePath(workspacePath);
    const project = registryStore.getProject(normWs);
    if (!project) return [];
    const results = [];
    for (const spec of project.services || []) {
      results.push(await startService(normWs, spec.id));
    }
    return results;
  }

  async function stopAllServices(workspacePath) {
    const normWs = normalizeWorkspacePath(workspacePath);
    const project = registryStore.getProject(normWs);
    const ids = new Set((project?.services || []).map((s) => s.id));
    for (const state of serviceStates.values()) {
      if (state.workspacePath === normWs && (state.status === 'running' || state.status === 'starting')) {
        ids.add(state.serviceId);
      }
    }
    const results = [];
    for (const id of ids) {
      results.push(await stopService(normWs, id));
    }
    return results;
  }

  async function runDelivery(workspacePath, deliveryId) {
    const normWs = normalizeWorkspacePath(workspacePath);
    const project = registryStore.getProject(normWs);
    if (!project) {
      throw new Error(`Project is not registered: ${normWs}`);
    }
    const spec = (project.deliveries || []).find((d) => d.id === deliveryId);
    if (!spec) {
      throw new Error(`Delivery not found: ${deliveryId}`);
    }

    const state = getOrCreateDeliveryState(normWs, deliveryId);
    const buf = getBuffer(normWs, deliveryId);
    buf.clear();

    const startedAtMs = Date.now();
    state.status = 'building';
    state.durationMs = null;
    state.durationText = null;
    state.finishedAt = null;
    state.artifact = null;
    state.artifacts = [];
    state.errorSummary = null;
    state.exitCode = null;
    emitChange(normWs);

    const cwd = spec.cwd ? path.resolve(normWs, spec.cwd) : normWs;
    const env = await envLoader.loadExecutionEnv({
      workspacePath: normWs,
      cwd,
      itemEnv: spec.env || {},
      skipLoginShell,
    });

    const exitResult = await new Promise((resolve) => {
      const child = spawnShellCommand(spec.command, { cwd, env });
      child.stdout?.on('data', (chunk) => buf.append(chunk.toString('utf8')));
      child.stderr?.on('data', (chunk) => buf.append(chunk.toString('utf8')));
      child.once('error', (err) => {
        buf.append(`\n${err.message}\n`);
        resolve({ code: -1, signal: null });
      });
      child.once('exit', (code, signal) => {
        resolve({ code, signal });
      });
    });

    const durationMs = Date.now() - startedAtMs;
    state.durationMs = durationMs;
    state.durationText = formatDuration(durationMs);
    state.finishedAt = new Date().toISOString();
    state.exitCode = exitResult.code;

    if (exitResult.code !== 0) {
      state.status = 'error';
      state.errorSummary = '打包失败';
      emitChange(normWs);
      return buildDeliveryView(spec, state);
    }

    const verification = await artifactVerifier.verifyDeliveryArtifacts({
      workspacePath: normWs,
      cwd,
      patterns: spec.artifactPatterns || [],
      startedAtMs,
    });

    if (!verification.ok) {
      state.status = 'error';
      state.errorSummary = verification.errorSummary || '未产出新文件';
      emitChange(normWs);
      return buildDeliveryView(spec, state);
    }

    state.status = 'delivered';
    state.artifact = verification.primary;
    state.artifacts = verification.artifacts;
    state.errorSummary = null;
    emitChange(normWs);

    if (spec.notifyOnFinish) {
      notifyMacOS(
        `${project.displayName} · 交付完成`,
        `${spec.name}: ${verification.primary.name} (${verification.primary.sizeFormatted})`,
      );
    }

    return buildDeliveryView(spec, state);
  }

  async function runDeliveryAction(workspacePath, deliveryId, { kind, postActionId } = {}) {
    const normWs = normalizeWorkspacePath(workspacePath);
    const project = registryStore.getProject(normWs);
    const spec = project?.deliveries?.find((d) => d.id === deliveryId);
    const state = getOrCreateDeliveryState(normWs, deliveryId);

    let resolvedKind = kind;
    let target = undefined;
    let command = undefined;

    if (postActionId && spec?.postActions) {
      const action = spec.postActions.find((a) => a.id === postActionId);
      if (!action) {
        return { ok: false, error: `Post action not found: ${postActionId}` };
      }
      resolvedKind = action.kind;
      target = action.target;
      command = action.command;
    }

    return artifactVerifier.executeDeliveryAction({
      kind: resolvedKind,
      artifactPath: state.artifact?.path || target,
      target,
      command,
      workspacePath: normWs,
      staticPreview,
    });
  }

  function getTailOutput(workspacePath, itemId) {
    return getBuffer(workspacePath, itemId).read();
  }

  function getTailLines(workspacePath, itemId, maxLines = 30) {
    const raw = getBuffer(workspacePath, itemId).read();
    if (!raw) return '';
    const limit = Number.isFinite(maxLines) && maxLines > 0 ? Math.floor(maxLines) : 30;
    const lines = raw.split(/\r?\n/);
    if (lines.length > 0 && lines[lines.length - 1] === '') {
      lines.pop();
    }
    return lines.slice(-limit).join('\n');
  }

  function matchesItemPrefList(prefList, spec) {
    if (!Array.isArray(prefList) || prefList.length === 0) return false;
    const scopedKey = makeItemPrefKey(spec.repo, spec.id);
    return prefList.includes(scopedKey) || prefList.includes(spec.id);
  }

  function attachTailIfNeeded(normWs, view) {
    if (view && (view.status === 'error' || view.status === 'conflict')) {
      return { ...view, tailOutput: getTailLines(normWs, view.id, 30) };
    }
    return view;
  }

  async function controlScope(
    workspacePath,
    { action, repoIds = [], respectAutoStart = true, forceReleasePort = false } = {},
  ) {
    if (action === 'stop_all_global') {
      const activeEntries = [];
      for (const state of serviceStates.values()) {
        if (state.status === 'running' || state.status === 'starting') {
          activeEntries.push({ workspacePath: state.workspacePath, serviceId: state.serviceId });
        }
      }
      const affected = [];
      for (const entry of activeEntries) {
        const view = await stopService(entry.workspacePath, entry.serviceId);
        affected.push(attachTailIfNeeded(entry.workspacePath, view));
      }
      return {
        ok: true,
        action,
        affected,
        skippedCount: 0,
        stoppedCount: affected.length,
      };
    }

    const normWs = normalizeWorkspacePath(workspacePath);
    const project = registryStore.getProject(normWs);
    if (!project) {
      throw new Error(`Project is not registered: ${normWs}`);
    }

    const uiPrefs = uiPrefsStore.getPrefs(normWs, project);
    const hiddenRepoSet = new Set(uiPrefs.hiddenRepos || []);
    const targetRepoSet = new Set(Array.isArray(repoIds) ? repoIds : []);
    const services = project.services || [];

    const affected = [];
    let skippedCount = 0;
    let stoppedCount = 0;

    if (action === 'start_visible') {
      for (const spec of services) {
        if (spec.repo && hiddenRepoSet.has(spec.repo)) {
          continue;
        }
        if (matchesItemPrefList(uiPrefs.hiddenItems, spec)) {
          continue;
        }
        if (respectAutoStart && matchesItemPrefList(uiPrefs.startupExcludedItems, spec)) {
          skippedCount += 1;
          continue;
        }
        const view = await startService(normWs, spec.id, { forceReleasePort });
        affected.push(attachTailIfNeeded(normWs, view));
      }
      return { ok: true, action, affected, skippedCount, stoppedCount };
    }

    if (action === 'stop_visible') {
      for (const spec of services) {
        if (spec.repo && hiddenRepoSet.has(spec.repo)) {
          continue;
        }
        const state = getOrCreateServiceState(normWs, spec.id);
        if (state.status === 'running' || state.status === 'starting') {
          const view = await stopService(normWs, spec.id);
          affected.push(view);
          stoppedCount += 1;
        }
      }
      return { ok: true, action, affected, skippedCount, stoppedCount };
    }

    if (action === 'stop_hidden') {
      for (const spec of services) {
        const isHidden = (spec.repo && hiddenRepoSet.has(spec.repo))
          || matchesItemPrefList(uiPrefs.hiddenItems, spec);
        if (!isHidden) continue;
        const state = getOrCreateServiceState(normWs, spec.id);
        if (state.status === 'running' || state.status === 'starting') {
          const view = await stopService(normWs, spec.id);
          affected.push(view);
          stoppedCount += 1;
        }
      }
      return { ok: true, action, affected, skippedCount, stoppedCount };
    }

    if (action === 'start_repos') {
      for (const spec of services) {
        if (!spec.repo || !targetRepoSet.has(spec.repo)) continue;
        if (respectAutoStart && matchesItemPrefList(uiPrefs.startupExcludedItems, spec)) {
          skippedCount += 1;
          continue;
        }
        const view = await startService(normWs, spec.id, { forceReleasePort });
        affected.push(attachTailIfNeeded(normWs, view));
      }
      return { ok: true, action, affected, skippedCount, stoppedCount };
    }

    if (action === 'stop_repos') {
      for (const spec of services) {
        if (!spec.repo || !targetRepoSet.has(spec.repo)) continue;
        const state = getOrCreateServiceState(normWs, spec.id);
        if (state.status === 'running' || state.status === 'starting') {
          const view = await stopService(normWs, spec.id);
          affected.push(view);
          stoppedCount += 1;
        }
      }
      return { ok: true, action, affected, skippedCount, stoppedCount };
    }

    if (action === 'restart_repos') {
      for (const spec of services) {
        if (!spec.repo || !targetRepoSet.has(spec.repo)) continue;
        if (respectAutoStart && matchesItemPrefList(uiPrefs.startupExcludedItems, spec)) {
          skippedCount += 1;
          continue;
        }
        const state = getOrCreateServiceState(normWs, spec.id);
        if (state.status === 'running' || state.status === 'starting') {
          await stopService(normWs, spec.id);
          stoppedCount += 1;
        }
        const view = await startService(normWs, spec.id, { forceReleasePort });
        affected.push(attachTailIfNeeded(normWs, view));
      }
      return { ok: true, action, affected, skippedCount, stoppedCount };
    }

    throw new Error(`Unsupported controlScope action: ${String(action)}`);
  }

  function getRuntimeSnapshot(workspacePath, itemId) {
    const key = keyFor(workspacePath, itemId);
    const svc = serviceStates.get(key);
    if (svc) {
      return {
        kind: 'service',
        status: svc.status,
        activePort: svc.activePort,
        activeUrl: svc.activeUrl,
        driftedFromPort: svc.driftedFromPort,
        external: svc.external,
        externalPid: svc.externalPid,
        conflictKind: svc.conflictKind,
        conflictOwner: svc.conflictOwner,
        errorSummary: svc.errorSummary,
        exitCode: svc.exitCode,
      };
    }
    const del = deliveryStates.get(key);
    if (del) {
      return {
        kind: 'delivery',
        status: del.status,
        durationMs: del.durationMs,
        durationText: del.durationText,
        finishedAt: del.finishedAt,
        artifact: del.artifact,
        errorSummary: del.errorSummary,
        exitCode: del.exitCode,
      };
    }
    return null;
  }

  function buildMultiRootEntries(workspacePaths) {
    const wsList = normalizeWorkspacePaths(workspacePaths);
    const basenameCounts = new Map();
    for (const rootPath of wsList) {
      const base = path.basename(rootPath) || rootPath;
      const key = process.platform === 'win32' ? base.toLowerCase() : base;
      basenameCounts.set(key, (basenameCounts.get(key) || 0) + 1);
    }

    const usedIds = new Set();
    const entries = wsList.map((rootPath) => {
      const base = path.basename(rootPath) || rootPath;
      const baseKey = process.platform === 'win32' ? base.toLowerCase() : base;
      let repoId = (basenameCounts.get(baseKey) || 0) > 1
        ? `${base}-${computeProjectId(rootPath).slice(0, 4)}`
        : base;
      while (usedIds.has(repoId)) {
        repoId = `${base}-${computeProjectId(`${rootPath}:${usedIds.size}`).slice(0, 4)}`;
      }
      usedIds.add(repoId);

      const project = registryStore.getProject(rootPath);
      const gitInfo = project
        ? { branch: project.gitBranch ?? null, isWorktree: Boolean(project.isWorktree) }
        : resolveGitInfo(rootPath);

      return {
        repoId,
        name: project?.displayName || base,
        rootPath,
        workspacePath: rootPath,
        gitInfo,
        project,
        registered: Boolean(project),
      };
    });

    const idCounts = new Map();
    for (const entry of entries) {
      if (!entry.project) continue;
      for (const item of [...(entry.project.services || []), ...(entry.project.deliveries || [])]) {
        if (!item || typeof item.id !== 'string' || !item.id) continue;
        idCounts.set(item.id, (idCounts.get(item.id) || 0) + 1);
      }
    }

    return { wsList, entries, idCounts };
  }

  function resolveMultiRootTarget(workspacePaths, itemId, repoIdHint = null) {
    if (!itemId || typeof itemId !== 'string') return null;
    const { entries, idCounts } = buildMultiRootEntries(workspacePaths);
    const ordered = repoIdHint
      ? entries.filter((e) => e.repoId === repoIdHint)
      : entries;
    const searchList = ordered.length > 0 ? ordered : entries;

    for (const entry of searchList) {
      if (!entry.project) continue;
      for (const [kind, list] of [
        ['service', entry.project.services || []],
        ['delivery', entry.project.deliveries || []],
      ]) {
        for (const item of list) {
          if (!item || typeof item.id !== 'string') continue;
          const scopedId = (idCounts.get(item.id) || 0) > 1
            ? `${entry.repoId}:${item.id}`
            : item.id;
          const prefixedId = `${entry.repoId}:${item.id}`;
          if (itemId === scopedId || itemId === prefixedId) {
            return {
              rootPath: entry.rootPath,
              repoId: entry.repoId,
              rawItemId: item.id,
              scopedId,
              kind,
              project: entry.project,
              item,
            };
          }
        }
      }
    }

    // Fallback: match bare id if unique or hinted
    for (const entry of searchList) {
      if (!entry.project) continue;
      for (const [kind, list] of [
        ['service', entry.project.services || []],
        ['delivery', entry.project.deliveries || []],
      ]) {
        const match = list.find((item) => item && item.id === itemId);
        if (match) {
          const scopedId = (idCounts.get(match.id) || 0) > 1
            ? `${entry.repoId}:${match.id}`
            : match.id;
          return {
            rootPath: entry.rootPath,
            repoId: entry.repoId,
            rawItemId: match.id,
            scopedId,
            kind,
            project: entry.project,
            item: match,
          };
        }
      }
    }

    return null;
  }

  async function getMultiRootProjectView(workspacePaths) {
    const { wsList, entries, idCounts } = buildMultiRootEntries(workspacePaths);
    if (wsList.length === 0) {
      return {
        registered: false,
        workspacePath: '',
        workspacePaths: [],
        displayName: 'AGY Runner',
        gitBranch: null,
        isWorktree: false,
        inheritedFrom: null,
        inheritedName: null,
        repos: [],
        uiPrefs: uiPrefsStore.getPrefs('', null),
        services: [],
        deliveries: [],
        otherRunning: [],
      };
    }
    if (wsList.length === 1) {
      return getProjectView(wsList[0]);
    }

    const repos = [];
    const services = [];
    const deliveries = [];
    let anyRegistered = false;

    for (const entry of entries) {
      if (!entry.project) {
        repos.push({
          id: entry.repoId,
          name: entry.name,
          path: entry.rootPath,
          workspacePath: entry.rootPath,
          branch: entry.gitInfo.branch ?? null,
          isWorktree: Boolean(entry.gitInfo.isWorktree),
          unregistered: true,
        });
        continue;
      }

      anyRegistered = true;
      const rootView = await getProjectView(entry.rootPath);
      repos.push({
        id: entry.repoId,
        name: rootView.displayName || entry.name,
        path: entry.rootPath,
        workspacePath: entry.rootPath,
        branch: rootView.gitBranch ?? entry.gitInfo.branch ?? null,
        isWorktree: Boolean(rootView.isWorktree),
      });

      for (const svc of rootView.services || []) {
        const scopedId = (idCounts.get(svc.id) || 0) > 1
          ? `${entry.repoId}:${svc.id}`
          : svc.id;
        services.push({
          ...svc,
          id: scopedId,
          rawId: svc.id,
          repo: entry.repoId,
          workspacePath: entry.rootPath,
        });
      }
      for (const del of rootView.deliveries || []) {
        const scopedId = (idCounts.get(del.id) || 0) > 1
          ? `${entry.repoId}:${del.id}`
          : del.id;
        deliveries.push({
          ...del,
          id: scopedId,
          rawId: del.id,
          repo: entry.repoId,
          workspacePath: entry.rootPath,
        });
      }
    }

    const multiProjectId = computeMultiRootProjectId(wsList);
    const uiPrefs = uiPrefsStore.getPrefsByProjectId(multiProjectId, {
      repos,
      services,
      deliveries,
    });
    const hostProjectName = typeof process.env.ANTIGRAVITY_PROJECT_NAME === 'string'
      ? process.env.ANTIGRAVITY_PROJECT_NAME.trim()
      : '';
    const displayName = hostProjectName
      || (repos.length > 1 ? `${repos[0].name} +${repos.length - 1}` : (repos[0]?.name || 'AGY Runner'));

    return {
      registered: anyRegistered,
      workspacePath: wsList[0],
      workspacePaths: wsList,
      multiRoot: true,
      displayName,
      gitBranch: null,
      isWorktree: false,
      inheritedFrom: null,
      inheritedName: null,
      repos,
      uiPrefs,
      services,
      deliveries,
      otherRunning: getGlobalRunning(wsList),
    };
  }

  function matchesMultiRootPref(prefList, repoId, rawId, scopedId, isUnique) {
    if (!Array.isArray(prefList) || prefList.length === 0) return false;
    const repoKey = makeItemPrefKey(repoId, rawId);
    if (prefList.includes(repoKey) || prefList.includes(scopedId)) return true;
    return isUnique && prefList.includes(rawId);
  }

  async function controlMultiRootScope(
    workspacePaths,
    { action, repoIds = [], respectAutoStart = true, forceReleasePort = false } = {},
  ) {
    if (action === 'stop_all_global') {
      return controlScope('', { action: 'stop_all_global' });
    }

    const { wsList, entries, idCounts } = buildMultiRootEntries(workspacePaths);
    const repos = entries.map((e) => ({ id: e.repoId, name: e.name }));
    const services = [];
    for (const entry of entries) {
      if (!entry.project) continue;
      for (const spec of entry.project.services || []) {
        const scopedId = (idCounts.get(spec.id) || 0) > 1
          ? `${entry.repoId}:${spec.id}`
          : spec.id;
        services.push({
          ...spec,
          id: scopedId,
          rawId: spec.id,
          repo: entry.repoId,
          rootPath: entry.rootPath,
        });
      }
    }

    const uiPrefs = uiPrefsStore.getPrefsByProjectId(
      computeMultiRootProjectId(wsList),
      { repos, services, deliveries: [] },
    );
    const hiddenRepoSet = new Set(uiPrefs.hiddenRepos || []);
    const targetRepoSet = new Set(Array.isArray(repoIds) ? repoIds : []);

    const affected = [];
    let skippedCount = 0;
    let stoppedCount = 0;

    const decorateView = (entry, rawView) => {
      const withTail = attachTailIfNeeded(entry.rootPath, rawView);
      const scopedId = (idCounts.get(entry.rawId) || 0) > 1
        ? `${entry.repo}:${entry.rawId}`
        : entry.rawId;
      return {
        ...withTail,
        id: scopedId,
        rawId: entry.rawId,
        repo: entry.repo,
        workspacePath: entry.rootPath,
      };
    };

    for (const svc of services) {
      const isUnique = (idCounts.get(svc.rawId) || 0) <= 1;
      const isRepoHidden = hiddenRepoSet.has(svc.repo);
      const isHiddenItem = matchesMultiRootPref(uiPrefs.hiddenItems, svc.repo, svc.rawId, svc.id, isUnique);
      const isExcluded = matchesMultiRootPref(uiPrefs.startupExcludedItems, svc.repo, svc.rawId, svc.id, isUnique);
      const state = getOrCreateServiceState(svc.rootPath, svc.rawId);

      if (action === 'start_visible') {
        if (isRepoHidden || isHiddenItem) continue;
        if (respectAutoStart && isExcluded) {
          skippedCount += 1;
          continue;
        }
        const view = await startService(svc.rootPath, svc.rawId, { forceReleasePort });
        affected.push(decorateView(svc, view));
      } else if (action === 'stop_visible') {
        if (isRepoHidden) continue;
        if (state.status === 'running' || state.status === 'starting') {
          const view = await stopService(svc.rootPath, svc.rawId);
          affected.push(decorateView(svc, view));
          stoppedCount += 1;
        }
      } else if (action === 'stop_hidden') {
        if (!isRepoHidden && !isHiddenItem) continue;
        if (state.status === 'running' || state.status === 'starting') {
          const view = await stopService(svc.rootPath, svc.rawId);
          affected.push(decorateView(svc, view));
          stoppedCount += 1;
        }
      } else if (action === 'start_repos') {
        if (!targetRepoSet.has(svc.repo)) continue;
        if (respectAutoStart && isExcluded) {
          skippedCount += 1;
          continue;
        }
        const view = await startService(svc.rootPath, svc.rawId, { forceReleasePort });
        affected.push(decorateView(svc, view));
      } else if (action === 'stop_repos') {
        if (!targetRepoSet.has(svc.repo)) continue;
        if (state.status === 'running' || state.status === 'starting') {
          const view = await stopService(svc.rootPath, svc.rawId);
          affected.push(decorateView(svc, view));
          stoppedCount += 1;
        }
      } else if (action === 'restart_repos') {
        if (!targetRepoSet.has(svc.repo)) continue;
        if (respectAutoStart && isExcluded) {
          skippedCount += 1;
          continue;
        }
        if (state.status === 'running' || state.status === 'starting') {
          await stopService(svc.rootPath, svc.rawId);
          stoppedCount += 1;
        }
        const view = await startService(svc.rootPath, svc.rawId, { forceReleasePort });
        affected.push(decorateView(svc, view));
      } else if (action === 'start_all') {
        const view = await startService(svc.rootPath, svc.rawId, { forceReleasePort });
        affected.push(decorateView(svc, view));
      } else if (action === 'stop_all') {
        if (state.status === 'running' || state.status === 'starting') {
          const view = await stopService(svc.rootPath, svc.rawId);
          affected.push(decorateView(svc, view));
          stoppedCount += 1;
        }
      } else {
        throw new Error(`Unsupported controlScope action: ${String(action)}`);
      }
    }

    return { ok: true, action, affected, skippedCount, stoppedCount };
  }

  async function stopAllGlobal(excludeWorkspacePaths = null) {
    const running = getGlobalRunning(excludeWorkspacePaths);
    for (const item of running) {
      await stopService(item.workspacePath, item.serviceId);
    }
    return { stopped: running.length };
  }

  async function dispose() {
    const active = Array.from(serviceStates.values()).filter(
      (s) => (s.child || s.pid) && !s.external,
    );
    await Promise.all(
      active.map(async (state) => {
        state.intentionalStop = true;
        const pid = state.child?.pid ?? state.pid;
        if (pid) {
          await portProbe.terminatePid(pid, { graceMs: 600 });
        }
        state.child = null;
        state.pid = null;
        state.status = 'stopped';
      }),
    );
    await staticPreview.closeAll();
  }

  return {
    getProjectView,
    getMultiRootProjectView,
    buildMultiRootEntries,
    resolveMultiRootTarget,
    controlMultiRootScope,
    startService,
    stopService,
    restartService,
    startAllServices,
    stopAllServices,
    runDelivery,
    runDeliveryAction,
    getTailOutput,
    getTailLines,
    controlScope,
    getRuntimeSnapshot,
    getGlobalRunning,
    stopAllGlobal,
    dispose,
  };
}
