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

export function normalizeWorkspacePath(uriOrPath) {
  if (typeof uriOrPath !== 'string' || uriOrPath.trim().length === 0) {
    return '';
  }
  let target = uriOrPath.trim();
  if (target.startsWith('file://')) {
    target = fileURLToPath(target);
  }
  let resolved = path.resolve(target);
  try {
    if (fs.existsSync(resolved)) {
      resolved = fs.realpathSync(resolved);
    }
  } catch {
    // Keep path.resolve result if realpath fails (e.g., broken symlink or permissions).
  }
  if (resolved.length > 1) {
    resolved = resolved.replace(/\/+$/, '');
    if (resolved.length === 0) {
      resolved = '/';
    }
  }
  return resolved;
}

export function computeProjectId(workspacePath) {
  const normalized = normalizeWorkspacePath(workspacePath);
  return crypto.createHash('sha1').update(normalized).digest('hex').slice(0, 12);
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
  const resolved = path.resolve(filePath);
  try {
    if (fs.existsSync(resolved)) {
      return fs.realpathSync(resolved);
    }
  } catch {
    // Ignore realpath failure.
  }
  return resolved.length > 1 ? resolved.replace(/\/+$/, '') : resolved;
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
