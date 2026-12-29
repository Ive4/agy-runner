import {
  computeProjectId,
  normalizeWorkspacePath,
  readJsonFile,
  resolveDataDir,
  resolveUiPrefsPath,
  writeJsonAtomic,
} from './paths.mjs';

export function makeItemPrefKey(repoId, itemId) {
  return repoId ? `${repoId}:${itemId}` : itemId;
}

function dedupeStrings(values) {
  if (!Array.isArray(values)) return [];
  const seen = new Set();
  const out = [];
  for (const val of values) {
    if (typeof val !== 'string') continue;
    const trimmed = val.trim();
    if (!trimmed || seen.has(trimmed)) continue;
    seen.add(trimmed);
    out.push(trimmed);
  }
  return out;
}

function normalizePtFilter(value) {
  if (value === 'service' || value === 'delivery') return value;
  return null;
}

function deriveDefaults(project) {
  const hiddenRepos = dedupeStrings(
    (Array.isArray(project?.repos) ? project.repos : [])
      .filter((r) => r && r.defaultHidden)
      .map((r) => r.id),
  );
  const startupExcludedItems = dedupeStrings(
    (Array.isArray(project?.services) ? project.services : [])
      .filter((s) => s && s.autoStart === false)
      .map((s) => makeItemPrefKey(s.repo, s.id)),
  );
  return {
    schemaVersion: 1,
    updatedAt: null,
    collapsedRepos: [],
    hiddenRepos,
    hiddenItems: [],
    startupExcludedItems,
    ptFilter: null,
  };
}

function removeValues(list, toRemove) {
  const removeSet = new Set(dedupeStrings(toRemove));
  if (removeSet.size === 0) return list;
  return list.filter((entry) => !removeSet.has(entry));
}

function addValues(list, toAdd) {
  return dedupeStrings([...list, ...dedupeStrings(toAdd)]);
}

function resolveCanonicalAutoStartKey(rawKey, project) {
  if (rawKey.includes(':')) return rawKey;
  const services = Array.isArray(project?.services) ? project.services : [];
  const matches = services.filter((s) => s && s.id === rawKey);
  if (matches.length === 1 && matches[0].repo) {
    return makeItemPrefKey(matches[0].repo, matches[0].id);
  }
  return rawKey;
}

function removeAutoStartKey(list, rawKey, project) {
  const isScoped = rawKey.includes(':');
  const services = Array.isArray(project?.services) ? project.services : [];
  let bareIdForScoped = null;
  if (isScoped) {
    const colonIdx = rawKey.indexOf(':');
    const repoPart = rawKey.slice(0, colonIdx);
    const idPart = rawKey.slice(colonIdx + 1);
    const matches = services.filter((s) => s && s.id === idPart);
    if (matches.length === 1 && matches[0].repo === repoPart) {
      bareIdForScoped = idPart;
    }
  }
  return list.filter((entry) => {
    if (entry === rawKey) return false;
    if (!isScoped && entry.endsWith(`:${rawKey}`)) return false;
    if (bareIdForScoped && entry === bareIdForScoped) return false;
    return true;
  });
}

