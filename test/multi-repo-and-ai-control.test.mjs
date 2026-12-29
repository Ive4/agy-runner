import assert from 'node:assert/strict';
import fs from 'node:fs';
import net from 'node:net';
import os from 'node:os';
import path from 'node:path';
import test from 'node:test';
import { createMcpServer } from '../mcp/server.mjs';
import { startStandaloneServer } from '../sidecars/runner/main.mjs';
import { createSlotProviderHandler } from '../sidecars/runner/powertools-slot-provider.mjs';
import { computeProjectId, resolveUiPrefsPath } from '../src/core/paths.mjs';
import { createProcessManager } from '../src/core/process-manager.mjs';
import { createRegistryStore } from '../src/core/registry-store.mjs';
import { createUiPrefsStore, makeItemPrefKey } from '../src/core/ui-prefs-store.mjs';

const ALLOWED_SLOT_ICONS = new Set([
  'folder', 'worktree', 'branch', 'git', 'refresh', 'pull', 'push', 'commit', 'check', 'alert', 'sparkles', 'panel',
]);

function makeTempDir(prefix = 'agy-runner-mr-') {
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

function writeTestHttpService(dir, filename = 'svc.mjs', body = 'ok') {
  const filePath = path.join(dir, filename);
  fs.writeFileSync(
    filePath,
    `import http from 'node:http';
const port = Number(process.env.PORT || 0);
const srv = http.createServer((_req, res) => {
  res.writeHead(200, { 'Content-Type': 'text/plain; charset=utf-8' });
  res.end(${JSON.stringify(body)});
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

function writeFailingScript(dir, filename = 'fail.mjs') {
  const filePath = path.join(dir, filename);
  fs.writeFileSync(
    filePath,
    `console.error('BOOT_FAIL_MARKER_LINE_1');
console.error('BOOT_FAIL_MARKER_LINE_2');
process.exit(2);
`,
  );
  return filePath;
}

function initFakeGitRepo(dir, branch = 'main') {
  const gitDir = path.join(dir, '.git');
  fs.mkdirSync(gitDir, { recursive: true });
  fs.writeFileSync(path.join(gitDir, 'HEAD'), `ref: refs/heads/${branch}\n`, 'utf8');
}

function assertSlotContract(renderRes) {
  for (const act of renderRes.headerActions || []) {
    if (act.icon !== undefined) {
      assert.equal(ALLOWED_SLOT_ICONS.has(act.icon), true, `Unsupported headerAction icon: ${act.icon}`);
    }
    assert.equal(Boolean(act.label) || ALLOWED_SLOT_ICONS.has(act.icon), true, `Header action ${act.id} must have a label or whitelisted icon`);
  }
  for (const row of renderRes.rows || []) {
    assert.deepEqual(row.badges, [], `Row ${row.id} must have badges: []`);
    assert.equal(ALLOWED_SLOT_ICONS.has(row.icon), true, `Unsupported row icon: ${row.icon}`);
    for (const act of row.actions || []) {
      if (act.icon !== undefined) {
        assert.equal(ALLOWED_SLOT_ICONS.has(act.icon), true, `Unsupported row action icon: ${act.icon}`);
      }
      assert.equal(Boolean(act.label) || ALLOWED_SLOT_ICONS.has(act.icon), true, `Row action ${act.id} must have a label or whitelisted icon`);
    }
  }
}

test('ui-prefs-store: defaults, declarative ops, and atomic persistence', (t) => {
  const tmp = makeTempDir('agy-runner-prefs-');
  const dataDir = path.join(tmp, 'data');
  const workspace = path.join(tmp, 'mono');
  fs.mkdirSync(workspace, { recursive: true });
  t.after(() => fs.rmSync(tmp, { recursive: true, force: true }));

  assert.equal(makeItemPrefKey('web', 'vite'), 'web:vite');
  assert.equal(makeItemPrefKey(null, 'vite'), 'vite');

  const store = createUiPrefsStore({ dataDir });
  const project = {
    repos: [
      { id: 'web-client', name: 'web-client', path: 'web-client' },
      { id: 'api-gateway', name: 'api-gateway', path: 'api-gateway' },
      { id: 'docs-site', name: 'docs-site', path: 'docs-site', defaultHidden: true },
    ],
    services: [
      { id: 'vite', repo: 'web-client', name: 'Vite', command: 'pnpm dev' },
      { id: 'storybook', repo: 'web-client', name: 'Storybook', command: 'pnpm sb', autoStart: false },
      { id: 'api', repo: 'api-gateway', name: 'API', command: 'node api.mjs' },
    ],
  };

  // Defaults derived from defaultHidden & autoStart:false before any file is saved
  const defaults = store.getPrefs(workspace, project);
  assert.equal(defaults.schemaVersion, 1);
  assert.equal(defaults.updatedAt, null);
  assert.deepEqual(defaults.collapsedRepos, []);
  assert.deepEqual(defaults.hiddenRepos, ['docs-site']);
  assert.deepEqual(defaults.hiddenItems, []);
  assert.deepEqual(defaults.startupExcludedItems, ['web-client:storybook']);
  assert.equal(defaults.ptFilter, null);

  // onlyRepos + collapseRepos + hideItems + ptFilter
  const step1 = store.updatePrefs(workspace, {
    onlyRepos: ['web-client'],
    collapseRepos: ['web-client'],
    hideItems: ['web-client:storybook'],
    ptFilter: 'service',
  }, project);
  assert.ok(typeof step1.updatedAt === 'string' && step1.updatedAt.length > 0);
  assert.deepEqual(step1.hiddenRepos, ['api-gateway', 'docs-site']);
  assert.deepEqual(step1.collapsedRepos, ['web-client']);
  assert.deepEqual(step1.hiddenItems, ['web-client:storybook']);
  assert.equal(step1.ptFilter, 'service');

  // Verify atomic persistence on disk (no stray .tmp files)
  const prefsPath = resolveUiPrefsPath(dataDir, computeProjectId(workspace));
  assert.equal(fs.existsSync(prefsPath), true);
  const prefsDirFiles = fs.readdirSync(path.dirname(prefsPath));
  assert.equal(prefsDirFiles.some((f) => f.endsWith('.tmp')), false);
  const persisted = JSON.parse(fs.readFileSync(prefsPath, 'utf8'));
  assert.deepEqual(persisted.hiddenRepos, ['api-gateway', 'docs-site']);

  // showRepos, hideRepos, expandRepos, showItems, setAutoStart
  const step2 = store.updatePrefs(workspace, {
    showRepos: ['api-gateway'],
    hideRepos: ['web-client'],
    expandRepos: ['web-client'],
    showItems: ['web-client:storybook'],
    setAutoStart: {
      'web-client:storybook': true,
      api: false, // bare id resolves to api-gateway:api
    },
    ptFilter: 'delivery',
  }, project);
  assert.deepEqual(step2.hiddenRepos, ['docs-site', 'web-client']);
  assert.deepEqual(step2.collapsedRepos, []);
  assert.deepEqual(step2.hiddenItems, []);
  assert.deepEqual(step2.startupExcludedItems, ['api-gateway:api']);
  assert.equal(step2.ptFilter, 'delivery');

  // Reset restores project defaults
  const afterReset = store.updatePrefs(workspace, { reset: true }, project);
  assert.deepEqual(afterReset.hiddenRepos, ['docs-site']);
  assert.deepEqual(afterReset.collapsedRepos, []);
  assert.deepEqual(afterReset.hiddenItems, []);
  assert.deepEqual(afterReset.startupExcludedItems, ['web-client:storybook']);
  assert.equal(afterReset.ptFilter, null);
});

test('registry-store: explicit repos[] enrichment, depth-1 multi-repo discovery, collision-safe IDs, and child upsertItem', (t) => {
  const tmp = makeTempDir('agy-runner-reg-mr-');
  const dataDir = path.join(tmp, 'data');
  t.after(() => fs.rmSync(tmp, { recursive: true, force: true }));

  const store = createRegistryStore({ dataDir });

  // 1) Explicit repos[] enrichment on a monorepo root
  const monoWs = path.join(tmp, 'mono-explicit');
  fs.mkdirSync(path.join(monoWs, 'apps', 'web'), { recursive: true });
  fs.mkdirSync(path.join(monoWs, 'apps', 'api'), { recursive: true });
  initFakeGitRepo(path.join(monoWs, 'apps', 'web'), 'feat/ui');
  initFakeGitRepo(path.join(monoWs, 'apps', 'api'), 'main');

  store.registerProject({
    workspacePath: monoWs,
    displayName: 'Mono Platform',
    repos: [
      { id: 'web', name: 'Web App', path: 'apps/web' },
      { id: 'api', name: 'API', path: 'apps/api', defaultHidden: true },
    ],
    services: [
      { id: 'web-dev', repo: 'web', name: 'Web', command: 'pnpm dev', cwd: 'apps/web', expectedPort: 5173 },
      { id: 'sb', repo: 'web', name: 'Storybook', command: 'pnpm sb', cwd: 'apps/web', autoStart: false },
    ],
    deliveries: [
      { id: 'web-dist', repo: 'web', name: 'Dist', command: 'pnpm build', artifactPatterns: ['dist/**'] },
    ],
  });

  const monoLoaded = store.getProject(monoWs);
  assert.equal(monoLoaded.configSource, 'workspace');
  assert.equal(monoLoaded.repos.length, 2);
  assert.equal(monoLoaded.repos[0].branch, 'feat/ui');
  assert.equal(monoLoaded.repos[0].isWorktree, false);
  assert.equal(monoLoaded.repos[1].branch, 'main');
  assert.equal(monoLoaded.repos[1].defaultHidden, true);
  assert.equal(monoLoaded.services[1].autoStart, false);

  // 2) Depth-1 child .agents/agy-runner.json multi-repo discovery (no root config, no root .git)
  const parentWs = path.join(tmp, 'multi-parent');
  const childA = path.join(parentWs, 'app-a');
  const childB = path.join(parentWs, 'app-b');
  const ignoredHidden = path.join(parentWs, '.hidden-repo');
  const ignoredNm = path.join(parentWs, 'node_modules', 'pkg');
  fs.mkdirSync(path.join(childA, '.agents'), { recursive: true });
  fs.mkdirSync(path.join(childB, '.agents'), { recursive: true });
  fs.mkdirSync(path.join(ignoredHidden, '.agents'), { recursive: true });
  fs.mkdirSync(path.join(ignoredNm, '.agents'), { recursive: true });
  initFakeGitRepo(childA, 'feat/alpha');
  initFakeGitRepo(childB, 'release/beta');

  fs.writeFileSync(
    path.join(childA, '.agents', 'agy-runner.json'),
    JSON.stringify({
      schemaVersion: 1,
      displayName: 'Alpha Web',
      services: [
        { id: 'web', name: 'Web A', command: 'pnpm dev', cwd: 'packages/ui', expectedPort: 5173, dependsOn: ['api'] },
        { id: 'api', name: 'API A', command: 'node api.mjs', expectedPort: 3000 },
      ],
      deliveries: [
        { id: 'dist', name: 'Dist A', command: 'pnpm build', artifactPatterns: ['dist/**'] },
      ],
    }, null, 2),
  );
  fs.writeFileSync(
    path.join(childB, '.agents', 'agy-runner.json'),
    JSON.stringify({
      schemaVersion: 1,
      displayName: 'Beta Admin',
      services: [
        { id: 'web', name: 'Web B', command: 'pnpm dev', expectedPort: 5174 },
      ],
      deliveries: [],
    }, null, 2),
  );
  fs.writeFileSync(
    path.join(ignoredHidden, '.agents', 'agy-runner.json'),
    JSON.stringify({ schemaVersion: 1, displayName: 'Hidden', services: [{ id: 'x', name: 'X', command: 'echo x' }], deliveries: [] }),
  );

  const discovered = store.getProject(parentWs);
  assert.ok(discovered);
  assert.equal(discovered.configSource, 'multi-repo-discovered');
  assert.equal(discovered.repos.length, 2);
  assert.deepEqual(
    discovered.repos.map((r) => ({ id: r.id, name: r.name, branch: r.branch })),
    [
      { id: 'app-a', name: 'Alpha Web', branch: 'feat/alpha' },
      { id: 'app-b', name: 'Beta Admin', branch: 'release/beta' },
    ],
  );

  // Collision-safe IDs: 'web' appears in both -> 'app-a:web' and 'app-b:web'; unique 'api' stays 'api'
  const svcById = new Map(discovered.services.map((s) => [s.id, s]));
  assert.ok(svcById.has('app-a:web'));
  assert.ok(svcById.has('app-b:web'));
  assert.ok(svcById.has('api'));
  assert.equal(svcById.get('app-a:web').repo, 'app-a');
  assert.equal(svcById.get('app-a:web').cwd, 'app-a/packages/ui');
  assert.deepEqual(svcById.get('app-a:web').dependsOn, ['api']);
  assert.equal(svcById.get('app-b:web').cwd, 'app-b');
  assert.equal(discovered.deliveries[0].id, 'dist');
  assert.equal(discovered.deliveries[0].repo, 'app-a');
  assert.equal(discovered.deliveries[0].cwd, 'app-a');

  // upsertItem on multi-repo-discovered updates child config & strips child cwd/id prefixes
  const updatedDiscovered = store.upsertItem({
    workspacePath: parentWs,
    kind: 'service',
    item: {
      id: 'app-a:web',
      repo: 'app-a',
      name: 'Web A Renamed',
      command: 'pnpm dev --host',
      cwd: 'app-a/packages/ui-v2',
      expectedPort: 5188,
    },
  });
  assert.equal(updatedDiscovered.configSource, 'multi-repo-discovered');
  assert.equal(fs.existsSync(path.join(parentWs, '.agents', 'agy-runner.json')), false);

  const childAConfig = JSON.parse(fs.readFileSync(path.join(childA, '.agents', 'agy-runner.json'), 'utf8'));
  const childAWeb = childAConfig.services.find((s) => s.id === 'web');
  assert.ok(childAWeb, 'Child config must keep raw unprefixed id "web"');
  assert.equal(childAWeb.name, 'Web A Renamed');
  assert.equal(childAWeb.command, 'pnpm dev --host');
  assert.equal(childAWeb.cwd, 'packages/ui-v2');
  assert.equal(childAWeb.repo, undefined);
  assert.equal(childAWeb.expectedPort, 5188);

  // 3) Single-repo backward compatibility (no repos field written when empty)
  const singleWs = path.join(tmp, 'single-compat');
  fs.mkdirSync(singleWs, { recursive: true });
  store.registerProject({
    workspacePath: singleWs,
    displayName: 'Single App',
    services: [{ id: 'web', name: 'Web', command: 'node app.mjs', expectedPort: 4000 }],
    deliveries: [],
  });
  const singlePortable = JSON.parse(fs.readFileSync(path.join(singleWs, '.agents', 'agy-runner.json'), 'utf8'));
  assert.equal('repos' in singlePortable, false);
});

test('process-manager: controlScope (start_visible, stop_visible, start/stop_repos, stop_hidden, stop_all_global) & tailOutput on error/conflict', async (t) => {
  const tmp = makeTempDir('agy-runner-pm-scope-');
  const dataDir = path.join(tmp, 'data');
  const ws1 = path.join(tmp, 'ws-multi');
  const ws2 = path.join(tmp, 'ws-other');
  fs.mkdirSync(ws1, { recursive: true });
  fs.mkdirSync(ws2, { recursive: true });

  writeTestHttpService(ws1, 'svc.mjs');
  writeFailingScript(ws1, 'fail.mjs');
  writeTestHttpService(ws2, 'svc.mjs');

  const pWeb = await getFreePort();
  const pManual = await getFreePort();
  const pHiddenItem = await getFreePort();
  const pApi = await getFreePort();
  const pHiddenRepo = await getFreePort();
  const pConflict = await getFreePort();
  const pOtherWs = await getFreePort();

  // Occupy pConflict with an external TCP listener
  const blocker = net.createServer();
  await new Promise((resolve) => blocker.listen(pConflict, '127.0.0.1', resolve));

  const registryStore = createRegistryStore({ dataDir });
  const uiPrefsStore = createUiPrefsStore({ dataDir });
  const pm = createProcessManager({
    dataDir,
    registryStore,
    uiPrefsStore,
    skipLoginShell: true,
    readinessTimeoutMs: 5000,
    pollIntervalMs: 80,
  });

  t.after(async () => {
    await pm.dispose();
    await new Promise((resolve) => blocker.close(() => resolve()));
    fs.rmSync(tmp, { recursive: true, force: true });
  });

  registryStore.registerProject({
    workspacePath: ws1,
    displayName: 'Scope App',
    repos: [
      { id: 'web', name: 'web', path: '.' },
      { id: 'api', name: 'api', path: '.' },
      { id: 'docs', name: 'docs', path: '.', defaultHidden: true },
      { id: 'broken', name: 'broken', path: '.', defaultHidden: true },
    ],
    services: [
      {
        id: 'web-dev',
        repo: 'web',
        name: 'Web Dev',
        command: `"${process.execPath}" svc.mjs`,
        expectedPort: pWeb,
        protocol: 'http',
        env: { PORT: String(pWeb) },
      },
      {
        id: 'storybook',
        repo: 'web',
        name: 'Storybook',
        command: `"${process.execPath}" svc.mjs`,
        expectedPort: pManual,
        protocol: 'http',
        autoStart: false,
        env: { PORT: String(pManual) },
      },
      {
        id: 'hidden-helper',
        repo: 'web',
        name: 'Hidden Helper',
        command: `"${process.execPath}" svc.mjs`,
        expectedPort: pHiddenItem,
        protocol: 'http',
        env: { PORT: String(pHiddenItem) },
      },
      {
        id: 'api-srv',
        repo: 'api',
        name: 'API',
        command: `"${process.execPath}" svc.mjs`,
        expectedPort: pApi,
        protocol: 'http',
        env: { PORT: String(pApi) },
      },
      {
        id: 'docs-dev',
        repo: 'docs',
        name: 'Docs',
        command: `"${process.execPath}" svc.mjs`,
        expectedPort: pHiddenRepo,
        protocol: 'http',
        env: { PORT: String(pHiddenRepo) },
      },
      {
        id: 'crash-svc',
        repo: 'broken',
        name: 'Crasher',
        command: `"${process.execPath}" fail.mjs`,
        expectedPort: 0,
      },
      {
        id: 'conflict-svc',
        repo: 'broken',
        name: 'Conflict',
        command: `"${process.execPath}" svc.mjs`,
        expectedPort: pConflict,
        protocol: 'http',
        env: { PORT: String(pConflict) },
      },
    ],
    deliveries: [],
  });

  registryStore.registerProject({
    workspacePath: ws2,
    displayName: 'Other WS',
    services: [
      {
        id: 'other-web',
        name: 'Other Web',
        command: `"${process.execPath}" svc.mjs`,
        expectedPort: pOtherWs,
        protocol: 'http',
        env: { PORT: String(pOtherWs) },
      },
    ],
    deliveries: [],
  });

  // Hide one individual item in visible repo 'web'
  uiPrefsStore.updatePrefs(ws1, { hideItems: ['web:hidden-helper'] }, registryStore.getProject(ws1));

  // 1) start_visible starts only web-dev and api-srv; skips hidden repos/items & storybook (manual)
  const startVis = await pm.controlScope(ws1, { action: 'start_visible' });
  assert.equal(startVis.ok, true);
  assert.deepEqual(startVis.affected.map((s) => s.id).sort(), ['api-srv', 'web-dev']);
  assert.equal(startVis.affected.every((s) => s.status === 'running'), true);
  // Only manual autoStart-excluded visible item ('storybook') counts as skipped manual item
  assert.equal(startVis.skippedCount, 1);

  // 2) start_repos on hidden repo 'docs' starts docs-dev
  const startDocs = await pm.controlScope(ws1, { action: 'start_repos', repoIds: ['docs'] });
  assert.equal(startDocs.ok, true);
  assert.equal(startDocs.affected.length, 1);
  assert.equal(startDocs.affected[0].id, 'docs-dev');
  assert.equal(startDocs.affected[0].status, 'running');

  // 3) stop_visible stops web-dev & api-srv, leaving hidden docs-dev running!
  const stopVis = await pm.controlScope(ws1, { action: 'stop_visible' });
  assert.equal(stopVis.ok, true);
  assert.equal(stopVis.stoppedCount, 2);
  const viewAfterStopVis = await pm.getProjectView(ws1);
  assert.equal(viewAfterStopVis.services.find((s) => s.id === 'web-dev').status, 'stopped');
  assert.equal(viewAfterStopVis.services.find((s) => s.id === 'api-srv').status, 'stopped');
  assert.equal(viewAfterStopVis.services.find((s) => s.id === 'docs-dev').status, 'running');

  // 4) stop_hidden stops docs-dev while leaving a visible service running
  await pm.controlScope(ws1, { action: 'start_repos', repoIds: ['api'] });
  const stopHidden = await pm.controlScope(ws1, { action: 'stop_hidden' });
  assert.equal(stopHidden.ok, true);
  assert.equal(stopHidden.stoppedCount, 1);
  const viewAfterStopHidden = await pm.getProjectView(ws1);
  assert.equal(viewAfterStopHidden.services.find((s) => s.id === 'docs-dev').status, 'stopped');
  assert.equal(viewAfterStopHidden.services.find((s) => s.id === 'api-srv').status, 'running');

  // 5) stop_repos stops only targeted repo
  const stopApi = await pm.controlScope(ws1, { action: 'stop_repos', repoIds: ['api'] });
  assert.equal(stopApi.stoppedCount, 1);

  // 6) start_repos on 'broken' attaches tailOutput on error and conflict items
  const brokenRes = await pm.controlScope(ws1, { action: 'start_repos', repoIds: ['broken'] });
  const crashView = brokenRes.affected.find((s) => s.id === 'crash-svc');
  const conflictView = brokenRes.affected.find((s) => s.id === 'conflict-svc');
  assert.equal(crashView.status, 'error');
  assert.match(crashView.tailOutput, /BOOT_FAIL_MARKER_LINE_1/);
  assert.match(crashView.tailOutput, /BOOT_FAIL_MARKER_LINE_2/);
  assert.equal(conflictView.status, 'conflict');
  assert.equal(typeof conflictView.tailOutput, 'string');

  // 7) stop_all_global stops services across both ws1 and ws2
  await pm.startService(ws1, 'api-srv');
  await pm.startService(ws2, 'other-web');
  assert.equal(pm.getGlobalRunning().length, 2);

  const stopGlobal = await pm.controlScope(ws1, { action: 'stop_all_global' });
  assert.equal(stopGlobal.ok, true);
  assert.equal(stopGlobal.stoppedCount, 2);
  assert.equal(pm.getGlobalRunning().length, 0);
});

test('Standalone server: /api/ui-prefs/update, /api/item/update (validation + clean portable config + autoStart + restart), scoped /api/service/action, security, and demo multi-repo', async (t) => {
  const tmp = makeTempDir('agy-runner-srv-mr-');
  const dataDir = path.join(tmp, 'data');
  const workspace = path.join(tmp, 'srv-multi');
  fs.mkdirSync(workspace, { recursive: true });
  writeTestHttpService(workspace, 'svc.mjs', 'v1');
  writeTestHttpService(workspace, 'svc-v2.mjs', 'v2');

  const pWeb = await getFreePort();
  const pApi = await getFreePort();
  const pDocs = await getFreePort();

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

  // Security checks on new public routes & internal routes
  const noOriginPrefs = await fetch(`${origin}/api/ui-prefs/update`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: '{}',
  });
  assert.equal(noOriginPrefs.status, 403);

  const badCtItem = await fetch(`${origin}/api/item/update`, {
    method: 'POST',
    headers: { Origin: origin, 'Content-Type': 'text/plain' },
    body: '{}',
  });
  assert.equal(badCtItem.status, 400);

  const daemonInfo = JSON.parse(fs.readFileSync(path.join(dataDir, 'daemon.json'), 'utf8'));
  const unauthScope = await fetch(`http://127.0.0.1:${daemonInfo.port}/internal/control-scope`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ workspacePath: workspace, action: 'start_visible' }),
  });
  assert.equal(unauthScope.status, 401);

  const badAuthSetView = await fetch(`http://127.0.0.1:${daemonInfo.port}/internal/set-view`, {
    method: 'POST',
    headers: { Authorization: 'Bearer wrong-token', 'Content-Type': 'application/json' },
    body: JSON.stringify({ workspacePath: workspace, reset: true }),
  });
  assert.equal(badAuthSetView.status, 401);

  // Register multi-repo project
  instance.runtime.registryStore.registerProject({
    workspacePath: workspace,
    displayName: 'Server Multi',
    repos: [
      { id: 'web', name: 'web', path: '.' },
      { id: 'api', name: 'api', path: '.' },
      { id: 'docs', name: 'docs', path: '.', defaultHidden: true },
    ],
    services: [
      {
        id: 'web-dev',
        repo: 'web',
        name: 'Web',
        command: `"${process.execPath}" svc.mjs`,
        expectedPort: pWeb,
        protocol: 'http',
        env: { PORT: String(pWeb) },
      },
      {
        id: 'api-srv',
        repo: 'api',
        name: 'API',
        command: `"${process.execPath}" svc.mjs`,
        expectedPort: pApi,
        protocol: 'http',
        env: { PORT: String(pApi) },
      },
      {
        id: 'docs-dev',
        repo: 'docs',
        name: 'Docs',
        command: `"${process.execPath}" svc.mjs`,
        expectedPort: pDocs,
        protocol: 'http',
        env: { PORT: String(pDocs) },
      },
    ],
    deliveries: [],
  });

  // 1) /api/ui-prefs/update
  const prefsRes = await postApi('/api/ui-prefs/update', {
    workspacePath: workspace,
    patch: { collapseRepos: ['api'] },
  });
  assert.equal(prefsRes.status, 200);
  assert.equal(prefsRes.data.ok, true);
  assert.deepEqual(prefsRes.data.uiPrefs.collapsedRepos, ['api']);
  assert.deepEqual(prefsRes.data.view.uiPrefs.collapsedRepos, ['api']);

  // 2) /api/item/update validation errors
  const badKind = await postApi('/api/item/update', { workspacePath: workspace, kind: 'bogus', item: { id: 'x', name: 'X', command: 'echo x' } });
  assert.equal(badKind.status, 400);
  const emptyCmd = await postApi('/api/item/update', { workspacePath: workspace, kind: 'service', item: { id: 'web-dev', name: 'Web', command: '   ' } });
  assert.equal(emptyCmd.status, 400);

  // Start web-dev first, then update its command + autoStart:false + restart:true
  const startWeb = await postApi('/api/service/action', { workspacePath: workspace, action: 'start', itemId: 'web-dev' });
  assert.equal(startWeb.status, 200);
  assert.equal(await (await fetch(`http://127.0.0.1:${pWeb}/`)).text(), 'v1');

  // Pass extra runtime fields to verify server strips them before writing portable config
  const updateRes = await postApi('/api/item/update', {
    workspacePath: workspace,
    kind: 'service',
    item: {
      id: 'web-dev',
      repo: 'web',
      name: 'Web v2',
      command: `"${process.execPath}" svc-v2.mjs`,
      expectedPort: pWeb,
      protocol: 'http',
      status: 'running',
      activePort: pWeb,
      activeUrl: `http://localhost:${pWeb}`,
    },
    autoStart: false,
    restart: true,
  });
  assert.equal(updateRes.status, 200);
  assert.equal(updateRes.data.ok, true);
  assert.equal(updateRes.data.view.services.find((s) => s.id === 'web-dev').name, 'Web v2');
  assert.equal(updateRes.data.view.services.find((s) => s.id === 'web-dev').status, 'running');
  assert.ok(updateRes.data.view.uiPrefs.startupExcludedItems.includes('web:web-dev'));

  // Verify restarted service is now serving v2!
  assert.equal(await (await fetch(`http://127.0.0.1:${pWeb}/`)).text(), 'v2');

  // Verify .agents/agy-runner.json was NOT polluted with runtime fields
  const portableOnDisk = JSON.parse(fs.readFileSync(path.join(workspace, '.agents', 'agy-runner.json'), 'utf8'));
  const webOnDisk = portableOnDisk.services.find((s) => s.id === 'web-dev');
  assert.equal(webOnDisk.name, 'Web v2');
  assert.equal('status' in webOnDisk, false);
  assert.equal('activePort' in webOnDisk, false);
  assert.equal('activeUrl' in webOnDisk, false);

  // 3) Scoped /api/service/action (start_visible, start_repo, stop_hidden, stop_visible)
  await postApi('/api/service/action', { workspacePath: workspace, action: 'stop', itemId: 'web-dev' });
  const startVisRes = await postApi('/api/service/action', { workspacePath: workspace, action: 'start_visible' });
  assert.equal(startVisRes.status, 200);
  assert.equal(startVisRes.data.ok, true);
  assert.equal(startVisRes.data.skippedCount, 1); // web-dev excluded via autoStart:false
  assert.equal(startVisRes.data.view.services.find((s) => s.id === 'api-srv').status, 'running');
  assert.equal(startVisRes.data.view.services.find((s) => s.id === 'web-dev').status, 'stopped');
  assert.equal(startVisRes.data.view.services.find((s) => s.id === 'docs-dev').status, 'stopped');

  const startDocsRepo = await postApi('/api/service/action', { workspacePath: workspace, action: 'start_repo', repoId: 'docs' });
  assert.equal(startDocsRepo.status, 200);
  assert.equal(startDocsRepo.data.view.services.find((s) => s.id === 'docs-dev').status, 'running');

  const stopHiddenRes = await postApi('/api/service/action', { workspacePath: workspace, action: 'stop_hidden' });
  assert.equal(stopHiddenRes.status, 200);
  assert.equal(stopHiddenRes.data.stoppedCount, 1);
  assert.equal(stopHiddenRes.data.view.services.find((s) => s.id === 'docs-dev').status, 'stopped');
  assert.equal(stopHiddenRes.data.view.services.find((s) => s.id === 'api-srv').status, 'running');

  const stopVisRes = await postApi('/api/service/action', { workspacePath: workspace, action: 'stop_visible' });
  assert.equal(stopVisRes.status, 200);
  assert.equal(stopVisRes.data.stoppedCount, 1);

  // 4) Demo mode multi-repo handlers
  const demoState = await postApi('/api/state?demo=1&scenario=multi-repo', {});
  assert.equal(demoState.status, 200);
  assert.equal(demoState.data.view.repos.length, 5);

  const demoPrefs = await postApi('/api/ui-prefs/update?demo=1&scenario=multi-repo', {
    patch: { onlyRepos: ['web-client', 'api-gateway'] },
  });
  assert.equal(demoPrefs.status, 200);
  assert.deepEqual(demoPrefs.data.uiPrefs.hiddenRepos, ['desktop-app', 'admin-portal', 'docs-site']);

  const demoUpdateItem = await postApi('/api/item/update?demo=1&scenario=multi-repo', {
    kind: 'service',
    item: { id: 'worker', name: 'Worker Updated', command: 'pnpm worker:v2', expectedPort: 3009 },
    autoStart: false,
  });
  assert.equal(demoUpdateItem.status, 200);
  assert.equal(demoUpdateItem.data.view.services.find((s) => s.id === 'worker').name, 'Worker Updated');
  assert.ok(demoUpdateItem.data.view.uiPrefs.startupExcludedItems.includes('api-gateway:worker'));

  const demoStopHidden = await postApi('/api/service/action?demo=1&scenario=multi-repo', {
    action: 'stop_hidden',
  });
  assert.equal(demoStopHidden.status, 200);
  assert.equal(demoStopHidden.data.stoppedCount, 1); // docs-dev was running in hidden docs-site
  assert.equal(demoStopHidden.data.view.services.find((s) => s.id === 'docs-dev').status, 'stopped');
});

