import { spawn } from 'node:child_process';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const BIN_DIR = path.dirname(fileURLToPath(import.meta.url));
const PLUGIN_ROOT = path.resolve(BIN_DIR, '..');
const BINARY_NAME = process.platform === 'win32' ? 'agy-runner.exe' : 'agy-runner';
const BINARY_PATH = path.join(BIN_DIR, BINARY_NAME);

if (!fs.existsSync(BINARY_PATH)) {
  const hint = process.platform === 'win32' ? 'install.ps1' : 'install.sh';
  process.stderr.write(
    `[agy-runner] Native binary not found: ${BINARY_PATH}\n` +
    `[agy-runner] Run ${hint} or build with: go build -trimpath -ldflags="-s -w" -o "${BINARY_PATH}" ./cmd/agy-runner\n`,
  );
  process.exit(1);
}

const child = spawn(BINARY_PATH, process.argv.slice(2), {
  stdio: 'inherit',
  shell: false,
  windowsHide: true,
  env: {
    ...process.env,
    AGY_RUNNER_ROOT: process.env.AGY_RUNNER_ROOT || PLUGIN_ROOT,
  },
});

const forwardSignal = (signal) => {
  if (!child.killed) {
    try {
      child.kill(signal);
    } catch {
      // ignore
    }
  }
};

process.on('SIGINT', () => forwardSignal('SIGINT'));
process.on('SIGTERM', () => forwardSignal('SIGTERM'));

child.once('error', (err) => {
  process.stderr.write(`[agy-runner] Failed to start ${BINARY_PATH}: ${err.message}\n`);
  process.exit(1);
});

child.once('exit', (code, signal) => {
  if (signal) {
    process.kill(process.pid, signal);
    return;
  }
  process.exit(code ?? 0);
});
