import fs from 'node:fs';
import path from 'node:path';
import {
  computeProjectId,
  normalizeWorkspacePath,
  readJsonFile,
  resolveDataDir,
  resolveGitCommonDir,
  resolveGitInfo,
  resolveProjectConfigPath,
  writeJsonAtomic,
} from './paths.mjs';

function normalizeKind(kind) {
  if (kind === 'service' || kind === 'services') return 'service';
  if (kind === 'delivery' || kind === 'deliveries') return 'delivery';
  throw new Error(`Unsupported item kind: ${String(kind)}`);
}

function isValidPortableConfig(data) {
  if (!data || typeof data !== 'object' || Array.isArray(data)) {
    return false;
  }
  return (
    data.schemaVersion !== undefined
    || Array.isArray(data.services)
    || Array.isArray(data.deliveries)
  );
}

function readPortableConfig(workspacePath) {
  const configPath = resolveProjectConfigPath(workspacePath);
  if (!configPath) return null;
  const data = readJsonFile(configPath, null);
  if (!isValidPortableConfig(data)) {
    return null;
  }
  let mtimeIso = null;
  try {
    mtimeIso = fs.statSync(configPath).mtime.toISOString();
  } catch {
    mtimeIso = null;
  }
  return {
    configPath,
    displayName: typeof data.displayName === 'string' && data.displayName.trim()
      ? data.displayName.trim()
      : path.basename(workspacePath) || workspacePath,
    services: Array.isArray(data.services) ? data.services : [],
    deliveries: Array.isArray(data.deliveries) ? data.deliveries : [],
    updatedAt: mtimeIso || (typeof data.updatedAt === 'string' ? data.updatedAt : new Date().toISOString()),
  };
}

function buildPortablePayload({ displayName, services, deliveries }) {
  return {
    schemaVersion: 1,
    displayName,
    services: Array.isArray(services) ? services : [],
    deliveries: Array.isArray(deliveries) ? deliveries : [],
  };
}

