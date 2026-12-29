import assert from 'node:assert/strict';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import test from 'node:test';
import {
  PROJECT_CONFIG_REL_PATH,
  computeProjectId,
  normalizeWorkspacePath,
  resolveGitCommonDir,
  resolveGitInfo,
  resolveProjectConfigPath,
} from '../src/core/paths.mjs';
import { createRegistryStore } from '../src/core/registry-store.mjs';
import { loadExecutionEnv, parseDotEnv } from '../src/core/env-loader.mjs';

function makeTempDir(prefix = 'agy-runner-reg-') {
  return fs.mkdtempSync(path.join(os.tmpdir(), prefix));
}

test('paths helpers normalize file URIs, trailing slashes, and compute stable projectId', (t) => {
  const tmp = makeTempDir();
  t.after(() => fs.rmSync(tmp, { recursive: true, force: true }));

  const norm = normalizeWorkspacePath(`${tmp}/`);
  const fromUri = normalizeWorkspacePath(`file://${tmp}/`);
  assert.equal(norm, fromUri);
  assert.equal(norm.endsWith('/'), false);

  const id1 = computeProjectId(norm);
  const id2 = computeProjectId(`file://${tmp}/`);
  assert.match(id1, /^[a-f0-9]{12}$/);
  assert.equal(id1, id2);
});

test('Windows path normalization handles leading-slash drive paths, file URIs, drive-letter casing, and legacy cache lookup', (t) => {
  if (process.platform !== 'win32') {
    return;
  }
  const tmp = makeTempDir('agy-runner-win-path-');
  t.after(() => fs.rmSync(tmp, { recursive: true, force: true }));

  const norm = normalizeWorkspacePath(tmp);
  assert.match(norm, /^[A-Z]:\\/);

  const lowerDrive = `${norm[0].toLowerCase()}${norm.slice(1)}`;
  const slashPath = `/${lowerDrive.replace(/\\/g, '/')}`;
  const encodedUri = `file:///${lowerDrive[0]}%3A${lowerDrive.slice(2).replace(/\\/g, '/')}`;

  assert.equal(normalizeWorkspacePath(lowerDrive), norm);
  assert.equal(normalizeWorkspacePath(slashPath), norm);
  assert.equal(normalizeWorkspacePath(encodedUri), norm);
  assert.equal(computeProjectId(slashPath), computeProjectId(norm));
  assert.equal(computeProjectId(encodedUri), computeProjectId(norm));

  // Verify legacy local-cache entry hashed with lowercase drive letter still resolves.
  const dataDir = path.join(tmp, 'data');
  const projectsDir = path.join(dataDir, 'projects');
  fs.mkdirSync(projectsDir, { recursive: true });
  const legacyId = 'legacywin001';
  fs.writeFileSync(
    path.join(projectsDir, `${legacyId}.json`),
    JSON.stringify({
      projectId: legacyId,
      workspacePath: lowerDrive,
      displayName: 'Legacy Win App',
      updatedAt: '2026-12-29T00:00:00.000Z',
      services: [{ id: 'dev', name: 'Dev', command: 'echo dev', expectedPort: 3000 }],
      deliveries: [],
    }),
  );

  const store = createRegistryStore({ dataDir });
  const loaded = store.getProject(slashPath);
  assert.ok(loaded);
  assert.equal(loaded.displayName, 'Legacy Win App');
  assert.equal(loaded.services.length, 1);
  assert.equal(loaded.configSource, 'local-cache');
});

