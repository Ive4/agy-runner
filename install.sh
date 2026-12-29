#!/bin/sh
set -eu

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
TARGET_DIR="${HOME}/.gemini/config/plugins/agy-runner"

echo "Installing agy-runner to ${TARGET_DIR} ..."
mkdir -p "${TARGET_DIR}"

# Sync plugin files without touching user plugin_data
rsync -a --delete \
  --exclude '.git' \
  --exclude 'node_modules' \
  --exclude 'test' \
  --exclude '.sidecar.pid' \
  --exclude '.DS_Store' \
  "${SCRIPT_DIR}/" "${TARGET_DIR}/"

chmod +x "${TARGET_DIR}/install.sh" "${TARGET_DIR}/uninstall.sh" 2>/dev/null || true

echo "Installed agy-runner successfully."
echo "Open Antigravity Customizations to verify 'AGY Runner' is enabled, then open 'AGY Runner' from the side pane '+' menu."
