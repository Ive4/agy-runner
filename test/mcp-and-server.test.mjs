import assert from 'node:assert/strict';
import { spawn } from 'node:child_process';
import fs from 'node:fs';
import net from 'node:net';
import os from 'node:os';
import path from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';
import vm from 'node:vm';
import { createMcpServer, encodeMessage } from '../mcp/server.mjs';
import { DEMO_SCENARIOS } from '../sidecars/runner/demo-scenarios.mjs';
import { startStandaloneServer } from '../sidecars/runner/main.mjs';
import { createSlotProviderHandler } from '../sidecars/runner/powertools-slot-provider.mjs';

const TEST_DIR = path.dirname(fileURLToPath(import.meta.url));
const REPO_ROOT = path.resolve(TEST_DIR, '..');
const MCP_SERVER_PATH = path.join(REPO_ROOT, 'mcp', 'server.mjs');
const SLOT_PROVIDER_PATH = path.join(REPO_ROOT, 'sidecars', 'runner', 'powertools-slot-provider.mjs');

function makeTempDir(prefix = 'agy-runner-int-') {
  return fs.mkdtempSync(path.join(os.tmpdir(), prefix));
}

async function getFreePort() {
  return new Promise((resolve, reject) => {
    const srv = net.createServer();
    srv.listen(0, '127.0.0.1', () => {
      const addr = srv.address();
      srv.close(() => resolve(addr.port));
    });
    srv.on('error', reject);
  });
}

function writeTestHttpService(dir, filename = 'svc.mjs') {
  const filePath = path.join(dir, filename);
  fs.writeFileSync(
    filePath,
    `import http from 'node:http';
const port = Number(process.env.PORT || 0);
const srv = http.createServer((_req, res) => {
  res.writeHead(200, { 'Content-Type': 'text/plain; charset=utf-8' });
  res.end('live-service-ok');
});
srv.listen(port, '127.0.0.1', () => {
  const actual = srv.address().port;
  console.log('Listening on http://127.0.0.1:' + actual + '/');
});
process.on('SIGTERM', () => srv.close(() => process.exit(0)));
`,
  );
  return filePath;
}

function writeTestBuildScript(dir, filename = 'build.mjs') {
  const filePath = path.join(dir, filename);
  fs.writeFileSync(
    filePath,
    `import fs from 'node:fs';
import path from 'node:path';
const dist = path.join(process.cwd(), 'dist');
fs.mkdirSync(dist, { recursive: true });
fs.writeFileSync(path.join(dist, 'index.html'), '<!doctype html><h1>STATIC_PREVIEW_OK</h1>');
`,
  );
  return filePath;
}

/**
 * Spawn mcp/server.mjs and capture raw framed responses so we can verify both
 * Content-Length header framing and newline NDJSON framing end-to-end.
 */
function spawnMcpHarness(dataDir) {
  const child = spawn(process.execPath, [MCP_SERVER_PATH], {
    cwd: REPO_ROOT,
    env: {
      ...process.env,
      AGY_RUNNER_DATA_DIR: dataDir,
    },
    stdio: ['pipe', 'pipe', 'pipe'],
  });

  let stdoutBuf = Buffer.alloc(0);
  const messages = [];
  const waiters = [];

  function flushWaiters() {
    while (messages.length > 0 && waiters.length > 0) {
      const msg = messages.shift();
      const waiter = waiters.shift();
      waiter.resolve(msg);
    }
  }

  function drainFrames() {
    while (stdoutBuf.length > 0) {
      if (stdoutBuf[0] === 0x0d || stdoutBuf[0] === 0x0a) {
        stdoutBuf = stdoutBuf.subarray(1);
        continue;
      }
      const headPreview = stdoutBuf.subarray(0, Math.min(stdoutBuf.length, 32)).toString('ascii');
      if (/^content-length\s*:/i.test(headPreview)) {
        const sepIdx = stdoutBuf.indexOf('\r\n\r\n');
        if (sepIdx === -1) break;
        const header = stdoutBuf.subarray(0, sepIdx).toString('ascii');
        const match = /^content-length\s*:\s*(\d+)\s*$/im.exec(header);
        assert.ok(match, `Malformed Content-Length header: ${header}`);
        const byteLen = Number.parseInt(match[1], 10);
        const bodyStart = sepIdx + 4;
        if (stdoutBuf.length < bodyStart + byteLen) break;
        const jsonText = stdoutBuf.subarray(bodyStart, bodyStart + byteLen).toString('utf8');
        stdoutBuf = stdoutBuf.subarray(bodyStart + byteLen);
        messages.push({ framing: 'content-length', payload: JSON.parse(jsonText) });
        continue;
      }
      const nlIdx = stdoutBuf.indexOf(0x0a);
      if (nlIdx === -1) break;
      const line = stdoutBuf.subarray(0, nlIdx).toString('utf8').replace(/\r$/, '').trim();
      stdoutBuf = stdoutBuf.subarray(nlIdx + 1);
      if (!line) continue;
      messages.push({ framing: 'ndjson', payload: JSON.parse(line) });
    }
    flushWaiters();
  }

  child.stdout.on('data', (chunk) => {
    stdoutBuf = Buffer.concat([stdoutBuf, chunk]);
    drainFrames();
  });

  function send(payload, framing = 'content-length') {
    child.stdin.write(encodeMessage(payload, framing));
  }

  function nextMessage(timeoutMs = 5000) {
    if (messages.length > 0) {
      return Promise.resolve(messages.shift());
    }
    return new Promise((resolve, reject) => {
      const timer = setTimeout(() => {
        const idx = waiters.findIndex((w) => w.resolve === resolve);
        if (idx !== -1) waiters.splice(idx, 1);
        reject(new Error('Timed out waiting for MCP stdio response'));
      }, timeoutMs);
      waiters.push({
        resolve: (val) => {
          clearTimeout(timer);
          resolve(val);
        },
      });
    });
  }

  async function close() {
    if (child.exitCode !== null) return;
    child.stdin.end();
    await new Promise((resolve) => {
      const timer = setTimeout(() => {
        try {
          child.kill('SIGKILL');
        } catch {
          // ignore
        }
        resolve();
      }, 1500);
      child.once('exit', () => {
        clearTimeout(timer);
        resolve();
      });
    });
  }

  return { child, send, nextMessage, close };
}