test('MCP: runner_control_scope, runner_set_view, and runner_trigger_item tailOutput (live daemon bridge + offline fallback)', async (t) => {
  const tmp = makeTempDir('agy-runner-mcp-ai-');
  const dataDir = path.join(tmp, 'data');
  const workspace = path.join(tmp, 'ai-ws');
  fs.mkdirSync(workspace, { recursive: true });
  writeTestHttpService(workspace, 'svc.mjs');
  writeFailingScript(workspace, 'fail.mjs');

  const pWeb = await getFreePort();
  const pApi = await getFreePort();

  const instance = await startStandaloneServer({
    port: 0,
    dataDir,
    defaultWorkspacePath: workspace,
  });
  const mcp = createMcpServer({ dataDir });

  t.after(async () => {
    await instance.close().catch(() => {});
    fs.rmSync(tmp, { recursive: true, force: true });
  });

  // Register multi-repo project through MCP (daemon online)
  const reg = await mcp.handleToolCall('runner_register_project', {
    workspacePath: workspace,
    displayName: 'AI Control App',
    repos: [
      { id: 'web', name: 'web', path: '.' },
      { id: 'api', name: 'api', path: '.' },
      { id: 'broken', name: 'broken', path: '.', defaultHidden: true },
    ],
    services: [
      {
        id: 'web-dev',
        repo: 'web',
        name: 'Web',
        command: `"${process.execPath}" svc.mjs`,
        expectedPort: pWeb,
        protocol: 'http',
        env: { PORT: String(pWeb) },
      },
      {
        id: 'api-srv',
        repo: 'api',
        name: 'API',
        command: `"${process.execPath}" svc.mjs`,
        expectedPort: pApi,
        protocol: 'http',
        env: { PORT: String(pApi) },
      },
      {
        id: 'fail-svc',
        repo: 'broken',
        name: 'Failing',
        command: `"${process.execPath}" fail.mjs`,
      },
    ],
    deliveries: [],
  });
  assert.equal(reg.ok, true);
  assert.equal(reg.daemonOnline, true);
  assert.equal(reg.view.repos.length, 3);

  // Live bridge: runner_set_view wakes /api/events long-poll
  const origin = `http://127.0.0.1:${instance.port}`;
  const stateBefore = await (await fetch(`${origin}/api/state`, {
    method: 'POST',
    headers: { Origin: origin, 'Content-Type': 'application/json' },
    body: JSON.stringify({ workspacePath: workspace }),
  })).json();

  const pollPromise = fetch(`${origin}/api/events`, {
    method: 'POST',
    headers: { Origin: origin, 'Content-Type': 'application/json' },
    body: JSON.stringify({ workspacePath: workspace, since: stateBefore.version, timeoutMs: 5000 }),
  }).then((r) => r.json());

  await new Promise((r) => setTimeout(r, 50));

  const setViewLive = await mcp.handleToolCall('runner_set_view', {
    workspacePath: workspace,
    onlyRepos: ['web'],
    collapseRepos: ['web'],
  });
  assert.equal(setViewLive.ok, true);
  assert.equal(setViewLive.daemonOnline, true);
  assert.deepEqual(setViewLive.uiPrefs.hiddenRepos, ['api', 'broken']);
  assert.deepEqual(setViewLive.uiPrefs.collapsedRepos, ['web']);

  const polled = await pollPromise;
  assert.equal(polled.changed, true);
  assert.deepEqual(polled.view.uiPrefs.hiddenRepos, ['api', 'broken']);

  // Live bridge: runner_control_scope start_visible starts only 'web-dev' (since 'api' is hidden)
  const scopeStart = await mcp.handleToolCall('runner_control_scope', {
    workspacePath: workspace,
    action: 'start_visible',
  });
  assert.equal(scopeStart.ok, true);
  assert.equal(scopeStart.daemonOnline, true);
  assert.equal(scopeStart.result.affected.length, 1);
  assert.equal(scopeStart.result.affected[0].id, 'web-dev');
  assert.equal(scopeStart.result.affected[0].status, 'running');

  // Live bridge: runner_trigger_item attaches tailOutput on error
  const failLive = await mcp.handleToolCall('runner_trigger_item', {
    workspacePath: workspace,
    itemId: 'fail-svc',
    action: 'start',
  });
  assert.equal(failLive.ok, true);
  assert.equal(failLive.daemonOnline, true);
  assert.equal(failLive.result.status, 'error');
  assert.match(failLive.result.tailOutput, /BOOT_FAIL_MARKER_LINE_1/);

  // Stop via runner_control_scope stop_all_global
  const stopGlobal = await mcp.handleToolCall('runner_control_scope', {
    workspacePath: workspace,
    action: 'stop_all_global',
  });
  assert.equal(stopGlobal.ok, true);
  assert.equal(stopGlobal.result.stoppedCount, 1);

  // Take daemon offline and verify offline fallbacks
  await instance.close();

  const setViewOffline = await mcp.handleToolCall('runner_set_view', {
    workspacePath: workspace,
    reset: true,
  });
  assert.equal(setViewOffline.ok, true);
  assert.equal(setViewOffline.daemonOnline, false);
  assert.deepEqual(setViewOffline.uiPrefs.hiddenRepos, ['broken']);
  assert.deepEqual(setViewOffline.uiPrefs.collapsedRepos, []);

  const failOffline = await mcp.handleToolCall('runner_trigger_item', {
    workspacePath: workspace,
    itemId: 'fail-svc',
    action: 'start',
  });
  assert.equal(failOffline.ok, true);
  assert.equal(failOffline.daemonOnline, false);
  assert.equal(failOffline.result.status, 'error');
  assert.match(failOffline.result.tailOutput, /BOOT_FAIL_MARKER_LINE_2/);

  const scopeOffline = await mcp.handleToolCall('runner_control_scope', {
    workspacePath: workspace,
    action: 'stop_visible',
  });
  assert.equal(scopeOffline.ok, true);
  assert.equal(scopeOffline.daemonOnline, false);
  assert.equal(scopeOffline.result.stoppedCount, 0);
});

