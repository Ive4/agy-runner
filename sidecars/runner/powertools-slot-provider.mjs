// Thin stdio proxy for the native Go `agy-runner slot` subcommand.
// The full Powertools UI Slots v1 handler (formerly `createSlotProviderHandler`)
// now lives in `internal/slot/`.
import { spawn } from 'node:child_process';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const RUNNER_DIR = path.dirname(fileURLToPath(import.meta.url));
const PLUGIN_ROOT = path.resolve(RUNNER_DIR, '..', '..');
const BINARY_NAME = process.platform === 'win32' ? 'agy-runner.exe' : 'agy-runner';
const BINARY_PATH = path.join(PLUGIN_ROOT, 'bin', BINARY_NAME);

if (!fs.existsSync(BINARY_PATH)) {
  process.stderr.write(`[agy-runner] Native binary not found: ${BINARY_PATH}\n`);
  process.exit(1);
}

const child = spawn(BINARY_PATH, ['slot'], {
  stdio: ['pipe', 'pipe', 'inherit'],
  shell: false,
  windowsHide: true,
  env: {
    ...process.env,
    AGY_RUNNER_ROOT: process.env.AGY_RUNNER_ROOT || PLUGIN_ROOT,
  },
});

process.stdin.pipe(child.stdin);
child.stdout.pipe(process.stdout);

const forwardSignal = (signal) => {
  if (!child.killed) {
    try { child.kill(signal); } catch { /* ignore */ }
  }
};
process.on('SIGINT', () => forwardSignal('SIGINT'));
process.on('SIGTERM', () => forwardSignal('SIGTERM'));

child.once('error', (err) => {
  process.stderr.write(`[agy-runner] Failed to start slot worker: ${err.message}\n`);
  process.exit(1);
});
child.once('exit', (code, signal) => {
  if (signal) {
    process.kill(process.pid, signal);
    return;
  }
  process.exit(code ?? 0);
});