test('mcp/server.mjs stdio round-trip supports BOTH Content-Length and newline NDJSON framing', async (t) => {
  const tmp = makeTempDir('agy-runner-mcp-stdio-');
  const dataDir = path.join(tmp, 'data');
  const workspace = path.join(tmp, 'sample-app');
  fs.mkdirSync(workspace, { recursive: true });

  const mcp = spawnMcpHarness(dataDir);
  t.after(async () => {
    await mcp.close();
    fs.rmSync(tmp, { recursive: true, force: true });
  });

  // 1) Content-Length framing round-trip (including multi-byte UTF-8 payload)
  mcp.send(
    {
      jsonrpc: '2.0',
      id: 1,
      method: 'initialize',
      params: { protocolVersion: '2024-11-05', capabilities: {}, clientInfo: { name: 'verifier', version: '1.0' } },
    },
    'content-length',
  );
  const initCl = await mcp.nextMessage();
  assert.equal(initCl.framing, 'content-length');
  assert.equal(initCl.payload.id, 1);
  assert.equal(initCl.payload.result.serverInfo.name, 'agy-runner');
  assert.equal(initCl.payload.result.protocolVersion, '2024-11-05');

  // Notification without id produces no response
  mcp.send({ jsonrpc: '2.0', method: 'notifications/initialized' }, 'content-length');

  mcp.send({ jsonrpc: '2.0', id: 2, method: 'tools/list', params: {} }, 'content-length');
  const listCl = await mcp.nextMessage();
  assert.equal(listCl.framing, 'content-length');
  assert.equal(listCl.payload.id, 2);
  const toolNames = listCl.payload.result.tools.map((tool) => tool.name);
  assert.deepEqual(
    toolNames,
    [
      'runner_get_project',
      'runner_register_project',
      'runner_upsert_item',
      'runner_remove_item',
      'runner_trigger_item',
      'runner_list_running',
      'runner_control_scope',
      'runner_set_view',
    ],
  );

  mcp.send(
    {
      jsonrpc: '2.0',
      id: 3,
      method: 'tools/call',
      params: {
        name: 'runner_register_project',
        arguments: {
          workspacePath: workspace,
          displayName: '多字节项目验证',
          services: [
            { id: 'web', name: '前端服务', command: 'node svc.mjs', expectedPort: 5173 },
          ],
          deliveries: [
            {
              id: 'dist',
              name: '静态产物',
              command: 'node build.mjs',
              artifactPatterns: ['dist/index.html'],
              postActions: [{ id: 'preview', label: '预览', kind: 'preview_static' }],
            },
          ],
        },
      },
    },
    'content-length',
  );
  const regCl = await mcp.nextMessage();
  assert.equal(regCl.framing, 'content-length');
  assert.equal(regCl.payload.id, 3);
  assert.equal(regCl.payload.result.structuredContent.ok, true);
  assert.equal(regCl.payload.result.structuredContent.daemonOnline, false);
  assert.equal(regCl.payload.result.structuredContent.project.displayName, '多字节项目验证');

  // 2) Newline-delimited NDJSON framing round-trip on the same server
  mcp.send(
    {
      jsonrpc: '2.0',
      id: 10,
      method: 'initialize',
      params: { protocolVersion: '2024-11-05' },
    },
    'ndjson',
  );
  const initNd = await mcp.nextMessage();
  assert.equal(initNd.framing, 'ndjson');
  assert.equal(initNd.payload.id, 10);
  assert.equal(initNd.payload.result.serverInfo.name, 'agy-runner');

  mcp.send({ jsonrpc: '2.0', id: 11, method: 'tools/list' }, 'ndjson');
  const listNd = await mcp.nextMessage();
  assert.equal(listNd.framing, 'ndjson');
  assert.equal(listNd.payload.id, 11);
  assert.equal(listNd.payload.result.tools.length, 8);

  mcp.send(
    {
      jsonrpc: '2.0',
      id: 12,
      method: 'tools/call',
      params: {
        name: 'runner_get_project',
        arguments: { workspacePath: workspace },
      },
    },
    'ndjson',
  );
  const getNd = await mcp.nextMessage();
  assert.equal(getNd.framing, 'ndjson');
  assert.equal(getNd.payload.id, 12);
  assert.equal(getNd.payload.result.structuredContent.ok, true);
  assert.equal(getNd.payload.result.structuredContent.view.registered, true);
  assert.equal(getNd.payload.result.structuredContent.view.displayName, '多字节项目验证');
  assert.equal(getNd.payload.result.structuredContent.view.services.length, 1);
  assert.equal(getNd.payload.result.structuredContent.view.deliveries.length, 1);

  mcp.send(
    {
      jsonrpc: '2.0',
      id: 13,
      method: 'tools/call',
      params: {
        name: 'runner_list_running',
        arguments: {},
      },
    },
    'ndjson',
  );
  const runningNd = await mcp.nextMessage();
  assert.equal(runningNd.framing, 'ndjson');
  assert.equal(runningNd.payload.id, 13);
  assert.equal(runningNd.payload.result.structuredContent.ok, true);
  assert.deepEqual(runningNd.payload.result.structuredContent.running, []);
});

