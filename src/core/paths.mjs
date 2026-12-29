import crypto from 'node:crypto';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

export const PROJECT_CONFIG_REL_PATH = path.join('.agents', 'agy-runner.json');

export function resolveDataDir(env = process.env) {
  const configured = env?.AGY_RUNNER_DATA_DIR;
  if (typeof configured === 'string' && configured.trim().length > 0) {
    return path.resolve(configured.trim());
  }
  return path.join(os.homedir(), '.gemini', 'antigravity', 'plugin_data', 'agy-runner');
}

export function resolveDaemonInfoPath(dataDir) {
  return path.join(dataDir, 'daemon.json');
}

export function resolveUiPrefsPath(dataDir, projectId) {
  return path.join(dataDir, 'ui-prefs', `${projectId}.json`);
}

export function resolveProjectConfigPath(workspacePath) {
  const normalized = normalizeWorkspacePath(workspacePath);
  if (!normalized) {
    return '';
  }
  return path.join(normalized, PROJECT_CONFIG_REL_PATH);
}

export function stripTrailingSeparators(filePath, platform = process.platform) {
  if (typeof filePath !== 'string' || filePath.length === 0) {
    return '';
  }
  if (platform === 'win32') {
    if (/^[A-Za-z]:[\\/]+$/.test(filePath)) {
      return `${filePath[0].toUpperCase()}:\\`;
    }
    if (/^[\\/]{2}[^\\/]+[\\/][^\\/]+[\\/]*$/.test(filePath)) {
      return filePath.replace(/[\\/]+$/, '');
    }
    return filePath.replace(/[\\/]+$/, '');
  }
  if (filePath.length > 1) {
    const stripped = filePath.replace(/\/+$/, '');
    return stripped.length === 0 ? '/' : stripped;
  }
  return filePath;
}

function canonicalizePath(resolved, platform = process.platform) {
  let target = resolved;
  try {
    if (fs.existsSync(target)) {
      if (typeof fs.realpathSync.native === 'function') {
        target = fs.realpathSync.native(target);
      } else {
        target = fs.realpathSync(target);
      }
    }
  } catch {
    try {
      if (fs.existsSync(target)) {
        target = fs.realpathSync(target);
      }
    } catch {
      // Keep path.resolve result if realpath fails (e.g., broken symlink or permissions).
    }
  }
  if (platform === 'win32' && /^[a-z]:/.test(target)) {
    target = `${target[0].toUpperCase()}${target.slice(1)}`;
  }
  return stripTrailingSeparators(target, platform);
}

export function isPathEqual(a, b, platform = process.platform) {
  if (typeof a !== 'string' || typeof b !== 'string' || !a || !b) {
    return false;
  }
  const left = stripTrailingSeparators(
    platform === 'win32' ? path.win32.normalize(a) : path.posix.normalize(a),
    platform,
  );
  const right = stripTrailingSeparators(
    platform === 'win32' ? path.win32.normalize(b) : path.posix.normalize(b),
    platform,
  );
  return platform === 'win32' ? left.toLowerCase() === right.toLowerCase() : left === right;
}

export function isPathInsideDir(rootDir, targetDir, platform = process.platform) {
  if (typeof rootDir !== 'string' || typeof targetDir !== 'string' || !rootDir || !targetDir) {
    return false;
  }
  const normRoot = stripTrailingSeparators(
    platform === 'win32' ? path.win32.normalize(rootDir) : path.posix.normalize(rootDir),
    platform,
  );
  const normTarget = stripTrailingSeparators(
    platform === 'win32' ? path.win32.normalize(targetDir) : path.posix.normalize(targetDir),
    platform,
  );
  const left = platform === 'win32' ? normRoot.toLowerCase() : normRoot;
  const right = platform === 'win32' ? normTarget.toLowerCase() : normTarget;
  if (left === right) {
    return true;
  }
  const sep = platform === 'win32' ? '\\' : '/';
  const prefix = left.endsWith(sep) ? left : `${left}${sep}`;
  return right.startsWith(prefix);
}

export function normalizeWorkspacePath(uriOrPath) {
  if (typeof uriOrPath !== 'string' || uriOrPath.trim().length === 0) {
    return '';
  }
  let target = uriOrPath.trim();
  if (target.startsWith('file://')) {
    try {
      target = fileURLToPath(target);
    } catch {
      return '';
    }
  }
  if (process.platform === 'win32' && /^\/[A-Za-z]:(?:[\\/]|$)/.test(target)) {
    target = target.slice(1);
  }
  const resolved = path.resolve(target);
  return canonicalizePath(resolved);
}

export function normalizeWorkspacePaths(rawPaths, fallbackPath = '') {
  const result = [];
  const addUnique = (candidate) => {
    const norm = normalizeWorkspacePath(candidate);
    if (!norm) return;
    if (!result.some((existing) => isPathEqual(existing, norm))) {
      result.push(norm);
    }
  };
  if (typeof fallbackPath === 'string' && fallbackPath.trim()) {
    addUnique(fallbackPath);
  }
  if (Array.isArray(rawPaths)) {
    for (const entry of rawPaths) {
      if (typeof entry === 'string' && entry.trim()) {
        addUnique(entry);
      }
    }
  }
  return result;
}

export function computeProjectId(workspacePath) {
  const normalized = normalizeWorkspacePath(workspacePath);
  return crypto.createHash('sha1').update(normalized).digest('hex').slice(0, 12);
}

