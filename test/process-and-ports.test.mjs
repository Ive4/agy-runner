import assert from 'node:assert/strict';
import { spawn } from 'node:child_process';
import fs from 'node:fs';
import net from 'node:net';
import os from 'node:os';
import path from 'node:path';
import test from 'node:test';
import {
  extractUrlsFromText,
  inspectPortOwner,
  probePortReady,
  terminatePid,
} from '../src/core/port-probe.mjs';
import { createProcessManager } from '../src/core/process-manager.mjs';
import { createRegistryStore } from '../src/core/registry-store.mjs';

function makeTempDir(prefix = 'agy-runner-pm-') {
  return fs.mkdtempSync(path.join(os.tmpdir(), prefix));
}

async function getFreePort() {
  return new Promise((resolve, reject) => {
    const server = net.createServer();
    server.listen(0, '127.0.0.1', () => {
      const addr = server.address();
      server.close(() => resolve(addr.port));
    });
    server.on('error', reject);
  });
}

async function waitForPort(port, timeoutMs = 4000) {
  const deadline = Date.now() + timeoutMs;
  while (Date.now() < deadline) {
    if (await probePortReady({ port, protocol: 'http', timeoutMs: 300 })) {
      return true;
    }
    await new Promise((r) => setTimeout(r, 80));
  }
  return false;
}

function writeServerScript(dir, filename = 'server.mjs') {
  const scriptPath = path.join(dir, filename);
  fs.writeFileSync(
    scriptPath,
    `import http from 'node:http';
const port = Number(process.env.PORT || 0);
const server = http.createServer((req, res) => {
  res.writeHead(200, { 'Content-Type': 'text/plain' });
  res.end('ok:' + process.cwd());
});
server.listen(port, '127.0.0.1', () => {
  const addr = server.address();
  console.log('Local: http://127.0.0.1:' + addr.port + '/');
});
process.on('SIGTERM', () => server.close(() => process.exit(0)));
`,
  );
  return scriptPath;
}

test('extractUrlsFromText normalizes loopback hosts and strips ANSI codes', () => {
  const text = [
    '\x1b[32m➜  Local:\x1b[0m   http://127.0.0.1:5174/',
    '➜  Network: http://0.0.0.0:3000/api',
    '➜  IPv6:    http://[::1]:8080/',
    '➜  Secure:  https://127.0.0.1:8443/health.',
  ].join('\n');

  const urls = extractUrlsFromText(text);
  assert.deepEqual(urls, [
    { url: 'http://localhost:5174', port: 5174, protocol: 'http' },
    { url: 'http://localhost:3000/api', port: 3000, protocol: 'http' },
    { url: 'http://localhost:8080', port: 8080, protocol: 'http' },
    { url: 'https://localhost:8443/health', port: 8443, protocol: 'https' },
  ]);
});

test('process-manager starts real HTTP child, detects drifted port, stops cleanly, and handles failures', async (t) => {
  const tmp = makeTempDir();
  const dataDir = path.join(tmp, 'data');
  const workspace = path.join(tmp, 'proj');
  fs.mkdirSync(workspace, { recursive: true });
  writeServerScript(workspace);

  const expectedPort = await getFreePort();
  const driftedPort = await getFreePort();
  assert.notEqual(expectedPort, driftedPort);

  const registryStore = createRegistryStore({ dataDir });
  const pm = createProcessManager({
    dataDir,
    registryStore,
    skipLoginShell: true,
    readinessTimeoutMs: 6000,
    pollIntervalMs: 80,
  });

  t.after(async () => {
    await pm.dispose();
    fs.rmSync(tmp, { recursive: true, force: true });
  });

  const nodeBin = process.execPath;
  registryStore.registerProject({
    workspacePath: workspace,
    displayName: 'PM Test',
    services: [
      {
        id: 'web',
        name: 'Web Server',
        command: `"${nodeBin}" server.mjs`,
        expectedPort,
        protocol: 'http',
        env: { PORT: String(driftedPort) },
      },
      {
        id: 'broken',
        name: 'Broken Server',
        command: `"${nodeBin}" -e "console.error('boom'); process.exit(3)"`,
        expectedPort: await getFreePort(),
      },
    ],
    deliveries: [],
  });

  // Start drifted service and verify URL sniffing + readiness probe
  const started = await pm.startService(workspace, 'web');
  assert.equal(started.status, 'running');
  assert.equal(started.activePort, driftedPort);
  assert.equal(started.activeUrl, `http://localhost:${driftedPort}`);
  assert.equal(started.driftedFromPort, expectedPort);
  assert.equal(started.external, false);
  assert.equal(await probePortReady({ port: driftedPort, protocol: 'http' }), true);

  // Stop cleanly via -pid process group termination
  const stopped = await pm.stopService(workspace, 'web');
  assert.equal(stopped.status, 'stopped');
  assert.equal(await probePortReady({ port: driftedPort, protocol: 'http', timeoutMs: 250 }), false);

  // Broken service captures tail output and concise errorSummary
  const broken = await pm.startService(workspace, 'broken');
  assert.equal(broken.status, 'error');
  assert.equal(broken.errorSummary, '启动失败 (3)');
  const tail = pm.getTailOutput(workspace, 'broken');
  assert.ok(tail.includes('boom'));
  assert.equal(pm.getRuntimeSnapshot(workspace, 'broken')?.exitCode, 3);
});