test('MCP bridges live through Sidecar daemon.json loopback endpoint and wakes UI long-poll', async (t) => {
  const tmp = makeTempDir('agy-runner-daemon-bridge-');
  const dataDir = path.join(tmp, 'data');
  const workspace = path.join(tmp, 'live-proj');
  fs.mkdirSync(workspace, { recursive: true });
  writeTestHttpService(workspace, 'svc.mjs');

  const svcPort = await getFreePort();
  const instance = await startStandaloneServer({
    port: 0,
    dataDir,
    defaultWorkspacePath: workspace,
  });

  const mcp = createMcpServer({ dataDir });

  t.after(async () => {
    await instance.close();
    fs.rmSync(tmp, { recursive: true, force: true });
  });

  // Verify daemon.json exists with 0o600 permissions on POSIX
  const daemonPath = path.join(dataDir, 'daemon.json');
  assert.equal(fs.existsSync(daemonPath), true);
  if (process.platform !== 'win32') {
    const mode = fs.statSync(daemonPath).mode & 0o777;
    assert.equal(mode, 0o600);
  }

  const origin = `http://127.0.0.1:${instance.port}`;
  const postApi = async (route, body) => {
    const res = await fetch(`${origin}${route}`, {
      method: 'POST',
      headers: {
        Origin: origin,
        'Content-Type': 'application/json',
      },
      body: JSON.stringify(body),
    });
    return { status: res.status, data: await res.json() };
  };

  const initial = await postApi('/api/state', { workspacePath: workspace });
  assert.equal(initial.status, 200);
  assert.equal(initial.data.view.registered, false);

  // Start long-poll waiter BEFORE MCP mutates daemon state
  const pollPromise = postApi('/api/events', {
    workspacePath: workspace,
    since: initial.data.version,
    timeoutMs: 5000,
  });

  await new Promise((r) => setTimeout(r, 60));

  const regRes = await mcp.handleToolCall('runner_register_project', {
    workspacePath: workspace,
    displayName: 'Live Bridged App',
    services: [
      {
        id: 'web',
        name: 'Web',
        command: `"${process.execPath}" svc.mjs`,
        expectedPort: svcPort,
        protocol: 'http',
        env: { PORT: String(svcPort) },
      },
    ],
    deliveries: [],
  });
  assert.equal(regRes.ok, true);
  assert.equal(regRes.daemonOnline, true);
  assert.equal(regRes.view.registered, true);
  assert.equal(regRes.view.services.length, 1);

  // Confirm /api/events woke immediately with updated live daemon view
  const polled = await pollPromise;
  assert.equal(polled.status, 200);
  assert.equal(polled.data.changed, true);
  assert.ok(polled.data.version > initial.data.version);
  assert.equal(polled.data.view.registered, true);
  assert.equal(polled.data.view.displayName, 'Live Bridged App');

  // Confirm runner_upsert_item updates running daemon live
  const upsertRes = await mcp.handleToolCall('runner_upsert_item', {
    workspacePath: workspace,
    kind: 'service',
    item: {
      id: 'worker',
      name: 'Worker',
      command: `"${process.execPath}" -e "setInterval(() => {}, 1000)"`,
    },
  });
  assert.equal(upsertRes.ok, true);
  assert.equal(upsertRes.daemonOnline, true);
  assert.equal(upsertRes.view.services.length, 2);

  const afterUpsertState = await postApi('/api/state', { workspacePath: workspace });
  assert.equal(afterUpsertState.data.view.services.length, 2);

  // Trigger start through MCP -> live daemon starts service -> runner_list_running sees it
  const triggerStart = await mcp.handleToolCall('runner_trigger_item', {
    workspacePath: workspace,
    itemId: 'web',
    action: 'start',
  });
  assert.equal(triggerStart.ok, true);
  assert.equal(triggerStart.daemonOnline, true);
  assert.equal(triggerStart.result.status, 'running');
  assert.equal(triggerStart.result.activePort, svcPort);

  const listRunning = await mcp.handleToolCall('runner_list_running', {});
  assert.equal(listRunning.ok, true);
  assert.equal(listRunning.daemonOnline, true);
  assert.equal(listRunning.running.length, 1);
  assert.equal(listRunning.running[0].serviceId, 'web');
  assert.equal(listRunning.running[0].activePort, svcPort);

  // Close server and verify daemon.json is removed cleanly
  await instance.close();
  assert.equal(fs.existsSync(daemonPath), false);
});

