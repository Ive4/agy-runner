import { execFile } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';

let cachedLoginPathPromise = null;

function getRequiredPathDirs() {
  const home = os.homedir();
  return [
    path.join(home, '.local', 'share', 'mise', 'shims'),
    '/opt/homebrew/bin',
    '/usr/local/bin',
    path.join(home, '.cargo', 'bin'),
    path.join(home, '.local', 'bin'),
  ];
}

function getLoginShellPath() {
  if (cachedLoginPathPromise) {
    return cachedLoginPathPromise;
  }
  cachedLoginPathPromise = new Promise((resolve) => {
    if (process.platform !== 'darwin' && !fs.existsSync('/bin/zsh')) {
      resolve('');
      return;
    }
    execFile(
      '/bin/zsh',
      ['-lic', 'printf "%s" "$PATH"'],
      { timeout: 3000, maxBuffer: 1024 * 1024 },
      (err, stdout) => {
        if (err || !stdout) {
          resolve('');
          return;
        }
        resolve(String(stdout).trim());
      },
    );
  });
  return cachedLoginPathPromise;
}

function mergePathEntries(...pathStrings) {
  const seen = new Set();
  const result = [];
  for (const str of pathStrings) {
    if (!str) continue;
    for (const rawEntry of str.split(path.delimiter)) {
      const entry = rawEntry.trim();
      if (!entry || seen.has(entry)) continue;
      seen.add(entry);
      result.push(entry);
    }
  }
  return result.join(path.delimiter);
}

export function parseDotEnv(content) {
  const result = {};
  if (typeof content !== 'string' || content.length === 0) {
    return result;
  }

  const lines = content.split(/\r?\n/);
  for (const rawLine of lines) {
    const trimmed = rawLine.trim();
    if (!trimmed || trimmed.startsWith('#')) continue;

    const withoutExport = trimmed.startsWith('export ')
      ? trimmed.slice('export '.length).trim()
      : trimmed;

    const eqIndex = withoutExport.indexOf('=');
    if (eqIndex <= 0) continue;

    const key = withoutExport.slice(0, eqIndex).trim();
    if (!/^[A-Za-z_][A-Za-z0-9_]*$/.test(key)) continue;

    let value = withoutExport.slice(eqIndex + 1).trim();
    if (value.length === 0) {
      result[key] = '';
      continue;
    }

    if (value[0] === '"') {
      let parsed = '';
      let i = 1;
      while (i < value.length && value[i] !== '"') {
        if (value[i] === '\\' && i + 1 < value.length) {
          const next = value[i + 1];
          if (next === 'n') parsed += '\n';
          else if (next === 'r') parsed += '\r';
          else if (next === 't') parsed += '\t';
          else parsed += next;
          i += 2;
        } else {
          parsed += value[i];
          i += 1;
        }
      }
      result[key] = parsed;
    } else if (value[0] === "'") {
      const closing = value.indexOf("'", 1);
      result[key] = closing === -1 ? value.slice(1) : value.slice(1, closing);
    } else {
      const commentIdx = value.search(/\s+#/);
      if (commentIdx !== -1) {
        value = value.slice(0, commentIdx).trim();
      }
      result[key] = value;
    }
  }

  return result;
}

function readDotEnvFile(dir, filename) {
  if (!dir) return {};
  const filePath = path.join(dir, filename);
  try {
    if (!fs.existsSync(filePath)) return {};
    const stat = fs.statSync(filePath);
    if (!stat.isFile()) return {};
    return parseDotEnv(fs.readFileSync(filePath, 'utf8'));
  } catch {
    return {};
  }
}

export async function loadExecutionEnv({
  workspacePath,
  cwd,
  itemEnv = {},
  baseEnv = process.env,
  skipLoginShell = false,
} = {}) {
  const merged = {};
  for (const [k, v] of Object.entries(baseEnv || {})) {
    if (v !== undefined && v !== null) {
      merged[k] = String(v);
    }
  }

  const loginPath = skipLoginShell ? '' : await getLoginShellPath();
  const requiredDirs = getRequiredPathDirs().join(path.delimiter);
  const combinedPath = mergePathEntries(requiredDirs, loginPath, merged.PATH || '');

  const wsEnv = readDotEnvFile(workspacePath, '.env');
  const wsEnvLocal = readDotEnvFile(workspacePath, '.env.local');
  Object.assign(merged, wsEnv, wsEnvLocal);

  const resolvedWs = workspacePath ? path.resolve(workspacePath) : '';
  const resolvedCwd = cwd ? path.resolve(resolvedWs || process.cwd(), cwd) : '';
  if (resolvedCwd && resolvedCwd !== resolvedWs) {
    Object.assign(
      merged,
      readDotEnvFile(resolvedCwd, '.env'),
      readDotEnvFile(resolvedCwd, '.env.local'),
    );
  }

  for (const [k, v] of Object.entries(itemEnv || {})) {
    if (v !== undefined && v !== null) {
      merged[k] = String(v);
    }
  }

  // Ensure standard toolchain paths are always present even if .env or itemEnv touched PATH.
  if (itemEnv && Object.prototype.hasOwnProperty.call(itemEnv, 'PATH')) {
    merged.PATH = mergePathEntries(String(itemEnv.PATH), combinedPath);
  } else {
    merged.PATH = mergePathEntries(merged.PATH || '', combinedPath);
  }

  return merged;
}