export function createUiPrefsStore({ dataDir = resolveDataDir() } = {}) {
  function getPrefsPath(workspacePath) {
    const normalized = normalizeWorkspacePath(workspacePath);
    if (!normalized) return '';
    return resolveUiPrefsPath(dataDir, computeProjectId(normalized));
  }

  function getPrefsByProjectId(projectId, project = null) {
    const defaults = deriveDefaults(project);
    if (!projectId || typeof projectId !== 'string') return defaults;
    const filePath = resolveUiPrefsPath(dataDir, projectId);

    const saved = readJsonFile(filePath, null);
    if (!saved || typeof saved !== 'object' || Array.isArray(saved)) {
      return defaults;
    }

    return {
      schemaVersion: 1,
      updatedAt: typeof saved.updatedAt === 'string' ? saved.updatedAt : null,
      collapsedRepos: Array.isArray(saved.collapsedRepos)
        ? dedupeStrings(saved.collapsedRepos)
        : defaults.collapsedRepos,
      hiddenRepos: Array.isArray(saved.hiddenRepos)
        ? dedupeStrings(saved.hiddenRepos)
        : defaults.hiddenRepos,
      hiddenItems: Array.isArray(saved.hiddenItems)
        ? dedupeStrings(saved.hiddenItems)
        : defaults.hiddenItems,
      startupExcludedItems: Array.isArray(saved.startupExcludedItems)
        ? dedupeStrings(saved.startupExcludedItems)
        : defaults.startupExcludedItems,
      ptFilter: 'ptFilter' in saved ? normalizePtFilter(saved.ptFilter) : defaults.ptFilter,
    };
  }

  function getPrefs(workspacePath, project = null) {
    const filePath = getPrefsPath(workspacePath);
    if (!filePath) return deriveDefaults(project);
    return getPrefsByProjectId(computeProjectId(workspacePath), project);
  }

  function updatePrefsByProjectId(projectId, patch = {}, project = null) {
    if (!projectId || typeof projectId !== 'string') {
      throw new Error('projectId is required');
    }
    const filePath = resolveUiPrefsPath(dataDir, projectId);
    const safePatch = patch && typeof patch === 'object' && !Array.isArray(patch) ? patch : {};
    const current = safePatch.reset === true ? deriveDefaults(project) : getPrefsByProjectId(projectId, project);

    let collapsedRepos = [...current.collapsedRepos];
    let hiddenRepos = [...current.hiddenRepos];
    let hiddenItems = [...current.hiddenItems];
    let startupExcludedItems = [...current.startupExcludedItems];
    let ptFilter = current.ptFilter;

    if (Array.isArray(safePatch.collapsedRepos)) {
      collapsedRepos = dedupeStrings(safePatch.collapsedRepos);
    }
    if (Array.isArray(safePatch.hiddenRepos)) {
      hiddenRepos = dedupeStrings(safePatch.hiddenRepos);
    }
    if (Array.isArray(safePatch.hiddenItems)) {
      hiddenItems = dedupeStrings(safePatch.hiddenItems);
    }
    if (Array.isArray(safePatch.startupExcludedItems)) {
      startupExcludedItems = dedupeStrings(safePatch.startupExcludedItems);
    }
    if ('ptFilter' in safePatch) {
      ptFilter = normalizePtFilter(safePatch.ptFilter);
    }

    if (Array.isArray(safePatch.onlyRepos)) {
      const keepSet = new Set(dedupeStrings(safePatch.onlyRepos));
      const allRepoIds = dedupeStrings(
        (Array.isArray(project?.repos) ? project.repos : []).map((r) => r?.id),
      );
      if (allRepoIds.length > 0) {
        hiddenRepos = allRepoIds.filter((id) => !keepSet.has(id));
      } else {
        hiddenRepos = hiddenRepos.filter((id) => !keepSet.has(id));
      }
    }
    if (Array.isArray(safePatch.showRepos)) {
      hiddenRepos = removeValues(hiddenRepos, safePatch.showRepos);
    }
    if (Array.isArray(safePatch.hideRepos)) {
      hiddenRepos = addValues(hiddenRepos, safePatch.hideRepos);
    }
    if (Array.isArray(safePatch.collapseRepos)) {
      collapsedRepos = addValues(collapsedRepos, safePatch.collapseRepos);
    }
    if (Array.isArray(safePatch.expandRepos)) {
      collapsedRepos = removeValues(collapsedRepos, safePatch.expandRepos);
    }
    if (Array.isArray(safePatch.hideItems)) {
      hiddenItems = addValues(hiddenItems, safePatch.hideItems);
    }
    if (Array.isArray(safePatch.showItems)) {
      hiddenItems = removeValues(hiddenItems, safePatch.showItems);
    }
    if (safePatch.setAutoStart && typeof safePatch.setAutoStart === 'object' && !Array.isArray(safePatch.setAutoStart)) {
      for (const [rawKey, enabled] of Object.entries(safePatch.setAutoStart)) {
        const key = typeof rawKey === 'string' ? rawKey.trim() : '';
        if (!key) continue;
        if (enabled === false) {
          const canonical = resolveCanonicalAutoStartKey(key, project);
          startupExcludedItems = addValues(startupExcludedItems, [canonical]);
        } else if (enabled === true) {
          startupExcludedItems = removeAutoStartKey(startupExcludedItems, key, project);
        }
      }
    }

    const next = {
      schemaVersion: 1,
      updatedAt: new Date().toISOString(),
      collapsedRepos,
      hiddenRepos,
      hiddenItems,
      startupExcludedItems,
      ptFilter,
    };
    writeJsonAtomic(filePath, next);
    return next;
  }

  function updatePrefs(workspacePath, patch = {}, project = null) {
    const normalized = normalizeWorkspacePath(workspacePath);
    if (!normalized) {
      throw new Error('workspacePath is required');
    }
    return updatePrefsByProjectId(computeProjectId(normalized), patch, project);
  }

  return {
    dataDir,
    getPrefs,
    updatePrefs,
    getPrefsByProjectId,
    updatePrefsByProjectId,
  };
}