test('Standalone HTTP server enforces Host/Origin security, serves service & delivery APIs, long-polls, and renders all 6 demo scenarios', async (t) => {
  const tmp = makeTempDir('agy-runner-http-');
  const dataDir = path.join(tmp, 'data');
  const workspace = path.join(tmp, 'web-proj');
  fs.mkdirSync(workspace, { recursive: true });
  writeTestHttpService(workspace, 'svc.mjs');
  writeTestBuildScript(workspace, 'build.mjs');

  const svcPort = await getFreePort();
  const instance = await startStandaloneServer({
    port: 0,
    dataDir,
    defaultWorkspacePath: workspace,
  });

  t.after(async () => {
    await instance.close();
    fs.rmSync(tmp, { recursive: true, force: true });
  });

  const origin = `http://127.0.0.1:${instance.port}`;
  const postApi = async (route, body, extraHeaders = {}) => {
    const res = await fetch(`${origin}${route}`, {
      method: 'POST',
      headers: {
        Origin: origin,
        'Content-Type': 'application/json',
        ...extraHeaders,
      },
      body: JSON.stringify(body),
    });
    return { status: res.status, data: await res.json() };
  };

  // 1) Static assets
  const indexRes = await fetch(`${origin}/`);
  assert.equal(indexRes.status, 200);
  assert.match(indexRes.headers.get('content-type') || '', /text\/html/);
  assert.equal(indexRes.headers.get('x-content-type-options'), 'nosniff');

  const preloadRes = await fetch(`${origin}/preload.js`);
  assert.equal(preloadRes.status, 200);

  // 2) Host / Origin / Method / Content-Type / URL scheme checks
  const badHostStatus = await new Promise((resolve, reject) => {
    const socket = net.createConnection({ host: '127.0.0.1', port: instance.port }, () => {
      socket.write(
        'POST /api/state HTTP/1.1\r\nHost: evil.example.com\r\nOrigin: http://evil.example.com\r\nContent-Type: application/json\r\nContent-Length: 2\r\nConnection: close\r\n\r\n{}',
      );
    });
    let raw = '';
    socket.setEncoding('utf8');
    socket.on('data', (chunk) => {
      raw += chunk;
    });
    socket.on('end', () => {
      const m = /^HTTP\/1\.1 (\d+)/.exec(raw);
      resolve(m ? Number(m[1]) : 0);
    });
    socket.on('error', reject);
  });
  assert.equal(badHostStatus, 403);

  const missingOrigin = await fetch(`${origin}/api/state`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: '{}',
  });
  assert.equal(missingOrigin.status, 403);

  const evilOrigin = await postApi('/api/state', {}, { Origin: 'http://evil.attacker.local' });
  assert.equal(evilOrigin.status, 403);

  const wrongMethod = await fetch(`${origin}/api/state`, { method: 'GET' });
  assert.equal(wrongMethod.status, 405);

  const wrongContentType = await fetch(`${origin}/api/state`, {
    method: 'POST',
    headers: { Origin: origin, 'Content-Type': 'text/plain' },
    body: '{}',
  });
  assert.equal(wrongContentType.status, 400);

  const blockedFileUrl = await postApi('/api/open-external', { url: 'file:///etc/passwd' });
  assert.equal(blockedFileUrl.status, 400);
  assert.equal(blockedFileUrl.data.ok, false);

  // 3) Real project lifecycle: /api/state, /api/service/action, /api/delivery/action, /api/events
  instance.runtime.registryStore.registerProject({
    workspacePath: workspace,
    displayName: 'Standalone Test App',
    services: [
      {
        id: 'web',
        name: 'Web',
        command: `"${process.execPath}" svc.mjs`,
        expectedPort: svcPort,
        protocol: 'http',
        env: { PORT: String(svcPort) },
      },
    ],
    deliveries: [
      {
        id: 'site',
        name: 'Static Site',
        command: `"${process.execPath}" build.mjs`,
        artifactPatterns: ['dist/index.html'],
        postActions: [{ id: 'preview', label: '预览', kind: 'preview_static', target: 'dist' }],
      },
    ],
  });

  const regState = await postApi('/api/state', { workspacePath: workspace });
  assert.equal(regState.status, 200);
  assert.equal(regState.data.view.registered, true);
  assert.equal(regState.data.view.services[0].status, 'stopped');
  assert.equal(regState.data.view.deliveries[0].status, 'idle');

  // Long-poll /api/events while starting service
  const eventWaiter = postApi('/api/events', {
    workspacePath: workspace,
    since: regState.data.version,
    timeoutMs: 5000,
  });

  const startRes = await postApi('/api/service/action', {
    workspacePath: workspace,
    itemId: 'web',
    action: 'start',
  });
  assert.equal(startRes.status, 200);
  assert.equal(startRes.data.ok, true);
  assert.equal(startRes.data.view.services[0].status, 'running');
  assert.equal(startRes.data.view.services[0].activePort, svcPort);

  const eventData = await eventWaiter;
  assert.equal(eventData.status, 200);
  assert.equal(eventData.data.changed, true);
  assert.ok(eventData.data.version > regState.data.version);

  // Stop service
  const stopRes = await postApi('/api/service/action', {
    workspacePath: workspace,
    itemId: 'web',
    action: 'stop',
  });
  assert.equal(stopRes.status, 200);
  assert.equal(stopRes.data.view.services[0].status, 'stopped');

  // Build delivery & run static preview action end-to-end
  const buildRes = await postApi('/api/delivery/action', {
    workspacePath: workspace,
    itemId: 'site',
    action: 'build',
  });
  assert.equal(buildRes.status, 200);
  assert.equal(buildRes.data.ok, true);
  assert.equal(buildRes.data.view.deliveries[0].status, 'delivered');
  assert.equal(buildRes.data.view.deliveries[0].artifact.name, 'index.html');

  const previewRes = await postApi('/api/delivery/action', {
    workspacePath: workspace,
    itemId: 'site',
    action: 'post_action',
    postActionId: 'preview',
  });
  assert.equal(previewRes.status, 200);
  assert.equal(previewRes.data.ok, true);
  assert.match(previewRes.data.previewUrl, /^http:\/\/127\.0\.0\.1:\d+$/);

  const servedHtml = await (await fetch(`${previewRes.data.previewUrl}/`)).text();
  assert.ok(servedHtml.includes('STATIC_PREVIEW_OK'));

  // 4) ?demo=1 mode across all 6 scenarios
  assert.equal(DEMO_SCENARIOS.length, 6);
  const expectedScenarioChecks = {
    unregistered: (view) => assert.equal(view.registered, false),
    daily: (view) => {
      assert.equal(view.registered, true);
      assert.equal(view.services[0].driftedFromPort, 5173);
      assert.equal(view.services[0].activePort, 5174);
      assert.equal(view.deliveries[0].status, 'delivered');
    },
    'wild-and-conflict': (view) => {
      assert.equal(view.services[0].external, true);
      assert.equal(view.services[1].status, 'conflict');
      assert.equal(view.services[2].conflictKind, 'worktree');
    },
    'error-self-heal': (view) => {
      assert.equal(view.services[0].status, 'error');
      assert.equal(view.services[0].errorSummary, '启动失败 (1)');
      assert.equal(view.services[1].errorSummary, '探针超时');
      assert.equal(view.deliveries[0].errorSummary, '未产出新文件');
    },
    'worktree-global': (view) => {
      assert.equal(view.isWorktree, true);
      assert.ok(view.inheritedFrom);
      assert.equal(view.otherRunning.length, 2);
    },
    'multi-repo': (view) => {
      assert.equal(view.registered, true);
      assert.equal(view.repos.length, 5);
      assert.deepEqual(view.uiPrefs.collapsedRepos, ['desktop-app']);
      assert.deepEqual(view.uiPrefs.hiddenRepos, ['admin-portal', 'docs-site']);
      assert.deepEqual(view.uiPrefs.startupExcludedItems, ['web-client:storybook']);
      assert.equal(view.uiPrefs.ptFilter, null);
      assert.equal(view.services.find((s) => s.id === 'vite-web')?.driftedFromPort, 5173);
      assert.equal(view.services.find((s) => s.id === 'docs-dev')?.status, 'running');
      assert.equal(view.otherRunning.length, 2);
    },
  };

  for (const scenario of DEMO_SCENARIOS) {
    const demoRes = await postApi(`/api/state?demo=1&scenario=${encodeURIComponent(scenario.id)}`, {});
    assert.equal(demoRes.status, 200);
    assert.equal(demoRes.data.demo, true);
    assert.equal(demoRes.data.activeScenario, scenario.id);
    assert.equal(demoRes.data.scenarios.length, 6);
    expectedScenarioChecks[scenario.id](demoRes.data.view);
  }
});