test('registry CRUD and Git worktree gitCommonDir auto-inheritance', (t) => {
  const tmp = makeTempDir();
  t.after(() => fs.rmSync(tmp, { recursive: true, force: true }));

  const dataDir = path.join(tmp, 'data');
  const mainRepo = path.join(tmp, 'main-repo');
  const worktreeDir = path.join(tmp, 'wt-feature');
  const mainGitDir = path.join(mainRepo, '.git');
  const wtGitMetaDir = path.join(mainGitDir, 'worktrees', 'wt-feature');

  // Construct main repo .git directory
  fs.mkdirSync(wtGitMetaDir, { recursive: true });
  fs.writeFileSync(path.join(mainGitDir, 'HEAD'), 'ref: refs/heads/main\n');

  // Construct linked worktree .git file + commondir + HEAD
  fs.mkdirSync(worktreeDir, { recursive: true });
  fs.writeFileSync(path.join(worktreeDir, '.git'), `gitdir: ${wtGitMetaDir}\n`);
  fs.writeFileSync(path.join(wtGitMetaDir, 'commondir'), '../..\n');
  fs.writeFileSync(path.join(wtGitMetaDir, 'HEAD'), 'ref: refs/heads/feat/runner-ui\n');

  const mainGitInfo = resolveGitInfo(mainRepo);
  assert.equal(mainGitInfo.isWorktree, false);
  assert.equal(mainGitInfo.branch, 'main');
  assert.equal(mainGitInfo.gitCommonDir, fs.realpathSync(mainGitDir));

  const wtGitInfo = resolveGitInfo(worktreeDir);
  assert.equal(wtGitInfo.isWorktree, true);
  assert.equal(wtGitInfo.branch, 'feat/runner-ui');
  assert.equal(wtGitInfo.gitCommonDir, fs.realpathSync(mainGitDir));
  assert.equal(resolveGitCommonDir(worktreeDir), fs.realpathSync(mainGitDir));

  const store = createRegistryStore({ dataDir });
  assert.equal(store.getProject(mainRepo), null);

  // Register main repo
  const saved = store.registerProject({
    workspacePath: mainRepo,
    displayName: 'Demo App',
    services: [{ id: 'web', name: 'Web Dev', command: 'npm run dev', expectedPort: 5173 }],
    deliveries: [],
  });
  assert.equal(saved.displayName, 'Demo App');
  assert.equal(saved.services.length, 1);

  // Verify worktree inherits automatically from main repo
  const inherited = store.getProject(worktreeDir);
  assert.ok(inherited);
  assert.equal(inherited.displayName, 'Demo App');
  assert.equal(inherited.isWorktree, true);
  assert.equal(inherited.gitBranch, 'feat/runner-ui');
  assert.equal(inherited.inheritedFrom, fs.realpathSync(mainRepo));
  assert.equal(inherited.inheritedName, 'Demo App');
  assert.equal(inherited.services.length, 1);
  assert.equal(inherited.workspacePath, fs.realpathSync(worktreeDir));
  assert.notEqual(inherited.projectId, saved.projectId);

  // Upsert delivery and update service on main repo
  store.upsertItem({
    workspacePath: mainRepo,
    kind: 'delivery',
    item: {
      id: 'dmg',
      name: 'macOS DMG',
      command: 'echo build',
      artifactPatterns: ['dist/*.dmg'],
    },
  });
  store.upsertItem({
    workspacePath: mainRepo,
    kind: 'service',
    item: { id: 'web', name: 'Web Dev', command: 'npm run dev -- --port 5174', expectedPort: 5174 },
  });

  const updated = store.getProject(mainRepo);
  assert.equal(updated.services[0].expectedPort, 5174);
  assert.equal(updated.deliveries.length, 1);

  // Worktree reflects latest main repo updates
  const inheritedUpdated = store.getProject(worktreeDir);
  assert.equal(inheritedUpdated.services[0].expectedPort, 5174);
  assert.equal(inheritedUpdated.deliveries.length, 1);

  // Remove item
  store.removeItem({ workspacePath: mainRepo, itemId: 'dmg' });
  const afterRemove = store.getProject(mainRepo);
  assert.equal(afterRemove.deliveries.length, 0);

  // Verify .agents/agy-runner.json is kept in sync with removeItem
  const mainConfigPath = resolveProjectConfigPath(mainRepo);
  const mainConfigJson = JSON.parse(fs.readFileSync(mainConfigPath, 'utf8'));
  assert.equal(mainConfigJson.deliveries.length, 0);

  // listProjects includes main repo
  const list = store.listProjects();
  assert.equal(list.length, 1);
  assert.equal(list[0].projectId, saved.projectId);
});