test('process-manager adopts same-project external process and resolves other-process port conflict', async (t) => {
  const tmp = makeTempDir('agy-runner-conflict-');
  const dataDir = path.join(tmp, 'data');
  const workspace = path.join(tmp, 'proj-a');
  const otherWorkspace = path.join(tmp, 'proj-b');
  fs.mkdirSync(workspace, { recursive: true });
  fs.mkdirSync(otherWorkspace, { recursive: true });
  writeServerScript(workspace);
  writeServerScript(otherWorkspace);

  const port = await getFreePort();
  const nodeBin = process.execPath;

  const registryStore = createRegistryStore({ dataDir });
  const pm = createProcessManager({
    dataDir,
    registryStore,
    skipLoginShell: true,
    readinessTimeoutMs: 6000,
    pollIntervalMs: 80,
  });

  const externalChildren = [];
  t.after(async () => {
    for (const child of externalChildren) {
      if (child.pid) await terminatePid(child.pid, { graceMs: 500 });
    }
    await pm.dispose();
    fs.rmSync(tmp, { recursive: true, force: true });
  });

  registryStore.registerProject({
    workspacePath: workspace,
    displayName: 'Project A',
    services: [
      {
        id: 'api',
        name: 'API',
        command: `"${nodeBin}" server.mjs`,
        expectedPort: port,
        protocol: 'http',
        env: { PORT: String(port) },
      },
    ],
    deliveries: [],
  });

  // 1) Spawn wild process inside SAME project -> auto-adopt as external running
  const sameScriptArg = process.platform === 'win32' ? path.join(workspace, 'server.mjs') : 'server.mjs';
  const sameChild = spawn(nodeBin, [sameScriptArg], {
    cwd: workspace,
    env: { ...process.env, PORT: String(port) },
    detached: true,
    stdio: 'ignore',
  });
  externalChildren.push(sameChild);
  assert.equal(await waitForPort(port), true);

  const ownerSame = await inspectPortOwner({ port, workspacePath: workspace });
  assert.equal(ownerSame.occupied, true);
  assert.equal(ownerSame.relation, 'same-project');

  const viewSame = await pm.getProjectView(workspace);
  assert.equal(viewSame.services[0].status, 'running');
  assert.equal(viewSame.services[0].external, true);
  assert.equal(viewSame.services[0].externalPid, sameChild.pid);
  assert.equal(viewSame.services[0].activePort, port);

  // Stop adopted external process cleanly
  await pm.stopService(workspace, 'api');
  assert.equal(await probePortReady({ port, protocol: 'http', timeoutMs: 250 }), false);

  // 2) Spawn wild process in OTHER directory -> conflict detection & forceReleasePort takeover
  const otherScriptArg = process.platform === 'win32' ? path.join(otherWorkspace, 'server.mjs') : 'server.mjs';
  const otherChild = spawn(nodeBin, [otherScriptArg], {
    cwd: otherWorkspace,
    env: { ...process.env, PORT: String(port) },
    detached: true,
    stdio: 'ignore',
  });
  externalChildren.push(otherChild);
  assert.equal(await waitForPort(port), true);

  const ownerOther = await inspectPortOwner({ port, workspacePath: workspace });
  assert.equal(ownerOther.occupied, true);
  assert.equal(ownerOther.relation, 'other-process');

  const conflictRes = await pm.startService(workspace, 'api');
  assert.equal(conflictRes.status, 'conflict');
  assert.equal(conflictRes.conflictKind, 'process');
  assert.equal(conflictRes.externalPid, otherChild.pid);

  // Force release port and take over
  const takenOver = await pm.startService(workspace, 'api', { forceReleasePort: true });
  assert.equal(takenOver.status, 'running');
  assert.equal(takenOver.external, false);
  assert.equal(takenOver.activePort, port);

  const res = await fetch(`http://127.0.0.1:${port}/`);
  const body = await res.text();
  assert.ok(body.includes(fs.realpathSync(workspace)));
});
