#!/bin/sh
set -eu

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
TARGET_DIR="${HOME}/.gemini/config/plugins/agy-runner"
BIN_DIR="${SCRIPT_DIR}/bin"
BIN_PATH="${BIN_DIR}/agy-runner"

mkdir -p "${BIN_DIR}"

echo "Building agy-runner ..."
(
  cd "${SCRIPT_DIR}"
  if command -v go >/dev/null 2>&1 && go version >/dev/null 2>&1; then
    go build -trimpath -ldflags="-s -w" -o "${BIN_PATH}" ./cmd/agy-runner
  elif command -v mise >/dev/null 2>&1; then
    mise exec go@1.27.4 -- go build -trimpath -ldflags="-s -w" -o "${BIN_PATH}" ./cmd/agy-runner
  else
    echo "Error: Go toolchain not found (install Go or mise)." >&2
    exit 1
  fi
)
chmod +x "${BIN_PATH}"

echo "Installing agy-runner to ${TARGET_DIR} ..."
mkdir -p "${TARGET_DIR}"

# Sync runtime plugin payload without touching user plugin_data or dev/source files.
# bin/agy-runner IS included in the mirrored payload.
rsync -a --delete \
  --exclude '.git' \
  --exclude 'node_modules' \
  --exclude 'test' \
  --exclude '.worktrees' \
  --exclude 'cmd' \
  --exclude 'internal' \
  --exclude 'go.mod' \
  --exclude 'go.sum' \
  --exclude '*.go' \
  --exclude '.sidecar.pid' \
  --exclude '.DS_Store' \
  "${SCRIPT_DIR}/" "${TARGET_DIR}/"

chmod +x "${TARGET_DIR}/install.sh" "${TARGET_DIR}/uninstall.sh" "${TARGET_DIR}/bin/agy-runner" 2>/dev/null || true

# Recycle stale Powertools slot worker processes so Overview immediately picks up the
# updated worker on next refresh without touching running sidecar/mcp processes.
if command -v pkill >/dev/null 2>&1; then
  pkill -f 'agy-runner/sidecars/runner/powertools-slot-provider\.mjs' 2>/dev/null || true
  pkill -f 'agy-runner/bin/agy-runner slot([[:space:]]|$)' 2>/dev/null || true
fi

echo "Installed agy-runner successfully."
echo "Any running Powertools slot worker was recycled so Overview picks up the update on next refresh."
echo "Open Antigravity Customizations to verify 'AGY Runner' is enabled, then open 'AGY Runner' from the side pane '+' menu."