test('portable .agents/agy-runner.json supports cross-project copy, overrides local cache, and works with empty dataDir worktrees', (t) => {
  const tmp = makeTempDir('agy-runner-portable-');
  t.after(() => fs.rmSync(tmp, { recursive: true, force: true }));

  const dataDirA = path.join(tmp, 'data-a');
  const dataDirB = path.join(tmp, 'data-b');
  const projectA = path.join(tmp, 'project-a');
  const projectB = path.join(tmp, 'project-b');
  const wtDir = path.join(tmp, 'project-a-wt');
  fs.mkdirSync(projectA, { recursive: true });
  fs.mkdirSync(projectB, { recursive: true });

  // Setup git worktree for projectA
  const mainGitDir = path.join(projectA, '.git');
  const wtGitMetaDir = path.join(mainGitDir, 'worktrees', 'project-a-wt');
  fs.mkdirSync(wtGitMetaDir, { recursive: true });
  fs.writeFileSync(path.join(mainGitDir, 'HEAD'), 'ref: refs/heads/main\n');
  fs.mkdirSync(wtDir, { recursive: true });
  fs.writeFileSync(path.join(wtDir, '.git'), `gitdir: ${wtGitMetaDir}\n`);
  fs.writeFileSync(path.join(wtGitMetaDir, 'commondir'), '../..\n');
  fs.writeFileSync(path.join(wtGitMetaDir, 'HEAD'), 'ref: refs/heads/feat/portable\n');

  const storeA = createRegistryStore({ dataDir: dataDirA });
  const registered = storeA.registerProject({
    workspacePath: projectA,
    displayName: 'Portable App',
    services: [{ id: 'api', name: 'API', command: 'npm run api', expectedPort: 3001 }],
    deliveries: [{ id: 'pkg', name: 'Bundle', command: 'npm run build', artifactPatterns: ['dist/*'] }],
  });

  const configPathA = path.join(fs.realpathSync(projectA), PROJECT_CONFIG_REL_PATH);
  assert.equal(configPathA, resolveProjectConfigPath(projectA));
  assert.equal(fs.existsSync(configPathA), true);
  assert.equal(registered.configPath, resolveProjectConfigPath(projectA));
  assert.equal(registered.configSource, 'workspace');

  // Verify portable file contains NO machine-specific absolute path fields
  const rawConfig = JSON.parse(fs.readFileSync(configPathA, 'utf8'));
  assert.equal(rawConfig.schemaVersion, 1);
  assert.equal(rawConfig.displayName, 'Portable App');
  assert.equal(rawConfig.workspacePath, undefined);
  assert.equal(rawConfig.projectId, undefined);
  assert.equal(rawConfig.gitCommonDir, undefined);
  assert.equal(rawConfig.services.length, 1);
  assert.equal(rawConfig.deliveries.length, 1);

  // Verify upsertItem updates .agents/agy-runner.json
  storeA.upsertItem({
    workspacePath: projectA,
    kind: 'service',
    item: { id: 'web', name: 'Web', command: 'npm run dev', expectedPort: 5173 },
  });
  const afterUpsertRaw = JSON.parse(fs.readFileSync(configPathA, 'utf8'));
  assert.equal(afterUpsertRaw.services.length, 2);

  // Copy .agents/agy-runner.json directly into a brand new projectB with a fresh empty dataDirB
  const configPathB = resolveProjectConfigPath(projectB);
  fs.mkdirSync(path.dirname(configPathB), { recursive: true });
  fs.copyFileSync(configPathA, configPathB);

  const storeB = createRegistryStore({ dataDir: dataDirB });
  const loadedB = storeB.getProject(projectB);
  assert.ok(loadedB);
  assert.equal(loadedB.configSource, 'workspace');
  assert.equal(loadedB.configPath, configPathB);
  assert.equal(loadedB.workspacePath, fs.realpathSync(projectB));
  assert.equal(loadedB.inheritedFrom, null);
  assert.equal(loadedB.services.length, 2);
  assert.equal(loadedB.deliveries.length, 1);

  // Manual edit to .agents/agy-runner.json overrides local cache immediately
  const editedConfig = JSON.parse(fs.readFileSync(configPathA, 'utf8'));
  editedConfig.displayName = 'Edited Locally';
  editedConfig.services[0].expectedPort = 4001;
  fs.writeFileSync(configPathA, JSON.stringify(editedConfig, null, 2));

  const reloadedA = storeA.getProject(projectA);
  assert.equal(reloadedA.configSource, 'workspace');
  assert.equal(reloadedA.displayName, 'Edited Locally');
  assert.equal(reloadedA.services[0].expectedPort, 4001);

  // Worktree inherits directly from main repo .agents/agy-runner.json even with empty dataDirB
  const wtLoaded = storeB.getProject(wtDir);
  assert.ok(wtLoaded);
  assert.equal(wtLoaded.configSource, 'inherited');
  assert.equal(wtLoaded.inheritedFrom, fs.realpathSync(projectA));
  assert.equal(wtLoaded.inheritedName, 'Edited Locally');
  assert.equal(wtLoaded.configPath, resolveProjectConfigPath(projectA));
  assert.equal(wtLoaded.gitBranch, 'feat/portable');
  assert.equal(wtLoaded.isWorktree, true);
  assert.equal(wtLoaded.services[0].expectedPort, 4001);

  // Verify removeItem updates .agents/agy-runner.json
  storeA.removeItem({ workspacePath: projectA, itemId: 'pkg' });
  const afterRemoveRaw = JSON.parse(fs.readFileSync(configPathA, 'utf8'));
  assert.equal(afterRemoveRaw.deliveries.length, 0);
});