test('Powertools slot provider: filter:service / filter:delivery toggle persistence, hidden repo filtering, repo prefixing, +N hidden row, and single-repo compat', async (t) => {
  const tmp = makeTempDir('agy-runner-pt-mr-');
  const dataDir = path.join(tmp, 'data');
  const multiWs = path.join(tmp, 'pt-multi');
  const singleWs = path.join(tmp, 'pt-single');
  fs.mkdirSync(multiWs, { recursive: true });
  fs.mkdirSync(singleWs, { recursive: true });

  const instance = await startStandaloneServer({
    port: 0,
    dataDir,
    defaultWorkspacePath: multiWs,
  });

  t.after(async () => {
    await instance.close().catch(() => {});
    fs.rmSync(tmp, { recursive: true, force: true });
  });

  instance.runtime.registryStore.registerProject({
    workspacePath: multiWs,
    displayName: 'PT Multi',
    repos: [
      { id: 'web-client', name: 'Web', path: '.' },
      { id: 'api-gateway', name: 'API', path: '.' },
      { id: 'admin-portal', name: 'Admin', path: '.', defaultHidden: true },
      { id: 'docs-site', name: 'Docs', path: '.', defaultHidden: true },
    ],
    services: [
      { id: 'vite', repo: 'web-client', name: 'Frontend', command: 'echo vite', expectedPort: 5173 },
      { id: 'hidden-svc', repo: 'web-client', name: 'Hidden Svc', command: 'echo hidden' },
      { id: 'gw', repo: 'api-gateway', name: 'Gateway', command: 'echo gw', expectedPort: 3000 },
      { id: 'docs-dev', repo: 'docs-site', name: 'Docs', command: 'echo docs', expectedPort: 4321 },
    ],
    deliveries: [
      { id: 'dmg', repo: 'web-client', name: 'DMG', command: 'echo dmg', artifactPatterns: ['dist/*.dmg'] },
      { id: 'admin-dist', repo: 'admin-portal', name: 'Admin Dist', command: 'echo admin', artifactPatterns: ['dist/**'] },
    ],
  });

  // Hide one individual item in visible repo
  instance.runtime.uiPrefsStore.updatePrefs(
    multiWs,
    { hideItems: ['web-client:hidden-svc'] },
    instance.runtime.registryStore.getProject(multiWs),
  );

  const handler = createSlotProviderHandler({ dataDir });

  // 1) Default multi-repo render (ptFilter = null): shows visible services + deliveries, repo prefixed, +2 hidden row
  const rAll = await handler({
    id: 'pt-1',
    op: 'render',
    slot: 'overview',
    language: 'zh-CN',
    workspacePaths: [multiWs],
  });
  assert.equal(rAll.ok, true);
  assertSlotContract(rAll);
  assert.deepEqual(
    rAll.headerActions.map((a) => a.id),
    ['filter:service', 'filter:delivery', 'open-panel', 'refresh'],
  );
  assert.equal(rAll.headerActions[0].tone, undefined);
  assert.equal(rAll.headerActions[1].tone, undefined);

  assert.deepEqual(
    rAll.rows.map((r) => ({ id: r.id, title: r.title })),
    [
      { id: 'vite', title: '[Web] Frontend :5173' },
      { id: 'gw', title: '[API] Gateway :3000' },
      { id: 'dmg', title: '[Web] DMG' },
      { id: 'hidden-repos', title: '+2 仓已隐藏' },
    ],
  );
  assert.equal(rAll.rows[3].icon, 'panel');
  assert.equal(rAll.rows[3].titleActionId, 'open-panel');
  assert.deepEqual(rAll.rows[3].badges, []);
  assert.deepEqual(rAll.rows[3].actions, []);

  // 2) Toggle filter:service (daemon online -> persists via /internal/set-view)
  const actSvc = await handler({
    id: 'pt-2',
    op: 'action',
    actionId: 'filter:service',
    language: 'zh-CN',
    workspacePaths: [multiWs],
  });
  assert.equal(actSvc.ok, true);
  assert.equal(actSvc.refresh, true);

  const rSvcOnly = await handler({
    id: 'pt-3',
    op: 'render',
    slot: 'overview',
    language: 'zh-CN',
    workspacePaths: [multiWs],
  });
  assertSlotContract(rSvcOnly);
  assert.equal(rSvcOnly.headerActions[0].tone, 'active');
  assert.equal(rSvcOnly.headerActions[1].tone, undefined);
  assert.deepEqual(rSvcOnly.rows.map((r) => r.id), ['vite', 'gw', 'hidden-repos']);

  // 3) Toggle filter:delivery -> switches directly to delivery-only
  await handler({
    id: 'pt-4',
    op: 'action',
    actionId: 'filter:delivery',
    language: 'zh-CN',
    workspacePaths: [multiWs],
  });
  const rDelOnly = await handler({
    id: 'pt-5',
    op: 'render',
    slot: 'overview',
    language: 'zh-CN',
    workspacePaths: [multiWs],
  });
  assertSlotContract(rDelOnly);
  assert.equal(rDelOnly.headerActions[0].tone, undefined);
  assert.equal(rDelOnly.headerActions[1].tone, 'active');
  assert.deepEqual(rDelOnly.rows.map((r) => r.id), ['dmg', 'hidden-repos']);

  // 4) Close daemon and click filter:delivery again -> offline toggle resets ptFilter to null
  await instance.close();
  const actToggleOff = await handler({
    id: 'pt-6',
    op: 'action',
    actionId: 'filter:delivery',
    language: 'zh-CN',
    workspacePaths: [multiWs],
  });
  assert.equal(actToggleOff.ok, true);

  const rResetOffline = await handler({
    id: 'pt-7',
    op: 'render',
    slot: 'overview',
    language: 'zh-CN',
    workspacePaths: [multiWs],
  });
  assertSlotContract(rResetOffline);
  assert.equal(rResetOffline.headerActions[1].tone, undefined);
  assert.deepEqual(rResetOffline.rows.map((r) => r.id), ['vite', 'gw', 'dmg', 'hidden-repos']);

  // 5) Single-repo backward compatibility (no repo prefix, no hidden-repos row)
  const regStore = createRegistryStore({ dataDir });
  regStore.registerProject({
    workspacePath: singleWs,
    displayName: 'PT Single',
    services: [{ id: 'web', name: 'Web', command: 'echo web', expectedPort: 3000 }],
    deliveries: [],
  });
  const rSingle = await handler({
    id: 'pt-8',
    op: 'render',
    slot: 'overview',
    language: 'en-US',
    workspacePaths: [singleWs],
  });
  assertSlotContract(rSingle);
  assert.deepEqual(
    rSingle.rows.map((r) => ({ id: r.id, title: r.title })),
    [{ id: 'web', title: 'Web :3000' }],
  );
});