test('powertools-slot-provider handles op:render (empty & registered) and op:action (handler + NDJSON stdio)', async (t) => {
  const tmp = makeTempDir('agy-runner-slot-');
  const dataDir = path.join(tmp, 'data');
  const emptyWs = path.join(tmp, 'empty-ws');
  const regWs = path.join(tmp, 'reg-ws');
  fs.mkdirSync(emptyWs, { recursive: true });
  fs.mkdirSync(regWs, { recursive: true });
  writeTestHttpService(regWs, 'svc.mjs');
  writeTestBuildScript(regWs, 'build.mjs');

  const svcPort = await getFreePort();
  const instance = await startStandaloneServer({
    port: 0,
    dataDir,
    defaultWorkspacePath: regWs,
  });

  const openedUrls = [];
  const revealedPaths = [];
  const handler = createSlotProviderHandler({
    dataDir,
    openUrl: async (url) => {
      openedUrls.push(url);
      return { ok: true };
    },
    revealPath: async (filePath) => {
      revealedPaths.push(filePath);
      return { ok: true };
    },
  });

  t.after(async () => {
    await instance.close();
    fs.rmSync(tmp, { recursive: true, force: true });
  });

  const ALLOWED_SLOT_ICONS = new Set([
    'folder', 'worktree', 'branch', 'git', 'refresh', 'pull', 'push', 'commit', 'check', 'alert', 'sparkles', 'panel',
  ]);
  const assertCompactSingleLine = (row) => {
    assert.deepEqual(row.badges, []);
    assert.equal(ALLOWED_SLOT_ICONS.has(row.icon), true, `Unsupported row icon: ${row.icon}`);
    for (const act of row.actions) {
      if (act.icon !== undefined) {
        assert.equal(ALLOWED_SLOT_ICONS.has(act.icon), true, `Unsupported action icon: ${act.icon}`);
      }
      assert.equal(
        Boolean(act.label) || ALLOWED_SLOT_ICONS.has(act.icon),
        true,
        `Action ${act.id} must have a label or whitelisted icon`,
      );
    }
  };

  // 1) Empty / unregistered project render
  const emptyRender = await handler({
    id: 'r-empty',
    op: 'render',
    slot: 'overview',
    language: 'zh-CN',
    workspacePaths: [emptyWs],
  });
  assert.equal(emptyRender.id, 'r-empty');
  assert.equal(emptyRender.ok, true);
  assert.equal(emptyRender.hidden, false);
  assert.equal(emptyRender.title, '运行与交付');
  assert.equal(emptyRender.badge, '未注册');
  assert.equal(emptyRender.rows.length, 1);
  assert.equal(emptyRender.rows[0].id, 'ai-register');
  assertCompactSingleLine(emptyRender.rows[0]);
  assert.equal(emptyRender.rows[0].actions[0].tooltip, 'AI 注册');

  // Non-overview slot is hidden
  const composerRender = await handler({
    id: 'r-comp',
    op: 'render',
    slot: 'composer',
    workspacePaths: [emptyWs],
  });
  assert.equal(composerRender.hidden, true);

  // 2) Registered project render + actions bridged via live daemon
  instance.runtime.registryStore.registerProject({
    workspacePath: regWs,
    displayName: 'Slot App',
    services: [
      {
        id: 'web',
        name: 'Web',
        command: `"${process.execPath}" svc.mjs`,
        expectedPort: svcPort,
        protocol: 'http',
        env: { PORT: String(svcPort) },
      },
    ],
    deliveries: [
      {
        id: 'site',
        name: 'Site',
        command: `"${process.execPath}" build.mjs`,
        artifactPatterns: ['dist/index.html'],
      },
    ],
  });

  const regRender = await handler({
    id: 'r-reg',
    op: 'render',
    slot: 'overview',
    language: 'zh-CN',
    workspacePaths: [regWs],
  });
  assert.equal(regRender.ok, true);
  assert.equal(regRender.hidden, false);
  assert.equal(regRender.badge, '0/1');
  assert.equal(regRender.rows.length, 2);
  assertCompactSingleLine(regRender.rows[0]);
  assertCompactSingleLine(regRender.rows[1]);
  assert.equal(regRender.rows[0].icon, 'commit');
  assert.equal(regRender.rows[0].actions[0].id, 'start:web');
  assert.equal(regRender.rows[0].actions[0].label, '启动');
  assert.equal(regRender.rows[0].actions[0].tooltip, '启动');
  assert.equal(regRender.rows[1].icon, 'folder');
  assert.equal(regRender.rows[1].actions[0].id, 'build:site');
  assert.equal(regRender.rows[1].actions[0].label, '打包');
  assert.equal(regRender.rows[1].actions[0].tooltip, '打包');

  // Windows-style workspace paths (file:///d%3A/... and /d:/...) resolve identically
  if (process.platform === 'win32') {
    const slashWs = `/${regWs[0].toLowerCase()}${regWs.slice(1).replace(/\\/g, '/')}`;
    const uriWs = `file:///${regWs[0].toLowerCase()}%3A${regWs.slice(2).replace(/\\/g, '/')}`;
    for (const candidateWs of [slashWs, uriWs]) {
      const winRender = await handler({
        id: 'r-win-ws',
        op: 'render',
        slot: 'overview',
        language: 'zh-CN',
        workspacePaths: [candidateWs],
      });
      assert.equal(winRender.badge, '0/1');
      assert.equal(winRender.rows.length, 2);
      assertCompactSingleLine(winRender.rows[0]);
      assertCompactSingleLine(winRender.rows[1]);
    }
  }

  // Action: open-panel
  const openPanelRes = await handler({
    id: 'a-panel',
    op: 'action',
    actionId: 'open-panel',
    workspacePaths: [regWs],
  });
  assert.equal(openPanelRes.ok, true);
  assert.deepEqual(openPanelRes.openSidecar, { title: 'AGY Runner', sidecarId: 'runner' });

  // Action: start:web -> open-url:web -> stop:web
  const startAct = await handler({
    id: 'a-start',
    op: 'action',
    actionId: 'start:web',
    workspacePaths: [regWs],
  });
  assert.equal(startAct.ok, true);
  assert.equal(startAct.refresh, true);

  const runningRender = await handler({
    id: 'r-running',
    op: 'render',
    slot: 'overview',
    language: 'zh-CN',
    workspacePaths: [regWs],
  });
  assert.equal(runningRender.badge, '1/1');
  assert.equal(runningRender.badgeTone, 'ok');
  assertCompactSingleLine(runningRender.rows[0]);
  assert.equal(runningRender.rows[0].actions[0].id, 'open-url:web');
  assert.equal(runningRender.rows[0].actions[0].label, '预览');
  assert.equal(runningRender.rows[0].actions[1].id, 'stop:web');
  assert.equal(runningRender.rows[0].actions[1].label, '停止');

  const openUrlAct = await handler({
    id: 'a-url',
    op: 'action',
    actionId: 'open-url:web',
    workspacePaths: [regWs],
  });
  assert.equal(openUrlAct.ok, true);
  assert.equal(openedUrls.length, 1);
  assert.equal(openedUrls[0], `http://localhost:${svcPort}`);

  const stopAct = await handler({
    id: 'a-stop',
    op: 'action',
    actionId: 'stop:web',
    workspacePaths: [regWs],
  });
  assert.equal(stopAct.ok, true);

  // Action: build:site -> reveal:site
  const buildAct = await handler({
    id: 'a-build',
    op: 'action',
    actionId: 'build:site',
    workspacePaths: [regWs],
  });
  assert.equal(buildAct.ok, true);
  assert.equal(buildAct.refresh, true);

  const revealAct = await handler({
    id: 'a-reveal',
    op: 'action',
    actionId: 'reveal:site',
    workspacePaths: [regWs],
  });
  assert.equal(revealAct.ok, true);
  assert.equal(revealedPaths.length, 1);
  assert.ok(revealedPaths[0].endsWith(path.join('dist', 'index.html')));

  // 3) Direct NDJSON stdio process smoke check
  const slotProc = spawn(process.execPath, [SLOT_PROVIDER_PATH], {
    cwd: REPO_ROOT,
    env: { ...process.env, AGY_RUNNER_DATA_DIR: dataDir },
    stdio: ['pipe', 'pipe', 'pipe'],
  });
  t.after(() => {
    if (slotProc.exitCode === null) {
      slotProc.kill('SIGTERM');
    }
  });

  const stdioLinePromise = new Promise((resolve, reject) => {
    let acc = '';
    const timer = setTimeout(() => reject(new Error('Slot provider stdio timeout')), 4000);
    slotProc.stdout.setEncoding('utf8');
    slotProc.stdout.on('data', (chunk) => {
      acc += chunk;
      const nl = acc.indexOf('\n');
      if (nl !== -1) {
        clearTimeout(timer);
        resolve(JSON.parse(acc.slice(0, nl)));
      }
    });
  });

  slotProc.stdin.write(
    `${JSON.stringify({ id: 'stdio-1', op: 'action', actionId: 'refresh', workspacePaths: [regWs] })}\n`,
  );
  const stdioResp = await stdioLinePromise;
  assert.equal(stdioResp.id, 'stdio-1');
  assert.equal(stdioResp.ok, true);
  assert.equal(stdioResp.refresh, true);
  slotProc.stdin.end();
});

