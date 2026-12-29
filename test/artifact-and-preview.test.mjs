import assert from 'node:assert/strict';
import fs from 'node:fs';
import http from 'node:http';
import os from 'node:os';
import path from 'node:path';
import test from 'node:test';
import {
  buildFixPrompt,
  buildRegisterPrompt,
  buildSyncPrompt,
  dispatchAiTask,
} from '../src/core/ai-handoff.mjs';
import {
  executeDeliveryAction,
  formatBytes,
  verifyDeliveryArtifacts,
} from '../src/core/artifact-verifier.mjs';
import { createStaticPreviewManager } from '../src/core/static-preview.mjs';

function makeTempDir(prefix = 'agy-runner-art-') {
  return fs.mkdtempSync(path.join(os.tmpdir(), prefix));
}

function rawHttpGet(urlStr) {
  return new Promise((resolve, reject) => {
    const parsed = new URL(urlStr);
    // Preserve raw path without URL dot-segment collapsing.
    const rawPath = urlStr.slice(urlStr.indexOf(parsed.host) + parsed.host.length) || '/';
    const req = http.request(
      {
        hostname: parsed.hostname,
        port: parsed.port,
        path: rawPath,
        method: 'GET',
      },
      (res) => {
        let body = '';
        res.setEncoding('utf8');
        res.on('data', (chunk) => {
          body += chunk;
        });
        res.on('end', () => resolve({ statusCode: res.statusCode, headers: res.headers, body }));
      },
    );
    req.on('error', reject);
    req.end();
  });
}

test('verifyDeliveryArtifacts rejects stale files and validates fresh files & macOS .app bundles', async (t) => {
  const tmp = makeTempDir();
  t.after(() => fs.rmSync(tmp, { recursive: true, force: true }));

  const distDir = path.join(tmp, 'dist');
  fs.mkdirSync(distDir, { recursive: true });

  const startedAtMs = Date.now();
  const stalePath = path.join(distDir, 'old.dmg');
  fs.writeFileSync(stalePath, 'stale-payload');
  const staleTime = new Date(startedAtMs - 10_000);
  fs.utimesSync(stalePath, staleTime, staleTime);

  const staleRes = await verifyDeliveryArtifacts({
    workspacePath: tmp,
    patterns: ['dist/*.dmg'],
    startedAtMs,
  });
  assert.equal(staleRes.ok, false);
  assert.equal(staleRes.errorSummary, '未产出新文件');
  assert.equal(staleRes.artifacts.length, 0);

  // Create fresh macOS .app bundle with newer Contents/MacOS binary
  const appPath = path.join(distDir, 'Demo.app');
  const macOsDir = path.join(appPath, 'Contents', 'MacOS');
  fs.mkdirSync(macOsDir, { recursive: true });
  const binPath = path.join(macOsDir, 'Demo');
  const binContent = Buffer.alloc(4096, 1);
  fs.writeFileSync(binPath, binContent);
  fs.writeFileSync(path.join(appPath, 'Contents', 'Info.plist'), '<plist/>');

  // Make bundle root dir look older, but Contents/MacOS binary is fresh
  const oldBundleTime = new Date(startedAtMs - 10_000);
  fs.utimesSync(appPath, oldBundleTime, oldBundleTime);
  const freshBinTime = new Date(startedAtMs + 100);
  fs.utimesSync(binPath, freshBinTime, freshBinTime);

  const bundleRes = await verifyDeliveryArtifacts({
    workspacePath: tmp,
    patterns: ['dist/**'],
    startedAtMs,
  });
  assert.equal(bundleRes.ok, true);
  assert.equal(bundleRes.artifacts.length, 1);
  assert.equal(bundleRes.primary.name, 'Demo.app');
  assert.equal(bundleRes.primary.isAppBundle, true);
  assert.equal(bundleRes.primary.sizeBytes, binContent.length + Buffer.byteLength('<plist/>'));
  assert.equal(formatBytes(0), '0 B');
  assert.equal(formatBytes(1536), '1.5 KB');
});

test('static-preview serves files with MIME types, SPA fallback, reuse, and blocks path traversal', async (t) => {
  const tmp = makeTempDir('agy-runner-prev-');
  const preview = createStaticPreviewManager();
  t.after(async () => {
    await preview.closeAll();
    fs.rmSync(tmp, { recursive: true, force: true });
  });

  const webRoot = path.join(tmp, 'site');
  const assetsDir = path.join(webRoot, 'assets');
  fs.mkdirSync(assetsDir, { recursive: true });
  fs.writeFileSync(path.join(webRoot, 'index.html'), '<html><body>SPA_ROOT</body></html>');
  fs.writeFileSync(path.join(assetsDir, 'app.js'), 'console.log("ok");');
  fs.writeFileSync(path.join(tmp, 'secret.txt'), 'TOP_SECRET');

  const srv1 = await preview.ensurePreviewServer(webRoot);
  const srv2 = await preview.ensurePreviewServer(`${webRoot}/`);
  assert.equal(srv1.url, srv2.url);
  assert.equal(preview.listPreviews().length, 1);

  const home = await rawHttpGet(`${srv1.url}/`);
  assert.equal(home.statusCode, 200);
  assert.match(home.headers['content-type'], /text\/html/);
  assert.ok(home.body.includes('SPA_ROOT'));

  const js = await rawHttpGet(`${srv1.url}/assets/app.js`);
  assert.equal(js.statusCode, 200);
  assert.match(js.headers['content-type'], /javascript/);

  const spaRoute = await rawHttpGet(`${srv1.url}/dashboard/settings`);
  assert.equal(spaRoute.statusCode, 200);
  assert.ok(spaRoute.body.includes('SPA_ROOT'));

  const missingAsset = await rawHttpGet(`${srv1.url}/assets/missing.css`);
  assert.equal(missingAsset.statusCode, 404);

  const traversal = await rawHttpGet(`${srv1.url}/../secret.txt`);
  assert.equal(traversal.statusCode, 403);
  assert.equal(traversal.body.includes('TOP_SECRET'), false);

  const actionRes = await executeDeliveryAction({
    kind: 'preview_static',
    artifactPath: path.join(webRoot, 'index.html'),
    workspacePath: tmp,
    staticPreview: preview,
  });
  assert.equal(actionRes.ok, true);
  assert.equal(actionRes.previewUrl, srv1.url);
});