export function createRegistryStore({ dataDir = resolveDataDir() } = {}) {
  const projectsDir = path.join(dataDir, 'projects');

  function projectFilePath(projectId) {
    return path.join(projectsDir, `${projectId}.json`);
  }

  function listProjects() {
    let entries;
    try {
      entries = fs.readdirSync(projectsDir, { withFileTypes: true });
    } catch {
      return [];
    }
    const projects = [];
    for (const entry of entries) {
      if (!entry.isFile() || !entry.name.endsWith('.json')) continue;
      const data = readJsonFile(path.join(projectsDir, entry.name), null);
      if (data && typeof data === 'object' && data.projectId && data.workspacePath) {
        projects.push(data);
      }
    }
    projects.sort((a, b) => String(b.updatedAt || '').localeCompare(String(a.updatedAt || '')));
    return projects;
  }

  function getProject(workspacePath) {
    const normalized = normalizeWorkspacePath(workspacePath);
    if (!normalized) return null;

    const projectId = computeProjectId(normalized);
    const gitInfo = resolveGitInfo(normalized);

    // 1. Highest priority: portable workspace config (.agents/agy-runner.json)
    const portable = readPortableConfig(normalized);
    if (portable) {
      return {
        projectId,
        workspacePath: normalized,
        gitCommonDir: gitInfo.gitCommonDir || null,
        displayName: portable.displayName,
        updatedAt: portable.updatedAt,
        services: portable.services,
        deliveries: portable.deliveries,
        gitBranch: gitInfo.branch,
        isWorktree: gitInfo.isWorktree,
        inheritedFrom: null,
        inheritedName: null,
        configPath: portable.configPath,
        configSource: 'workspace',
      };
    }

    // 2. Second priority: local plugin_data cache (legacy projects without workspace config)
    const cachePath = projectFilePath(projectId);
    const exact = readJsonFile(cachePath, null);
    if (exact) {
      return {
        ...exact,
        projectId,
        workspacePath: normalized,
        gitCommonDir: gitInfo.gitCommonDir || exact.gitCommonDir || null,
        gitBranch: gitInfo.branch,
        isWorktree: gitInfo.isWorktree,
        inheritedFrom: null,
        inheritedName: null,
        configPath: cachePath,
        configSource: 'local-cache',
      };
    }

    // 3. Third priority: Git Worktree auto-inheritance
    if (gitInfo.gitCommonDir) {
      // 3a. Direct check on main repo root .agents/agy-runner.json (works even with empty plugin_data)
      if (path.basename(gitInfo.gitCommonDir) === '.git') {
        const mainRepoRoot = normalizeWorkspacePath(path.dirname(gitInfo.gitCommonDir));
        if (mainRepoRoot && mainRepoRoot !== normalized) {
          const mainPortable = readPortableConfig(mainRepoRoot);
          if (mainPortable) {
            return {
              projectId,
              workspacePath: normalized,
              gitCommonDir: gitInfo.gitCommonDir,
              displayName: mainPortable.displayName,
              updatedAt: mainPortable.updatedAt,
              services: mainPortable.services,
              deliveries: mainPortable.deliveries,
              gitBranch: gitInfo.branch,
              isWorktree: gitInfo.isWorktree,
              inheritedFrom: mainRepoRoot,
              inheritedName: mainPortable.displayName,
              configPath: mainPortable.configPath,
              configSource: 'inherited',
            };
          }
        }
      }

      // 3b. Fallback to registered projects sharing the same gitCommonDir
      const candidates = listProjects();
      const source = candidates.find((proj) => {
        if (proj.gitCommonDir && proj.gitCommonDir === gitInfo.gitCommonDir) {
          return true;
        }
        const resolved = resolveGitCommonDir(proj.workspacePath);
        return Boolean(resolved && resolved === gitInfo.gitCommonDir);
      });

      if (source) {
        const sourcePortable = readPortableConfig(source.workspacePath);
        const displayName = sourcePortable?.displayName ?? source.displayName;
        const services = sourcePortable?.services ?? (Array.isArray(source.services) ? source.services : []);
        const deliveries = sourcePortable?.deliveries ?? (Array.isArray(source.deliveries) ? source.deliveries : []);
        const updatedAt = sourcePortable?.updatedAt ?? source.updatedAt;
        const configPath = sourcePortable?.configPath ?? projectFilePath(source.projectId);

        return {
          ...source,
          projectId,
          workspacePath: normalized,
          gitCommonDir: gitInfo.gitCommonDir,
          displayName,
          updatedAt,
          services,
          deliveries,
          gitBranch: gitInfo.branch,
          isWorktree: gitInfo.isWorktree,
          inheritedFrom: source.workspacePath,
          inheritedName: displayName,
          configPath,
          configSource: 'inherited',
        };
      }
    }

    return null;
  }

  function persistWorkspaceAndCache({ normalized, projectId, gitInfo, displayName, services, deliveries }) {
    const configPath = resolveProjectConfigPath(normalized);
    const portablePayload = buildPortablePayload({ displayName, services, deliveries });
    writeJsonAtomic(configPath, portablePayload);

    const record = {
      projectId,
      workspacePath: normalized,
      ...(gitInfo.gitCommonDir ? { gitCommonDir: gitInfo.gitCommonDir } : {}),
      displayName: portablePayload.displayName,
      updatedAt: new Date().toISOString(),
      services: portablePayload.services,
      deliveries: portablePayload.deliveries,
    };
    writeJsonAtomic(projectFilePath(projectId), record);

    return {
      ...record,
      gitCommonDir: gitInfo.gitCommonDir || null,
      gitBranch: gitInfo.branch,
      isWorktree: gitInfo.isWorktree,
      inheritedFrom: null,
      inheritedName: null,
      configPath,
      configSource: 'workspace',
    };
  }

  function registerProject({ workspacePath, displayName, services = [], deliveries = [] }) {
    const normalized = normalizeWorkspacePath(workspacePath);
    if (!normalized) {
      throw new Error('workspacePath is required');
    }
    const projectId = computeProjectId(normalized);
    const gitInfo = resolveGitInfo(normalized);

    return persistWorkspaceAndCache({
      normalized,
      projectId,
      gitInfo,
      displayName: displayName || path.basename(normalized) || normalized,
      services,
      deliveries,
    });
  }

  function upsertItem({ workspacePath, kind, item }) {
    const normalized = normalizeWorkspacePath(workspacePath);
    if (!normalized) {
      throw new Error('workspacePath is required');
    }
    const normalizedKind = normalizeKind(kind);
    if (!item || typeof item !== 'object' || !item.id) {
      throw new Error('item with a valid id is required');
    }

    const projectId = computeProjectId(normalized);
    const gitInfo = resolveGitInfo(normalized);
    const existingPortable = readPortableConfig(normalized);
    const existingExact = existingPortable || readJsonFile(projectFilePath(projectId), null);
    const fallbackView = existingExact || getProject(normalized);

    const displayName = fallbackView?.displayName || path.basename(normalized) || normalized;
    const services = Array.isArray(fallbackView?.services) ? [...fallbackView.services] : [];
    const deliveries = Array.isArray(fallbackView?.deliveries) ? [...fallbackView.deliveries] : [];

    const list = normalizedKind === 'service' ? services : deliveries;
    const idx = list.findIndex((entry) => entry.id === item.id);
    if (idx >= 0) {
      list[idx] = { ...list[idx], ...item };
    } else {
      list.push(item);
    }

    return persistWorkspaceAndCache({
      normalized,
      projectId,
      gitInfo,
      displayName,
      services,
      deliveries,
    });
  }

  function removeItem({ workspacePath, itemId }) {
    const normalized = normalizeWorkspacePath(workspacePath);
    if (!normalized) {
      throw new Error('workspacePath is required');
    }
    const projectId = computeProjectId(normalized);
    const existing = readPortableConfig(normalized) || readJsonFile(projectFilePath(projectId), null);
    if (!existing) {
      return null;
    }

    const gitInfo = resolveGitInfo(normalized);
    const services = (Array.isArray(existing.services) ? existing.services : []).filter(
      (entry) => entry.id !== itemId,
    );
    const deliveries = (Array.isArray(existing.deliveries) ? existing.deliveries : []).filter(
      (entry) => entry.id !== itemId,
    );

    return persistWorkspaceAndCache({
      normalized,
      projectId,
      gitInfo,
      displayName: existing.displayName || path.basename(normalized) || normalized,
      services,
      deliveries,
    });
  }

  return {
    dataDir,
    getProject,
    registerProject,
    upsertItem,
    removeItem,
    listProjects,
  };
}
