import { execFile, spawn } from 'node:child_process';
import fs from 'node:fs';
import path from 'node:path';

export function formatBytes(bytes) {
  if (!Number.isFinite(bytes) || bytes <= 0) return '0 B';
  if (bytes < 1024) return `${Math.round(bytes)} B`;
  const units = ['KB', 'MB', 'GB', 'TB'];
  let value = bytes / 1024;
  let unitIdx = 0;
  while (value >= 1024 && unitIdx < units.length - 1) {
    value /= 1024;
    unitIdx += 1;
  }
  const decimals = value >= 100 ? 0 : 1;
  return `${value.toFixed(decimals)} ${units[unitIdx]}`;
}

function escapeRegexChar(ch) {
  return ch.replace(/[.+^${}()|[\]\\]/g, '\\$&');
}

function globToRegExp(globPattern) {
  const normalized = globPattern.replace(/\\/g, '/');
  let regexStr = '^';
  let i = 0;
  while (i < normalized.length) {
    const ch = normalized[i];
    if (ch === '*') {
      if (normalized[i + 1] === '*') {
        if (normalized[i + 2] === '/') {
          regexStr += '(?:.*/)?';
          i += 3;
        } else {
          regexStr += '.*';
          i += 2;
        }
      } else {
        regexStr += '[^/]*';
        i += 1;
      }
    } else if (ch === '?') {
      regexStr += '[^/]';
      i += 1;
    } else {
      regexStr += escapeRegexChar(ch);
      i += 1;
    }
  }
  regexStr += '$';
  return new RegExp(regexStr);
}

function hasGlobMagic(pattern) {
  return /[*?]/.test(pattern);
}

function walkForGlob(baseDir, regex, includeAppBundles = true) {
  const matches = [];
  if (!fs.existsSync(baseDir)) return matches;

  function visit(currentDir) {
    let entries;
    try {
      entries = fs.readdirSync(currentDir, { withFileTypes: true });
    } catch {
      return;
    }
    for (const entry of entries) {
      const fullPath = path.join(currentDir, entry.name);
      const rel = path.relative(baseDir, fullPath).replace(/\\/g, '/');
      if (entry.isDirectory()) {
        if (includeAppBundles && entry.name.endsWith('.app')) {
          if (regex.test(rel)) {
            matches.push(fullPath);
          }
          // Do not descend inside macOS .app bundles.
          continue;
        }
        visit(fullPath);
      } else if (entry.isFile() || entry.isSymbolicLink()) {
        if (regex.test(rel)) {
          matches.push(fullPath);
        }
      }
    }
  }

  visit(baseDir);
  return matches;
}

function matchPattern(baseDir, rawPattern) {
  if (typeof rawPattern !== 'string' || !rawPattern.trim()) return [];
  const pattern = rawPattern.trim();
  const absPattern = path.isAbsolute(pattern) ? pattern : path.resolve(baseDir, pattern);

  if (!hasGlobMagic(pattern)) {
    return fs.existsSync(absPattern) ? [absPattern] : [];
  }

  // Split into static prefix directory and glob suffix.
  const normAbs = absPattern.replace(/\\/g, '/');
  const firstMagicIdx = normAbs.search(/[*?]/);
  const slashBeforeMagic = normAbs.lastIndexOf('/', firstMagicIdx);
  const searchRoot = slashBeforeMagic >= 0 ? normAbs.slice(0, slashBeforeMagic) || '/' : baseDir;
  const relGlob = slashBeforeMagic >= 0 ? normAbs.slice(slashBeforeMagic + 1) : normAbs;
  const regex = globToRegExp(relGlob);

  return walkForGlob(searchRoot, regex, true);
}

