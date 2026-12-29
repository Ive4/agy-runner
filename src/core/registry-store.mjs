import fs from 'node:fs';
import path from 'node:path';
import {
  computeProjectId,
  discoverChildGitRepos,
  isPathEqual,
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
    || Array.isArray(data.repos)
    || Array.isArray(data.services)
    || Array.isArray(data.deliveries)
  );
}

function normalizeRepos(repos) {
  if (!Array.isArray(repos)) return [];
  return repos
    .filter((r) => r && typeof r === 'object' && typeof r.id === 'string' && r.id.trim())
    .map((r) => {
      const id = r.id.trim();
      const entry = {
        id,
        name: typeof r.name === 'string' && r.name.trim() ? r.name.trim() : id,
        path: typeof r.path === 'string' && r.path.trim() ? r.path.trim() : id,
      };
      if (r.defaultHidden === true) {
        entry.defaultHidden = true;
      } else if (r.defaultHidden === false) {
        entry.defaultHidden = false;
      }
      return entry;
    });
}

function enrichRepos(workspacePath, repos) {
  const normalized = normalizeRepos(repos);
  if (normalized.length === 0) return [];
  return normalized.map((repo) => {
    const repoDir = path.resolve(workspacePath, repo.path || repo.id);
    const gitInfo = resolveGitInfo(repoDir);
    return {
      ...repo,
      branch: gitInfo.branch,
      isWorktree: gitInfo.isWorktree,
    };
  });
}

function joinChildCwd(subDir, cwd) {
  if (typeof cwd === 'string' && path.isAbsolute(cwd)) {
    return cwd;
  }
  return path.posix.join(subDir, cwd || '.');
}

