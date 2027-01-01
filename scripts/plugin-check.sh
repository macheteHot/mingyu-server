#!/bin/sh
# Convenience wrapper for plugin developers: runs the Go consistency checker
# from anywhere inside the repository. All arguments are passed through.
set -eu
SCRIPT_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
REPO_DIR=$(CDPATH= cd -- "$SCRIPT_DIR/.." && pwd)
cd "$REPO_DIR"
exec go run ./cmd/plugin-check "$@"