test('Multi-root workspace aggregation, AI register/sync prompts, independent control, and Overview +N unregistered row', async (t) => {
  const tmp = makeTempDir('agy-runner-multiroot-');
  const dataDir = path.join(tmp, 'data');
  const repoA = path.join(tmp, 'admin-web');
  const repoB = path.join(tmp, 'yudao-cloud');
  const repoC = path.join(tmp, 'staff-mini');
  fs.mkdirSync(repoA, { recursive: true });
  fs.mkdirSync(repoB, { recursive: true });
  fs.mkdirSync(repoC, { recursive: true });
  initFakeGitRepo(repoA, 'main');
  initFakeGitRepo(repoB, 'dev');
  initFakeGitRepo(repoC, 'feat/mini');
  writeTestHttpService(repoA, 'svc.mjs', 'web');
  writeTestHttpService(repoB, 'svc.mjs', 'api');

  const pA = await getFreePort();
  const pB = await getFreePort();

  const instance = await startStandaloneServer({
    port: 0,
    dataDir,
  });

  t.after(async () => {
    await instance.close().catch(() => {});
    fs.rmSync(tmp, { recursive: true, force: true });
  });

  const origin = `http://127.0.0.1:${instance.port}`;
  const postApi = async (route, body) => {
    const res = await fetch(`${origin}${route}`, {
      method: 'POST',
      headers: { Origin: origin, 'Content-Type': 'application/json' },
      body: JSON.stringify(body),
    });
    return { status: res.status, data: await res.json() };
  };

  // Register ONLY repoA (simulating HSWL-ALL where only frontend was registered)
  instance.runtime.registryStore.registerProject({
    workspacePath: repoA,
    displayName: 'Admin Web',
    services: [
      {
        id: 'dev',
        name: 'Web Dev',
        command: `"${process.execPath}" svc.mjs`,
        expectedPort: pA,
        protocol: 'http',
        env: { PORT: String(pA) },
      },
    ],
    deliveries: [],
  });

  const wsList = [repoA, repoB, repoC];

  // 1) /api/state returns all 3 roots, with repoB and repoC marked unregistered
  const stateRes = await postApi('/api/state', { workspacePaths: wsList });
  assert.equal(stateRes.status, 200);
  assert.equal(stateRes.data.view.registered, true);
  assert.equal(stateRes.data.view.multiRoot, true);
  assert.equal(stateRes.data.view.repos.length, 3);
  assert.deepEqual(
    stateRes.data.view.repos.map((r) => ({ id: r.id, registered: !r.unregistered, branch: r.branch })),
    [
      { id: 'admin-web', registered: true, branch: 'main' },
      { id: 'yudao-cloud', registered: false, branch: 'dev' },
      { id: 'staff-mini', registered: false, branch: 'feat/mini' },
    ],
  );

  // 2) /api/ai/handoff register & sync prompts list all 3 repos with paths & status
  const regHandoff = await postApi('/api/ai/handoff', { workspacePaths: wsList, mode: 'register' });
  assert.equal(regHandoff.status, 200);
  assert.ok(regHandoff.data.prompt.includes('Admin Web'));
  assert.ok(regHandoff.data.prompt.includes('yudao-cloud'));
  assert.ok(regHandoff.data.prompt.includes('staff-mini'));
  assert.ok(regHandoff.data.prompt.includes('[已注册]'));
  assert.ok(regHandoff.data.prompt.includes('[未注册]'));
  assert.ok(regHandoff.data.prompt.includes('严禁只注册第一个或仅前端仓库'));

  const syncHandoff = await postApi('/api/ai/handoff', { workspacePaths: wsList, mode: 'sync' });
  assert.equal(syncHandoff.status, 200);
  assert.ok(syncHandoff.data.prompt.includes('yudao-cloud'));
  assert.ok(syncHandoff.data.prompt.includes('staff-mini'));
  assert.ok(syncHandoff.data.prompt.includes('仍有 2 个仓库未注册'));

  // 3) Powertools overview renders registered services AND +2 unregistered row with AI 注册 action
  const slotHandler = createSlotProviderHandler({ dataDir });
  const slotRender = await slotHandler({
    id: 'mr-slot-1',
    op: 'render',
    slot: 'overview',
    language: 'zh-CN',
    workspacePaths: wsList,
  });
  assert.equal(slotRender.ok, true);
  assertSlotContract(slotRender);
  const unregRow = slotRender.rows.find((r) => r.id === 'unregistered-repos');
  assert.ok(unregRow, 'Overview slot should show unregistered-repos row');
  assert.equal(unregRow.title, '+2 仓未注册');
  assert.equal(unregRow.actions[0].id, 'ai-register');
  assert.equal(unregRow.actions[0].label, 'AI 注册');

  // 4) Register repoB with colliding item id 'dev' -> both roots stay visible & independently controllable
  instance.runtime.registryStore.registerProject({
    workspacePath: repoB,
    displayName: 'Yudao Cloud',
    services: [
      {
        id: 'dev',
        name: 'API Server',
        command: `"${process.execPath}" svc.mjs`,
        expectedPort: pB,
        protocol: 'http',
        env: { PORT: String(pB) },
      },
    ],
    deliveries: [],
  });

  const bothRes = await postApi('/api/state', { workspacePaths: wsList });
  assert.equal(bothRes.data.view.services.length, 2);
  assert.deepEqual(
    bothRes.data.view.services.map((s) => s.id).sort(),
    ['admin-web:dev', 'yudao-cloud:dev'],
  );

  // Start only yudao-cloud:dev via multi-root service action
  const startB = await postApi('/api/service/action', {
    workspacePaths: wsList,
    action: 'start',
    itemId: 'yudao-cloud:dev',
  });
  assert.equal(startB.status, 200);
  assert.equal(startB.data.ok, true);
  assert.equal(startB.data.view.services.find((s) => s.id === 'yudao-cloud:dev').status, 'running');
  assert.equal(startB.data.view.services.find((s) => s.id === 'admin-web:dev').status, 'stopped');

  // Update item name on yudao-cloud:dev preserves rawId 'dev' in repoB's .agents/agy-runner.json
  const updB = await postApi('/api/item/update', {
    workspacePaths: wsList,
    kind: 'service',
    item: {
      id: 'yudao-cloud:dev',
      repo: 'yudao-cloud',
      name: 'Yudao API',
      command: `"${process.execPath}" svc.mjs`,
      expectedPort: pB,
      protocol: 'http',
    },
  });
  assert.equal(updB.status, 200);
  assert.equal(updB.data.ok, true);
  const repoBConfig = JSON.parse(fs.readFileSync(path.join(repoB, '.agents', 'agy-runner.json'), 'utf8'));
  assert.equal(repoBConfig.services[0].id, 'dev');
  assert.equal(repoBConfig.services[0].name, 'Yudao API');

  // Multi-root ui-prefs persist across calls
  const prefsRes = await postApi('/api/ui-prefs/update', {
    workspacePaths: wsList,
    patch: { collapseRepos: ['staff-mini'] },
  });
  assert.equal(prefsRes.status, 200);
  assert.deepEqual(prefsRes.data.view.uiPrefs.collapsedRepos, ['staff-mini']);

  // Stop repoB via scoped action
  const stopB = await postApi('/api/service/action', {
    workspacePaths: wsList,
    action: 'stop_repo',
    repoId: 'yudao-cloud',
  });
  assert.equal(stopB.status, 200);
  assert.equal(stopB.data.stoppedCount, 1);
  assert.equal(stopB.data.view.services.find((s) => s.id === 'yudao-cloud:dev').status, 'stopped');
});