test('Sidecar HTML uses classic script and compatible CSP for iframe loading', () => {
  const htmlPath = path.join(REPO_ROOT, 'sidecars', 'runner', 'public', 'index.html');
  const appJsPath = path.join(REPO_ROOT, 'sidecars', 'runner', 'public', 'app.js');
  const html = fs.readFileSync(htmlPath, 'utf8');
  const appJs = fs.readFileSync(appJsPath, 'utf8');

  assert.doesNotMatch(html, /type\s*=\s*["']module["']/i);
  assert.doesNotMatch(html, /script-src\s+'self'/i);
  assert.match(html, /<script\s+src="\/preload\.js"><\/script>/);
  assert.match(html, /<script\s+defer\s+src="\/app\.js"><\/script>/);

  // Must compile cleanly as a classic script (no top-level import/export)
  assert.doesNotThrow(() => new vm.Script(appJs, { filename: 'app.js' }));
});

test('/internal/ai-handoff and powertools ai-register forward conversationId and dispatch cleanly', async (t) => {
  const tmp = makeTempDir('agy-runner-handoff-');
  const dataDir = path.join(tmp, 'data');
  const workspace = path.join(tmp, 'empty-ws');
  fs.mkdirSync(workspace, { recursive: true });

  const instance = await startStandaloneServer({
    port: 0,
    dataDir,
    defaultWorkspacePath: workspace,
  });

  t.after(async () => {
    await instance.close();
    fs.rmSync(tmp, { recursive: true, force: true });
  });

  // 1) Direct /internal/ai-handoff call with bearer token
  const daemonInfo = JSON.parse(fs.readFileSync(path.join(dataDir, 'daemon.json'), 'utf8'));
  const internalRes = await fetch(`http://127.0.0.1:${daemonInfo.port}/internal/ai-handoff`, {
    method: 'POST',
    headers: {
      Authorization: `Bearer ${daemonInfo.token}`,
      'Content-Type': 'application/json',
    },
    body: JSON.stringify({
      workspacePath: workspace,
      mode: 'register',
      conversationId: 'conv-abc',
    }),
  });
  assert.equal(internalRes.status, 200);
  const internalData = await internalRes.json();
  assert.equal(internalData.ok, true);
  assert.equal(internalData.handoffMode, 'register');
  assert.ok(internalData.prompt.includes('runner_register_project'));
  assert.equal(typeof internalData.dispatched, 'boolean');

  // 2) Slot provider ai-register forwards conversationId to daemon /internal/ai-handoff
  const capturedCalls = [];
  const mockFetch = async (url, init) => {
    capturedCalls.push({ url, body: JSON.parse(init.body) });
    return {
      ok: true,
      status: 200,
      text: async () => JSON.stringify({ ok: true, dispatched: true, mode: 'current_conversation' }),
    };
  };
  const slotHandler = createSlotProviderHandler({
    dataDir,
    fetchImpl: mockFetch,
  });
  const slotRes = await slotHandler({
    id: 'a-ai-reg',
    op: 'action',
    actionId: 'ai-register',
    conversationId: 'conv-slot-1',
    workspacePaths: [workspace],
    language: 'zh-CN',
  });
  assert.equal(slotRes.ok, true);
  assert.equal(slotRes.message, '已发给当前对话');
  assert.equal(slotRes.openSidecar, undefined);
  assert.equal(capturedCalls.length, 1);
  assert.ok(capturedCalls[0].url.endsWith('/internal/ai-handoff'));
  assert.equal(capturedCalls[0].body.mode, 'register');
  assert.equal(capturedCalls[0].body.conversationId, 'conv-slot-1');
});
