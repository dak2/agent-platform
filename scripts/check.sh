#!/usr/bin/env bash
# Not split per tool: CI and local runs must check the same things (.github/workflows/ci.yml runs this).
# Needs Go (go.mod version) and git. YAML/JSON parsing is a Go test (internal/filecheck).
set -euo pipefail
cd "$(dirname "$0")/.."
# Not cgo: same as lib.sh, so the desktop runs this without gcc.
export CGO_ENABLED="${CGO_ENABLED:-0}"

echo "== gofmt"
bad=$(gofmt -l .)
if [[ -n "$bad" ]]; then echo "$bad"; exit 1; fi

echo "== go vet"
go vet ./...

echo "== go test (includes the prompts guard and YAML/JSON parse)"
go test ./...

echo "== bash -n"
git ls-files -z '*.sh' bin/kagent-chat bin/factory eval/run | xargs -0 -n1 bash -n

echo "ok"