function stripChildCwdPrefix(subDir, cwd) {
  if (typeof cwd !== 'string' || !cwd.trim()) return undefined;
  if (path.isAbsolute(cwd)) return cwd;
  const normSub = subDir.replace(/\\/g, '/').replace(/\/+$/, '').replace(/^\.\//, '');
  const normCwd = cwd.replace(/\\/g, '/').replace(/^\.\//, '').replace(/\/+$/, '');
  if (normCwd === normSub || normCwd === '.') return '.';
  const prefix = `${normSub}/`;
  if (normCwd.startsWith(prefix)) {
    const rest = normCwd.slice(prefix.length);
    return rest || '.';
  }
  return cwd;
}

function isPathInside(rootDir, targetDir) {
  const rel = path.relative(rootDir, targetDir);
  return rel === '' || (!rel.startsWith('..') && !path.isAbsolute(rel));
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
  const repos = normalizeRepos(data.repos);
  return {
    configPath,
    displayName: typeof data.displayName === 'string' && data.displayName.trim()
      ? data.displayName.trim()
      : path.basename(workspacePath) || workspacePath,
    ...(repos.length > 0 ? { repos } : {}),
    services: Array.isArray(data.services) ? data.services : [],
    deliveries: Array.isArray(data.deliveries) ? data.deliveries : [],
    updatedAt: mtimeIso || (typeof data.updatedAt === 'string' ? data.updatedAt : new Date().toISOString()),
  };
}

function buildPortablePayload({ displayName, repos, services, deliveries }) {
  const normalizedRepos = normalizeRepos(repos);
  return {
    schemaVersion: 1,
    displayName,
    ...(normalizedRepos.length > 0 ? { repos: normalizedRepos } : {}),
    services: Array.isArray(services) ? services : [],
    deliveries: Array.isArray(deliveries) ? deliveries : [],
  };
}

function discoverMultiRepoProject(workspacePath, projectId, gitInfo) {
  let entries;
  try {
    entries = fs.readdirSync(workspacePath, { withFileTypes: true });
  } catch {
    return null;
  }

  const subDirs = entries
    .filter((entry) => {
      if (!entry.isDirectory() && !entry.isSymbolicLink()) return false;
      const name = entry.name;
      if (!name || name.startsWith('.') || name === 'node_modules' || name === '.git') return false;
      return true;
    })
    .map((entry) => entry.name)
    .sort((a, b) => a.localeCompare(b));

  const children = [];
  for (const subDir of subDirs) {
    const childRoot = path.join(workspacePath, subDir);
    try {
      if (!fs.statSync(childRoot).isDirectory()) continue;
    } catch {
      continue;
    }
    const portable = readPortableConfig(childRoot);
    if (!portable) continue;
    const childGit = resolveGitInfo(childRoot);
    children.push({ subDir, portable, childGit });
  }

  const hasRootGit = fs.existsSync(path.join(workspacePath, '.git'));
  const qualifies = children.length >= 2 || (!hasRootGit && children.length >= 1);
  if (!qualifies) return null;

  const idCounts = new Map();
  for (const { portable } of children) {
    for (const item of [...portable.services, ...portable.deliveries]) {
      if (!item || typeof item.id !== 'string' || !item.id) continue;
      idCounts.set(item.id, (idCounts.get(item.id) || 0) + 1);
    }
  }

  const repos = [];
  const configuredIds = new Set();
  const services = [];
  const deliveries = [];
  let latestUpdatedAt = '';

  for (const { subDir, portable, childGit } of children) {
    configuredIds.add(subDir);
    if (portable.updatedAt && String(portable.updatedAt) > latestUpdatedAt) {
      latestUpdatedAt = String(portable.updatedAt);
    }
    repos.push({
      id: subDir,
      name: portable.displayName || subDir,
      path: subDir,
      workspacePath: normalizeWorkspacePath(path.join(workspacePath, subDir)),
      branch: childGit.branch,
      isWorktree: childGit.isWorktree,
    });

    const childServiceIdMap = new Map();
    for (const svc of portable.services) {
      if (!svc || typeof svc !== 'object') continue;
      const resolvedId = idCounts.get(svc.id) > 1 ? `${subDir}:${svc.id}` : svc.id;
      if (typeof svc.id === 'string' && svc.id) {
        childServiceIdMap.set(svc.id, resolvedId);
      }
    }

    for (const svc of portable.services) {
      if (!svc || typeof svc !== 'object') continue;
      const resolvedId = idCounts.get(svc.id) > 1 ? `${subDir}:${svc.id}` : svc.id;
      const nextSvc = {
        ...svc,
        id: resolvedId,
        repo: subDir,
        cwd: joinChildCwd(subDir, svc.cwd),
      };
      if (Array.isArray(svc.dependsOn)) {
        nextSvc.dependsOn = svc.dependsOn.map((depId) => childServiceIdMap.get(depId) || depId);
      }
      services.push(nextSvc);
    }

    for (const del of portable.deliveries) {
      if (!del || typeof del !== 'object') continue;
      const resolvedId = idCounts.get(del.id) > 1 ? `${subDir}:${del.id}` : del.id;
      deliveries.push({
        ...del,
        id: resolvedId,
        repo: subDir,
        cwd: joinChildCwd(subDir, del.cwd),
      });
    }
  }

  if (!hasRootGit) {
    const childGitRepos = discoverChildGitRepos(workspacePath);
    for (const gitRepo of childGitRepos) {
      if (configuredIds.has(gitRepo.id)) continue;
      repos.push({
        id: gitRepo.id,
        name: gitRepo.name,
        path: gitRepo.path,
        workspacePath: gitRepo.workspacePath,
        branch: gitRepo.branch,
        isWorktree: gitRepo.isWorktree,
        unregistered: true,
      });
    }
    repos.sort((a, b) => a.id.localeCompare(b.id));
  }

  return {
    projectId,
    workspacePath,
    gitCommonDir: gitInfo.gitCommonDir || null,
    displayName: path.basename(workspacePath) || workspacePath,
    updatedAt: latestUpdatedAt || new Date().toISOString(),
    repos,
    services,
    deliveries,
    gitBranch: gitInfo.branch,
    isWorktree: gitInfo.isWorktree,
    inheritedFrom: null,
    inheritedName: null,
    configPath: null,
    configSource: 'multi-repo-discovered',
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
      const enrichedRepos = portable.repos ? enrichRepos(normalized, portable.repos) : [];
      return {
        projectId,
        workspacePath: normalized,
        gitCommonDir: gitInfo.gitCommonDir || null,
        displayName: portable.displayName,
        updatedAt: portable.updatedAt,
        ...(enrichedRepos.length > 0 ? { repos: enrichedRepos } : {}),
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
    let exact = readJsonFile(cachePath, null);
    let exactCachePath = cachePath;
    if (!exact && process.platform === 'win32') {
      const legacyMatch = listProjects().find((proj) => (
        proj?.workspacePath && isPathEqual(normalizeWorkspacePath(proj.workspacePath), normalized)
      ));
      if (legacyMatch) {
        exact = legacyMatch;
        exactCachePath = projectFilePath(legacyMatch.projectId);
      }
    }
    if (exact) {
      const exactRepos = Array.isArray(exact.repos) && exact.repos.length > 0
        ? enrichRepos(normalized, exact.repos)
        : [];
      return {
        ...exact,
        projectId,
        workspacePath: normalized,
        gitCommonDir: gitInfo.gitCommonDir || exact.gitCommonDir || null,
        ...(exactRepos.length > 0 ? { repos: exactRepos } : {}),
        gitBranch: gitInfo.branch,
        isWorktree: gitInfo.isWorktree,
        inheritedFrom: null,
        inheritedName: null,
        configPath: exactCachePath,
        configSource: 'local-cache',
      };
    }

    // 3. Auto-discover multi-repo workspaces when root has no .git (never shadows worktree inheritance)
    const hasRootGit = fs.existsSync(path.join(normalized, '.git'));
    if (!hasRootGit) {
      const discovered = discoverMultiRepoProject(normalized, projectId, gitInfo);
      if (discovered) {
        return discovered;
      }
    }

    // 4. Git Worktree auto-inheritance
    if (gitInfo.gitCommonDir) {
      // 4a. Direct check on main repo root .agents/agy-runner.json (works even with empty plugin_data)
      if (path.basename(gitInfo.gitCommonDir) === '.git') {
        const mainRepoRoot = normalizeWorkspacePath(path.dirname(gitInfo.gitCommonDir));
        if (mainRepoRoot && mainRepoRoot !== normalized) {
          const mainPortable = readPortableConfig(mainRepoRoot);
          if (mainPortable) {
            const enrichedRepos = mainPortable.repos ? enrichRepos(normalized, mainPortable.repos) : [];
            return {
              projectId,
              workspacePath: normalized,
              gitCommonDir: gitInfo.gitCommonDir,
              displayName: mainPortable.displayName,
              updatedAt: mainPortable.updatedAt,
              ...(enrichedRepos.length > 0 ? { repos: enrichedRepos } : {}),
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

      // 4b. Fallback to registered projects sharing the same gitCommonDir
      const candidates = listProjects();
      const source = candidates.find((proj) => {
        if (proj.gitCommonDir && isPathEqual(normalizeWorkspacePath(proj.gitCommonDir), gitInfo.gitCommonDir)) {
          return true;
        }
        const resolved = resolveGitCommonDir(proj.workspacePath);
        return Boolean(resolved && isPathEqual(resolved, gitInfo.gitCommonDir));
      });

      if (source) {
        const sourcePortable = readPortableConfig(source.workspacePath);
        const displayName = sourcePortable?.displayName ?? source.displayName;
        const sourceRepos = sourcePortable?.repos ?? (Array.isArray(source.repos) ? source.repos : []);
        const enrichedRepos = sourceRepos.length > 0 ? enrichRepos(normalized, sourceRepos) : [];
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
          ...(enrichedRepos.length > 0 ? { repos: enrichedRepos } : {}),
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

    // 5. Multi-repo discovery inside a non-inheriting Git root (>= 2 child configs)
    if (hasRootGit) {
      const discovered = discoverMultiRepoProject(normalized, projectId, gitInfo);
      if (discovered) {
        return discovered;
      }
    }

    return null;
  }

  function persistWorkspaceAndCache({ normalized, projectId, gitInfo, displayName, repos, services, deliveries }) {
    const configPath = resolveProjectConfigPath(normalized);
    const portablePayload = buildPortablePayload({ displayName, repos, services, deliveries });
    writeJsonAtomic(configPath, portablePayload);

    const record = {
      projectId,
      workspacePath: normalized,
      ...(gitInfo.gitCommonDir ? { gitCommonDir: gitInfo.gitCommonDir } : {}),
      displayName: portablePayload.displayName,
      updatedAt: new Date().toISOString(),
      ...(portablePayload.repos ? { repos: portablePayload.repos } : {}),
      services: portablePayload.services,
      deliveries: portablePayload.deliveries,
    };
    writeJsonAtomic(projectFilePath(projectId), record);

    const enrichedRepos = portablePayload.repos ? enrichRepos(normalized, portablePayload.repos) : [];
    return {
      ...record,
      ...(enrichedRepos.length > 0 ? { repos: enrichedRepos } : {}),
      gitCommonDir: gitInfo.gitCommonDir || null,
      gitBranch: gitInfo.branch,
      isWorktree: gitInfo.isWorktree,
      inheritedFrom: null,
      inheritedName: null,
      configPath,
      configSource: 'workspace',
    };
  }

  function registerProject({ workspacePath, displayName, repos, services = [], deliveries = [] }) {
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
      repos,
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

    if (!existingPortable && fallbackView?.configSource === 'multi-repo-discovered') {
      const currentList = normalizedKind === 'service' ? fallbackView.services : fallbackView.deliveries;
      const existingDiscovered = (Array.isArray(currentList) ? currentList : []).find((entry) => entry.id === item.id);
      const targetRepo = (typeof item.repo === 'string' && item.repo.trim())
        ? item.repo.trim()
        : (typeof existingDiscovered?.repo === 'string' && existingDiscovered.repo.trim()
          ? existingDiscovered.repo.trim()
          : null);

      if (targetRepo) {
        const childRoot = path.resolve(normalized, targetRepo);
        if (isPathInside(normalized, childRoot) && childRoot !== normalized) {
          const childPortable = readPortableConfig(childRoot);
          if (childPortable) {
            const childServices = [...childPortable.services];
            const childDeliveries = [...childPortable.deliveries];
            const childList = normalizedKind === 'service' ? childServices : childDeliveries;

            const repoPrefix = `${targetRepo}:`;
            const rawId = item.id.startsWith(repoPrefix) ? item.id.slice(repoPrefix.length) : item.id;
            const cleanedItem = { ...item, id: rawId };
            if (cleanedItem.repo === targetRepo) {
              delete cleanedItem.repo;
            }
            const idx = childList.findIndex((entry) => entry.id === rawId);
            if ('cwd' in item && item.cwd !== undefined) {
              const strippedCwd = stripChildCwdPrefix(targetRepo, item.cwd);
              if (strippedCwd === '.' && idx >= 0 && childList[idx].cwd === undefined) {
                delete cleanedItem.cwd;
              } else if (strippedCwd !== undefined) {
                cleanedItem.cwd = strippedCwd;
              }
            }

            if (idx >= 0) {
              childList[idx] = { ...childList[idx], ...cleanedItem };
            } else {
              childList.push(cleanedItem);
            }

            writeJsonAtomic(
              childPortable.configPath,
              buildPortablePayload({
                displayName: childPortable.displayName,
                repos: childPortable.repos,
                services: childServices,
                deliveries: childDeliveries,
              }),
            );
            return getProject(normalized);
          }
        }
      }
    }

    const displayName = fallbackView?.displayName || path.basename(normalized) || normalized;
    const repos = normalizeRepos(fallbackView?.repos);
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
      repos,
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
    const repos = normalizeRepos(existing.repos);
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
      repos,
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