function computeDirStats(dirPath, visited = new Set()) {
  let totalSize = 0;
  let maxMtime = 0;
  try {
    const real = fs.realpathSync(dirPath);
    if (visited.has(real)) return { sizeBytes: 0, mtimeMs: 0 };
    visited.add(real);
    maxMtime = fs.statSync(dirPath).mtimeMs;
  } catch {
    return { sizeBytes: 0, mtimeMs: 0 };
  }

  let entries;
  try {
    entries = fs.readdirSync(dirPath, { withFileTypes: true });
  } catch {
    return { sizeBytes: 0, mtimeMs: maxMtime };
  }

  for (const entry of entries) {
    const full = path.join(dirPath, entry.name);
    try {
      const lst = fs.lstatSync(full);
      if (lst.isSymbolicLink()) continue;
      if (lst.isDirectory()) {
        const sub = computeDirStats(full, visited);
        totalSize += sub.sizeBytes;
        if (sub.mtimeMs > maxMtime) maxMtime = sub.mtimeMs;
      } else if (lst.isFile()) {
        totalSize += lst.size;
        if (lst.mtimeMs > maxMtime) maxMtime = lst.mtimeMs;
      }
    } catch {
      // Ignore unreadable entries.
    }
  }

  return { sizeBytes: totalSize, mtimeMs: maxMtime };
}

function inspectArtifact(filePath, workspacePath) {
  const stat = fs.statSync(filePath);
  const isAppBundle = stat.isDirectory() && filePath.endsWith('.app');
  let sizeBytes = stat.size;
  let mtimeMs = stat.mtimeMs;

  if (isAppBundle) {
    const bundleStats = computeDirStats(filePath);
    sizeBytes = bundleStats.sizeBytes;
    mtimeMs = stat.mtimeMs;
    const macOsDir = path.join(filePath, 'Contents', 'MacOS');
    if (fs.existsSync(macOsDir)) {
      try {
        const macDirStat = fs.statSync(macOsDir);
        if (macDirStat.mtimeMs > mtimeMs) mtimeMs = macDirStat.mtimeMs;
        for (const entry of fs.readdirSync(macOsDir)) {
          const entryStat = fs.statSync(path.join(macOsDir, entry));
          if (entryStat.mtimeMs > mtimeMs) mtimeMs = entryStat.mtimeMs;
        }
      } catch {
        // Keep bundle dir mtime.
      }
    }
  } else if (stat.isDirectory()) {
    const dirStats = computeDirStats(filePath);
    sizeBytes = dirStats.sizeBytes;
    mtimeMs = Math.max(stat.mtimeMs, dirStats.mtimeMs);
  }

  const relativePath = workspacePath
    ? path.relative(workspacePath, filePath).replace(/\\/g, '/')
    : filePath;

  return {
    name: path.basename(filePath),
    path: filePath,
    relativePath,
    sizeBytes,
    sizeFormatted: formatBytes(sizeBytes),
    mtimeMs,
    isAppBundle,
  };
}

export async function verifyDeliveryArtifacts({
  workspacePath,
  cwd,
  patterns = [],
  startedAtMs,
  toleranceMs = 1000,
} = {}) {
  const baseDir = cwd ? path.resolve(workspacePath || process.cwd(), cwd) : workspacePath;
  const candidatePaths = new Set();

  for (const pattern of patterns || []) {
    for (const matched of matchPattern(baseDir, pattern)) {
      candidatePaths.add(matched);
    }
  }

  const cutoff = Number(startedAtMs) - Number(toleranceMs);
  const artifacts = [];

  for (const candidate of candidatePaths) {
    try {
      const info = inspectArtifact(candidate, workspacePath);
      if (info.mtimeMs >= cutoff) {
        artifacts.push(info);
      }
    } catch {
      // Skip disappeared or unreadable artifact.
    }
  }

  artifacts.sort((a, b) => b.mtimeMs - a.mtimeMs);

  if (artifacts.length === 0) {
    return { ok: false, artifacts: [], errorSummary: '未产出新文件' };
  }

  return {
    ok: true,
    primary: artifacts[0],
    artifacts,
  };
}

function execFilePromise(bin, args, options = {}) {
  return new Promise((resolve, reject) => {
    execFile(bin, args, options, (err, stdout, stderr) => {
      if (err) {
        reject(new Error(stderr?.trim() || err.message));
        return;
      }
      resolve({ stdout: String(stdout || ''), stderr: String(stderr || '') });
    });
  });
}

function spawnDetachedPromise(bin, args, options = {}) {
  return new Promise((resolve, reject) => {
    try {
      const child = spawn(bin, args, {
        shell: false,
        detached: true,
        stdio: 'ignore',
        ...options,
      });
      child.once('error', (err) => reject(err));
      child.once('spawn', () => {
        child.unref?.();
        resolve();
      });
    } catch (err) {
      reject(err);
    }
  });
}

