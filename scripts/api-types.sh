#!/usr/bin/env bash
# The frontend's types from the backend's API: writes frontend/openapi.json (the API as the backend describes it) and
# generates frontend/src/apiSchema.ts from it. Run after changing a schema or a route; until then a backend test and
# the frontend's lint fail.
set -euo pipefail
cd "$(dirname "$0")/.."
# Written to a temporary file first, so a failing build leaves the snapshot as it was
tmp="$(mktemp)"
trap 'rm -f "$tmp"' EXIT
scripts/go-dev.sh go run ./cmd/inventory openapi > "$tmp"
cat "$tmp" > frontend/openapi.json
cd frontend && npm run --silent gen-types
