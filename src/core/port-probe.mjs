import { execFile } from 'node:child_process';
import fs from 'node:fs';
import http from 'node:http';
import https from 'node:https';
import net from 'node:net';
import path from 'node:path';
import { isPathEqual, isPathInsideDir, normalizeWorkspacePath, resolveGitCommonDir } from './paths.mjs';

const ANSI_REGEX = /\x1b\[[0-9;]*[A-Za-z]/g;
const URL_REGEX = /https?:\/\/(?:\[[0-9a-f:]+\]|[^\s"'<>()[\]:/?#]+)(?::\d+)?(?:[/?#][^\s"'<>()[\]]*)?/gi;
const LOCAL_HOSTS = new Set(['127.0.0.1', '0.0.0.0', '::1', '[::1]']);

export function extractUrlsFromText(text) {
  if (typeof text !== 'string' || text.length === 0) {
    return [];
  }
  const cleaned = text.replace(ANSI_REGEX, '');
  const matches = cleaned.match(URL_REGEX);
  if (!matches) return [];

  const seen = new Set();
  const results = [];

  for (let raw of matches) {
    raw = raw.replace(/[.,;:!?]+$/, '');
    let parsed;
    try {
      parsed = new URL(raw);
    } catch {
      continue;
    }
    const protocol = parsed.protocol === 'https:' ? 'https' : 'http';
    const port = parsed.port ? Number(parsed.port) : protocol === 'https' ? 443 : 80;
    if (!Number.isInteger(port) || port <= 0 || port > 65535) continue;

    const hostIsLocal = LOCAL_HOSTS.has(parsed.hostname.toLowerCase());
    const displayHost = hostIsLocal ? 'localhost' : parsed.hostname;
    const includePort =
      Boolean(parsed.port) ||
      (protocol === 'http' && port !== 80) ||
      (protocol === 'https' && port !== 443);
    const pathname = parsed.pathname && parsed.pathname !== '/' ? parsed.pathname : '';
    const normalizedUrl = `${protocol}://${displayHost}${includePort ? `:${port}` : ''}${pathname}`;

    if (seen.has(normalizedUrl)) continue;
    seen.add(normalizedUrl);
    results.push({ url: normalizedUrl, port, protocol });
  }

  return results;
}

export function probePortReady({
  port,
  host = '127.0.0.1',
  protocol = 'tcp',
  healthPath = '/',
  timeoutMs = 800,
} = {}) {
  const numericPort = Number(port);
  if (!Number.isInteger(numericPort) || numericPort <= 0 || numericPort > 65535) {
    return Promise.resolve(false);
  }

  if (protocol === 'http' || protocol === 'https') {
    const client = protocol === 'https' ? https : http;
    return new Promise((resolve) => {
      let settled = false;
      const done = (ok) => {
        if (settled) return;
        settled = true;
        resolve(ok);
      };
      const req = client.request(
        {
          method: 'GET',
          hostname: host,
          port: numericPort,
          path: healthPath || '/',
          timeout: timeoutMs,
          rejectUnauthorized: false,
        },
        (res) => {
          res.resume();
          done(true);
        },
      );
      req.on('timeout', () => {
        req.destroy();
        done(false);
      });
      req.on('error', () => {
        done(false);
      });
      req.end();
    });
  }

  return new Promise((resolve) => {
    let settled = false;
    const done = (ok) => {
      if (settled) return;
      settled = true;
      resolve(ok);
    };
    const socket = net.createConnection({ host, port: numericPort });
    socket.setTimeout(timeoutMs);
    socket.once('connect', () => {
      socket.destroy();
      done(true);
    });
    socket.once('timeout', () => {
      socket.destroy();
      done(false);
    });
    socket.once('error', () => {
      socket.destroy();
      done(false);
    });
  });
}

function execFileAsync(bin, args, options = {}) {
  return new Promise((resolve) => {
    execFile(bin, args, { timeout: 2000, ...options }, (err, stdout) => {
      resolve({ err, stdout: stdout ? String(stdout) : '' });
    });
  });
}

function parseLsofFields(output) {
  const records = [];
  let current = null;
  for (const line of output.split(/\r?\n/)) {
    if (!line) continue;
    const tag = line[0];
    const value = line.slice(1);
    if (tag === 'p') {
      const pid = Number(value);
      if (Number.isInteger(pid) && pid > 0) {
        current = { pid };
        records.push(current);
      }
    } else if (current && tag === 'c') {
      current.command = value;
    } else if (current && tag === 'n') {
      current.name = value;
    }
  }
  return records;
}

function extractLocalPort(localAddr) {
  if (typeof localAddr !== 'string') return null;
  const match = localAddr.match(/:(\d+)$/);
  if (!match) return null;
  const port = Number(match[1]);
  return Number.isInteger(port) && port > 0 && port <= 65535 ? port : null;
}

function parseNetstatListenerPid(output, targetPort) {
  for (const rawLine of output.split(/\r?\n/)) {
    const line = rawLine.trim();
    if (!line || !/^TCP/i.test(line)) continue;
    const parts = line.split(/\s+/);
    if (parts.length < 5) continue;
    const localAddr = parts[1];
    const state = parts[3];
    const pid = Number(parts[4]);
    if (state.toUpperCase() !== 'LISTENING') continue;
    if (!Number.isInteger(pid) || pid <= 0) continue;
    if (extractLocalPort(localAddr) === targetPort) {
      return pid;
    }
  }
  return null;
}

function extractWindowsPathsFromCommandLine(commandLine) {
  if (typeof commandLine !== 'string' || !commandLine) return [];
  const candidates = [];
  const quotedRe = /"([A-Za-z]:[\\/][^"]+)"/g;
  let m;
  while ((m = quotedRe.exec(commandLine)) !== null) {
    candidates.push(m[1]);
  }
  const unquotedRe = /(?:^|[\s=])([A-Za-z]:[\\/][^\s"']+)/g;
  while ((m = unquotedRe.exec(commandLine)) !== null) {
    candidates.push(m[1]);
  }
  return candidates;
}

async function inspectWindowsPortOwner({ numericPort, workspacePath }) {
  const netstatRes = await execFileAsync('netstat', ['-ano', '-p', 'tcp'], {
    timeout: 3000,
    windowsHide: true,
  });
  if (!netstatRes.stdout.trim()) {
    return { occupied: false };
  }
  const pid = parseNetstatListenerPid(netstatRes.stdout, numericPort);
  if (!pid) {
    return { occupied: false };
  }

  let commandName = undefined;
  let commandLine = '';
  const psRes = await execFileAsync(
    'powershell.exe',
    [
      '-NoProfile',
      '-NonInteractive',
      '-Command',
      `(Get-CimInstance Win32_Process -Filter 'ProcessId=${pid}' | Select-Object Name,CommandLine | ConvertTo-Json -Compress)`,
    ],
    { timeout: 3000, windowsHide: true },
  );
  if (psRes.stdout.trim()) {
    try {
      const info = JSON.parse(psRes.stdout.trim());
      if (info && typeof info === 'object') {
        if (typeof info.Name === 'string' && info.Name.trim()) {
          commandName = info.Name.trim();
        }
        if (typeof info.CommandLine === 'string') {
          commandLine = info.CommandLine;
        }
      }
    } catch {
      // Ignore JSON parse errors; keep PID fallback.
    }
  }

  let relation = 'other-process';
  let matchedDir = undefined;
  const normWs = workspacePath ? normalizeWorkspacePath(workspacePath) : '';

  if (normWs && commandLine) {
    const wsLowerForward = normWs.replace(/\\/g, '/').toLowerCase();
    const cmdForwardLower = commandLine.replace(/\\/g, '/').toLowerCase();
    const wsIdx = cmdForwardLower.indexOf(wsLowerForward);
    if (wsIdx !== -1) {
      const nextChar = cmdForwardLower[wsIdx + wsLowerForward.length] || '';
      if (!nextChar || nextChar === '/' || nextChar === '"' || nextChar === "'" || /\s/.test(nextChar)) {
        relation = 'same-project';
        matchedDir = normWs;
      }
    }

    if (relation === 'other-process') {
      const wsGitCommon = resolveGitCommonDir(normWs);
      const candidates = extractWindowsPathsFromCommandLine(commandLine);
      for (const rawCandidate of candidates) {
        const normCandidate = normalizeWorkspacePath(rawCandidate);
        if (!normCandidate) continue;
        if (isPathInsideDir(normWs, normCandidate, 'win32')) {
          relation = 'same-project';
          matchedDir = normWs;
          break;
        }
        if (wsGitCommon) {
          let checkDir = normCandidate;
          try {
            if (fs.existsSync(checkDir) && !fs.statSync(checkDir).isDirectory()) {
              checkDir = path.dirname(checkDir);
            }
          } catch {
            // Keep checkDir as-is.
          }
          const candGitCommon = resolveGitCommonDir(checkDir);
          if (candGitCommon && isPathEqual(wsGitCommon, candGitCommon, 'win32')) {
            relation = 'sibling-worktree';
            matchedDir = checkDir;
            break;
          }
        }
      }
    }
  }

  return {
    occupied: true,
    relation,
    pid,
    command: commandName,
    cwd: matchedDir,
  };
}

export async function inspectPortOwner({ port, workspacePath } = {}) {
  const numericPort = Number(port);
  if (!Number.isInteger(numericPort) || numericPort <= 0 || numericPort > 65535) {
    return { occupied: false };
  }

  if (process.platform === 'win32') {
    return inspectWindowsPortOwner({ numericPort, workspacePath });
  }

  const listenerRes = await execFileAsync('lsof', [
    '-Pan',
    `-iTCP:${numericPort}`,
    '-sTCP:LISTEN',
    '-F',
    'pcn',
  ]);

  if (!listenerRes.stdout.trim()) {
    return { occupied: false };
  }

  const listeners = parseLsofFields(listenerRes.stdout);
  if (listeners.length === 0) {
    return { occupied: false };
  }

  const owner = listeners[0];
  const cwdRes = await execFileAsync('lsof', [
    '-a',
    '-p',
    String(owner.pid),
    '-d',
    'cwd',
    '-F',
    'n',
  ]);

  let cwd = null;
  for (const line of cwdRes.stdout.split(/\r?\n/)) {
    if (line.startsWith('n') && line.length > 1) {
      cwd = line.slice(1).trim();
      break;
    }
  }

  let relation = 'other-process';
  const normWs = workspacePath ? normalizeWorkspacePath(workspacePath) : '';
  const normCwd = cwd ? normalizeWorkspacePath(cwd) : '';

  if (normWs && normCwd) {
    if (isPathEqual(normWs, normCwd) || isPathInsideDir(normWs, normCwd)) {
      relation = 'same-project';
    } else {
      const wsGitCommon = resolveGitCommonDir(normWs);
      const cwdGitCommon = resolveGitCommonDir(normCwd);
      if (wsGitCommon && cwdGitCommon && isPathEqual(wsGitCommon, cwdGitCommon)) {
        relation = 'sibling-worktree';
      }
    }
  }

  return {
    occupied: true,
    relation,
    pid: owner.pid,
    command: owner.command || undefined,
    cwd: normCwd || undefined,
  };
}

function isPidAlive(pid) {
  try {
    process.kill(pid, 0);
    return true;
  } catch (err) {
    return err?.code === 'EPERM';
  }
}

function sendSignalToPidOrGroup(pid, signal) {
  if (pid !== process.pid) {
    try {
      process.kill(-pid, signal);
      return;
    } catch (err) {
      if (err?.code !== 'ESRCH') {
        // Fallback to direct pid signal.
      }
    }
  }
  try {
    process.kill(pid, signal);
  } catch {
    // Process already exited.
  }
}

function sleep(ms) {
  return new Promise((resolve) => setTimeout(resolve, ms));
}

export async function terminatePid(pid, { graceMs = 1200 } = {}) {
  const numericPid = Number(pid);
  if (!Number.isInteger(numericPid) || numericPid <= 0) {
    return false;
  }
  if (!isPidAlive(numericPid)) {
    return true;
  }

  if (process.platform === 'win32') {
    await execFileAsync('taskkill', ['/PID', String(numericPid), '/T', '/F'], {
      timeout: 4000,
      windowsHide: true,
    });
    const deadline = Date.now() + Math.max(50, graceMs);
    while (Date.now() < deadline) {
      if (!isPidAlive(numericPid)) {
        return true;
      }
      await sleep(50);
    }
    return !isPidAlive(numericPid);
  }

  sendSignalToPidOrGroup(numericPid, 'SIGTERM');

  const deadline = Date.now() + Math.max(50, graceMs);
  while (Date.now() < deadline) {
    if (!isPidAlive(numericPid)) {
      return true;
    }
    await sleep(50);
  }

  if (isPidAlive(numericPid)) {
    sendSignalToPidOrGroup(numericPid, 'SIGKILL');
    const killDeadline = Date.now() + 500;
    while (Date.now() < killDeadline) {
      if (!isPidAlive(numericPid)) {
        return true;
      }
      await sleep(50);
    }
  }

  return !isPidAlive(numericPid);
}

export async function terminatePortOwner(port, { graceMs = 1200 } = {}) {
  const info = await inspectPortOwner({ port });
  if (!info.occupied || !info.pid) {
    return true;
  }
  return terminatePid(info.pid, { graceMs });
}