export async function executeDeliveryAction({
  kind,
  artifactPath,
  target,
  command,
  workspacePath,
  staticPreview,
} = {}) {
  try {
    const resolvedArtifact = artifactPath
      ? path.isAbsolute(artifactPath)
        ? artifactPath
        : path.resolve(workspacePath || process.cwd(), artifactPath)
      : target
        ? path.isAbsolute(target)
          ? target
          : path.resolve(workspacePath || process.cwd(), target)
        : '';

    if (kind === 'reveal_in_finder') {
      if (!resolvedArtifact) return { ok: false, error: 'Missing artifactPath' };
      if (process.platform === 'win32') {
        const winPath = path.win32.normalize(resolvedArtifact);
        await spawnDetachedPromise('explorer.exe', [`/select,${winPath}`]);
        return { ok: true, message: `已在资源管理器中定位 ${path.basename(resolvedArtifact)}` };
      }
      if (process.platform === 'linux') {
        await execFilePromise('xdg-open', [path.dirname(resolvedArtifact)]);
        return { ok: true, message: `已打开所在目录 ${path.basename(resolvedArtifact)}` };
      }
      await execFilePromise('open', ['-R', resolvedArtifact]);
      return { ok: true, message: `已在 Finder 中定位 ${path.basename(resolvedArtifact)}` };
    }

    if (kind === 'open_file') {
      if (!resolvedArtifact) return { ok: false, error: 'Missing artifactPath' };
      if (process.platform === 'win32') {
        const winPath = path.win32.normalize(resolvedArtifact);
        await spawnDetachedPromise('explorer.exe', [winPath]);
        return { ok: true, message: `已打开 ${path.basename(resolvedArtifact)}` };
      }
      if (process.platform === 'linux') {
        await execFilePromise('xdg-open', [resolvedArtifact]);
        return { ok: true, message: `已打开 ${path.basename(resolvedArtifact)}` };
      }
      await execFilePromise('open', [resolvedArtifact]);
      return { ok: true, message: `已打开 ${path.basename(resolvedArtifact)}` };
    }

    if (kind === 'install_macos_app') {
      if (!resolvedArtifact || !resolvedArtifact.endsWith('.app')) {
        return { ok: false, error: '安装目标不是有效的 .app 应用包' };
      }
      if (!fs.existsSync(resolvedArtifact)) {
        return { ok: false, error: `找不到应用包：${resolvedArtifact}` };
      }
      const installDir = target && path.isAbsolute(target) ? target : '/Applications';
      const installedPath = path.join(installDir, path.basename(resolvedArtifact));
      if (fs.existsSync(installedPath)) {
        fs.rmSync(installedPath, { recursive: true, force: true });
      }
      await execFilePromise('ditto', [resolvedArtifact, installedPath]);
      await execFilePromise('open', [installedPath]);
      return {
        ok: true,
        installedPath,
        message: `已安装并打开 ${path.basename(installedPath)}`,
      };
    }

    if (kind === 'preview_static') {
      if (!staticPreview || typeof staticPreview.ensurePreviewServer !== 'function') {
        return { ok: false, error: 'Static preview manager is unavailable' };
      }
      if (!resolvedArtifact || !fs.existsSync(resolvedArtifact)) {
        return { ok: false, error: '找不到预览目录或文件' };
      }
      const stat = fs.statSync(resolvedArtifact);
      const previewDir = stat.isDirectory() ? resolvedArtifact : path.dirname(resolvedArtifact);
      const preview = await staticPreview.ensurePreviewServer(previewDir);
      return {
        ok: true,
        previewUrl: preview.url,
        message: `预览服务已就绪：${preview.url}`,
      };
    }

    if (kind === 'custom_command') {
      if (!command) return { ok: false, error: 'Missing custom command' };
      if (process.platform === 'win32') {
        await execFilePromise(
          process.env.ComSpec || 'cmd.exe',
          ['/d', '/s', '/c', command],
          { cwd: workspacePath || process.cwd(), timeout: 60000, windowsHide: true },
        );
      } else {
        await execFilePromise('/bin/sh', ['-c', command], {
          cwd: workspacePath || process.cwd(),
          timeout: 60000,
        });
      }
      return { ok: true, message: '动作执行完成' };
    }

    return { ok: false, error: `Unsupported action kind: ${String(kind)}` };
  } catch (err) {
    return { ok: false, error: err?.message || String(err) };
  }
}