test('discoverMultiRepoProject includes unregistered sibling .git repos and AI prompts list all child git repos', async (t) => {
  const tmp = makeTempDir('agy-runner-sibling-git-');
  const dataDir = path.join(tmp, 'data');
  const parentWs = path.join(tmp, 'HSWL-ALL');
  const frontRepo = path.join(parentWs, 'admin-vben-frontend');
  const backRepo = path.join(parentWs, 'yudao-cloud');
  fs.mkdirSync(path.join(frontRepo, '.agents'), { recursive: true });
  fs.mkdirSync(backRepo, { recursive: true });
  initFakeGitRepo(frontRepo, 'main');
  initFakeGitRepo(backRepo, 'develop');

  fs.writeFileSync(
    path.join(frontRepo, '.agents', 'agy-runner.json'),
    JSON.stringify({
      schemaVersion: 1,
      displayName: 'Admin Frontend',
      services: [{ id: 'web', name: 'Web', command: 'pnpm dev', expectedPort: 5666 }],
      deliveries: [],
    }, null, 2),
  );

  const store = createRegistryStore({ dataDir });
  const discovered = store.getProject(parentWs);
  assert.ok(discovered);
  assert.equal(discovered.configSource, 'multi-repo-discovered');
  assert.deepEqual(
    discovered.repos.map((r) => ({ id: r.id, branch: r.branch, unregistered: Boolean(r.unregistered) })),
    [
      { id: 'admin-vben-frontend', branch: 'main', unregistered: false },
      { id: 'yudao-cloud', branch: 'develop', unregistered: true },
    ],
  );

  const instance = await startStandaloneServer({ port: 0, dataDir, defaultWorkspacePath: parentWs });
  t.after(async () => {
    await instance.close().catch(() => {});
    fs.rmSync(tmp, { recursive: true, force: true });
  });

  const origin = `http://127.0.0.1:${instance.port}`;
  const handoffRes = await (await fetch(`${origin}/api/ai/handoff`, {
    method: 'POST',
    headers: { Origin: origin, 'Content-Type': 'application/json' },
    body: JSON.stringify({ workspacePath: parentWs, mode: 'sync' }),
  })).json();
  assert.equal(handoffRes.ok, true);
  assert.ok(handoffRes.prompt.includes('admin-vben-frontend'));
  assert.ok(handoffRes.prompt.includes('yudao-cloud'));
  assert.ok(handoffRes.prompt.includes('1 个未注册的子 Git 仓库'));
});
