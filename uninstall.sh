#!/bin/sh
set -eu

TARGET_DIR="${HOME}/.gemini/config/plugins/agy-runner"
DATA_DIR="${HOME}/.gemini/antigravity/plugin_data/agy-runner"

if [ -d "${TARGET_DIR}" ]; then
  rm -rf "${TARGET_DIR}"
  echo "Removed plugin directory: ${TARGET_DIR}"
else
  echo "Plugin directory not found: ${TARGET_DIR}"
fi

if [ "${1:-}" = "--purge-data" ] && [ -d "${DATA_DIR}" ]; then
  rm -rf "${DATA_DIR}"
  echo "Purged plugin data: ${DATA_DIR}"
else
  echo "Kept plugin data at: ${DATA_DIR} (pass --purge-data to remove it)."
fi
