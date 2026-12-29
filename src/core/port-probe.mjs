import { execFile } from 'node:child_process';
import http from 'node:http';
import https from 'node:https';
import net from 'node:net';
import { normalizeWorkspacePath, resolveGitCommonDir } from './paths.mjs';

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

export async function inspectPortOwner({ port, workspacePath } = {}) {
  const numericPort = Number(port);
  if (!Number.isInteger(numericPort) || numericPort <= 0 || numericPort > 65535) {
    return { occupied: false };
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
    if (normCwd === normWs || normCwd.startsWith(`${normWs}/`)) {
      relation = 'same-project';
    } else {
      const wsGitCommon = resolveGitCommonDir(normWs);
      const cwdGitCommon = resolveGitCommonDir(normCwd);
      if (wsGitCommon && cwdGitCommon && wsGitCommon === cwdGitCommon) {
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