test('ai-handoff builds structured prompts and dispatches with graceful fallback', async () => {
  const regPrompt = buildRegisterPrompt({ workspacePath: '/tmp/my-app', displayName: 'My App' });
  assert.ok(regPrompt.includes('runner_register_project'));
  assert.ok(regPrompt.includes('/tmp/my-app'));

  const syncPrompt = buildSyncPrompt({
    workspacePath: '/tmp/my-app',
    displayName: 'My App',
    currentProject: {
      services: [{ id: 'web', name: 'Web', command: 'npm run dev', expectedPort: 5173 }],
      deliveries: [],
    },
  });
  assert.ok(syncPrompt.includes('runner_upsert_item'));
  assert.ok(syncPrompt.includes('5173'));

  const fixPrompt = buildFixPrompt({
    workspacePath: '/tmp/my-app',
    kind: 'service',
    item: { id: 'web', name: 'Web Dev', command: 'npm run dev' },
    runtimeState: { status: 'error', exitCode: 1, errorSummary: '启动失败 (1)' },
    tailOutput: 'Error: Cannot find module vite',
  });
  assert.ok(fixPrompt.includes('npm run dev'));
  assert.ok(fixPrompt.includes('Cannot find module vite'));
  assert.ok(fixPrompt.includes('runner_upsert_item'));
  assert.ok(fixPrompt.includes('runner_trigger_item'));
  assert.ok(fixPrompt.includes('1'));

  // Tier 3: graceful fallback without ANTIGRAVITY_LS_ADDRESS or agentapi
  const fallback = await dispatchAiTask({
    prompt: fixPrompt,
    title: 'Fix Web',
    env: {},
    execFileFn: (_exe, _args, _opts, cb) => cb(Object.assign(new Error('ENOENT'), { code: 'ENOENT' })),
  });
  assert.deepEqual(fallback, { dispatched: false, mode: 'modal', prompt: fixPrompt, title: 'Fix Web' });

  // Tier 1: send straight into the current conversation via ANTIGRAVITY_AGENTAPI_EXE
  const capturedExec = [];
  const tier1 = await dispatchAiTask({
    prompt: fixPrompt,
    title: 'Fix Web',
    conversationId: 'conv-current-1',
    env: { ANTIGRAVITY_AGENTAPI_EXE: '/opt/agy/agentapi-bin' },
    execFileFn: (exe, args, opts, cb) => {
      capturedExec.push({ exe, args, opts });
      cb(null, 'ok', '');
    },
  });
  assert.equal(tier1.dispatched, true);
  assert.equal(tier1.mode, 'current_conversation');
  assert.equal(tier1.conversationId, 'conv-current-1');
  assert.equal(capturedExec[0].exe, '/opt/agy/agentapi-bin');
  assert.deepEqual(capturedExec[0].args, [
    'agentapi',
    'send-message',
    '--title',
    'Fix Web',
    'conv-current-1',
    fixPrompt,
  ]);
  assert.equal(capturedExec[0].opts.shell, false);

  // Tier 2: create a new conversation with Connect headers & prompt:[{text}]
  let capturedUrl = null;
  let capturedHeaders = null;
  let capturedBody = null;
  const mockFetch = async (url, init) => {
    capturedUrl = url;
    capturedHeaders = init.headers;
    capturedBody = JSON.parse(init.body);
    return { ok: true, json: async () => ({ conversation: { id: 'conv-42' } }) };
  };
  const dispatched = await dispatchAiTask({
    prompt: fixPrompt,
    title: 'Fix Web',
    projectId: 'deadbeef1234', // local 12-char hash must NOT be forwarded
    env: {
      ANTIGRAVITY_LS_ADDRESS: '127.0.0.1:49999',
      ANTIGRAVITY_CSRF_TOKEN: 'secret-csrf',
    },
    fetchImpl: mockFetch,
    execFileFn: (_exe, _args, _opts, cb) => cb(Object.assign(new Error('ENOENT'), { code: 'ENOENT' })),
  });
  assert.equal(capturedUrl, 'http://127.0.0.1:49999/product.v1.ConversationService/CreateConversation');
  assert.equal(capturedHeaders['Connect-Protocol-Version'], '1');
  assert.equal(capturedHeaders['x-antigravity-csrf-token'], 'secret-csrf');
  assert.equal(capturedBody.title, 'Fix Web');
  assert.deepEqual(capturedBody.prompt, [{ text: fixPrompt }]);
  assert.equal(capturedBody.projectId, undefined);
  assert.equal(dispatched.dispatched, true);
  assert.equal(dispatched.mode, 'new_conversation');
  assert.equal(dispatched.conversationId, 'conv-42');
});