export function computeMultiRootProjectId(workspacePaths) {
  const normalizedList = normalizeWorkspacePaths(workspacePaths);
  const keys = normalizedList
    .map((p) => (process.platform === 'win32' ? p.toLowerCase() : p))
    .sort((a, b) => a.localeCompare(b));
  return crypto.createHash('sha1').update(`multi-root:\n${keys.join('\n')}`).digest('hex').slice(0, 12);
}

function parseGitHead(gitDir) {
  try {
    const headPath = path.join(gitDir, 'HEAD');
    const content = fs.readFileSync(headPath, 'utf8').trim();
    if (!content) return null;
    if (content.startsWith('ref:')) {
      const ref = content.slice(4).trim();
      if (ref.startsWith('refs/heads/')) {
        return ref.slice('refs/heads/'.length);
      }
      return ref;
    }
    return content.slice(0, 7);
  } catch {
    return null;
  }
}

function normalizeExistingPath(filePath) {
  return canonicalizePath(path.resolve(filePath));
}

export function resolveGitInfo(workspacePath) {
  const normalized = normalizeWorkspacePath(workspacePath);
  if (!normalized) {
    return { gitCommonDir: null, branch: null, isWorktree: false };
  }

  let currentDir = normalized;
  while (true) {
    const dotGitPath = path.join(currentDir, '.git');
    let stat = null;
    try {
      stat = fs.lstatSync(dotGitPath);
    } catch {
      stat = null;
    }

    if (stat) {
      if (stat.isDirectory()) {
        const gitDir = normalizeExistingPath(dotGitPath);
        let gitCommonDir = gitDir;
        let isWorktree = false;
        const commonDirFile = path.join(gitDir, 'commondir');
        if (fs.existsSync(commonDirFile)) {
          try {
            const rawCommon = fs.readFileSync(commonDirFile, 'utf8').trim();
            if (rawCommon) {
              gitCommonDir = normalizeExistingPath(path.resolve(gitDir, rawCommon));
              isWorktree = gitCommonDir !== gitDir;
            }
          } catch {
            // Fall back to gitDir.
          }
        }
        return {
          gitCommonDir,
          branch: parseGitHead(gitDir),
          isWorktree,
        };
      }

      if (stat.isFile()) {
        try {
          const content = fs.readFileSync(dotGitPath, 'utf8');
          const match = content.match(/^gitdir:\s*(.+)$/m);
          if (!match) {
            return { gitCommonDir: null, branch: null, isWorktree: false };
          }
          const gitDir = normalizeExistingPath(path.resolve(currentDir, match[1].trim()));
          let gitCommonDir = gitDir;
          const commonDirFile = path.join(gitDir, 'commondir');
          if (fs.existsSync(commonDirFile)) {
            const rawCommon = fs.readFileSync(commonDirFile, 'utf8').trim();
            if (rawCommon) {
              gitCommonDir = normalizeExistingPath(path.resolve(gitDir, rawCommon));
            }
          } else if (path.basename(path.dirname(gitDir)) === 'worktrees') {
            gitCommonDir = normalizeExistingPath(path.dirname(path.dirname(gitDir)));
          }
          return {
            gitCommonDir,
            branch: parseGitHead(gitDir),
            isWorktree: gitCommonDir !== gitDir,
          };
        } catch {
          return { gitCommonDir: null, branch: null, isWorktree: false };
        }
      }
    }

    const parent = path.dirname(currentDir);
    if (parent === currentDir) {
      break;
    }
    currentDir = parent;
  }

  return { gitCommonDir: null, branch: null, isWorktree: false };
}

export function resolveGitCommonDir(workspacePath) {
  return resolveGitInfo(workspacePath).gitCommonDir;
}

export function discoverChildGitRepos(workspacePath) {
  const normalized = normalizeWorkspacePath(workspacePath);
  if (!normalized) return [];
  let entries;
  try {
    entries = fs.readdirSync(normalized, { withFileTypes: true });
  } catch {
    return [];
  }
  const repos = [];
  for (const entry of entries) {
    if (!entry.isDirectory() && !entry.isSymbolicLink()) continue;
    const name = entry.name;
    if (!name || name.startsWith('.') || name === 'node_modules' || name === '.git') continue;
    const childRoot = path.join(normalized, name);
    try {
      if (!fs.statSync(childRoot).isDirectory()) continue;
    } catch {
      continue;
    }
    if (!fs.existsSync(path.join(childRoot, '.git'))) continue;
    const gitInfo = resolveGitInfo(childRoot);
    repos.push({
      id: name,
      name,
      path: name,
      workspacePath: normalizeWorkspacePath(childRoot),
      branch: gitInfo.branch,
      isWorktree: gitInfo.isWorktree,
    });
  }
  repos.sort((a, b) => a.id.localeCompare(b.id));
  return repos;
}

export function readJsonFile(filePath, fallback = null) {
  try {
    const raw = fs.readFileSync(filePath, 'utf8');
    return JSON.parse(raw);
  } catch {
    return fallback;
  }
}

export function writeJsonAtomic(filePath, data, mode = 0o644) {
  const dir = path.dirname(filePath);
  fs.mkdirSync(dir, { recursive: true });
  const suffix = `${process.pid}.${Date.now()}.${crypto.randomBytes(4).toString('hex')}`;
  const tmpPath = `${filePath}.${suffix}.tmp`;
  const payload = `${JSON.stringify(data, null, 2)}\n`;
  try {
    fs.writeFileSync(tmpPath, payload, { encoding: 'utf8', mode });
    fs.chmodSync(tmpPath, mode);
    fs.renameSync(tmpPath, filePath);
  } catch (err) {
    try {
      fs.rmSync(tmpPath, { force: true });
    } catch {
      // Ignore cleanup errors.
    }
    throw err;
  }
}
