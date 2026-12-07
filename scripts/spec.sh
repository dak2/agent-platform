#!/usr/bin/env bash
# Needs elan (spec/lean-toolchain pins Lean). CI runs this as job "spec".
# Not part of check.sh: the "test" check the orchestrator waits on must not need a Lean toolchain.
set -euo pipefail
cd "$(dirname "$0")/../spec"

echo "== lake build (checks every proof)"
lake build

echo "== regenerate test vectors from the Lean model"
lake exe vectors vectors
if [[ -n "$(git status --porcelain -- vectors)" ]]; then
  git diff -- vectors | head -50
  echo "spec/vectors differ from the Lean model: commit the regenerated files" >&2
  exit 1
fi

echo "ok"