test('env-loader parses dotenv syntax and merges precedence with required toolchain PATH', async (t) => {
  const tmp = makeTempDir('agy-runner-env-');
  t.after(() => fs.rmSync(tmp, { recursive: true, force: true }));

  const parsed = parseDotEnv([
    '# comment',
    'SIMPLE=hello',
    'export EXPORTED=world',
    'DOUBLE="line1\\nline2"',
    "SINGLE='literal # not comment'",
    'INLINE=value # trailing comment',
    'EMPTY=',
  ].join('\n'));

  assert.deepEqual(parsed, {
    SIMPLE: 'hello',
    EXPORTED: 'world',
    DOUBLE: 'line1\nline2',
    SINGLE: 'literal # not comment',
    INLINE: 'value',
    EMPTY: '',
  });

  fs.writeFileSync(path.join(tmp, '.env'), 'FOO=from-env\nBAR=from-env\nBAZ=from-env\n');
  fs.writeFileSync(path.join(tmp, '.env.local'), 'BAR=from-local\nBAZ=from-local\n');

  const env = await loadExecutionEnv({
    workspacePath: tmp,
    itemEnv: { BAZ: 'from-item' },
    baseEnv: { PATH: '/usr/bin:/bin', EXISTING: '1' },
    skipLoginShell: true,
  });

  assert.equal(env.EXISTING, '1');
  assert.equal(env.FOO, 'from-env');
  assert.equal(env.BAR, 'from-local');
  assert.equal(env.BAZ, 'from-item');
  if (process.platform !== 'win32') {
    assert.ok(env.PATH.includes('/opt/homebrew/bin'));
    assert.ok(env.PATH.includes('/usr/local/bin'));
  }
  assert.ok(env.PATH.includes(path.join('.local', 'share', 'mise', 'shims')));
  assert.ok(env.PATH.includes(path.join('.cargo', 'bin')));
  assert.ok(env.PATH.includes(path.join('.local', 'bin')));
});

test('env-loader consolidates mixed-case Windows Path into PATH', async (t) => {
  if (process.platform !== 'win32') {
    return;
  }
  const tmp = makeTempDir('agy-runner-env-win-');
  t.after(() => fs.rmSync(tmp, { recursive: true, force: true }));

  const customDir = 'C:\\CustomTools\\bin';
  const env = await loadExecutionEnv({
    workspacePath: tmp,
    baseEnv: { Path: customDir, EXISTING: 'yes' },
    skipLoginShell: true,
  });

  assert.equal(env.EXISTING, 'yes');
  assert.equal('Path' in env, false);
  assert.ok(env.PATH.includes(customDir));
  assert.ok(env.PATH.includes(path.join('.local', 'share', 'mise', 'shims')));
});
