#!/usr/bin/env bash
# Start the backend locally on port 8000 (Vite forwards /api there), with its database in backend/data. Runs in the Go
# dev container (scripts/go-dev.sh) on the host network; restart it after a change. It listens on every interface, so
# other devices in the network reach it, too.
set -euo pipefail
# Logins come from a family hub running locally (family-hub: scripts/dev-backend.sh, port 8086)
export HUB_URL="${HUB_URL:-http://localhost:8086}"
GO_DEV_ARGS="--network host --init -e HUB_URL -e HUB_PUBLIC_URL -e HUB_APP_KEY -e BUDGET_URL -e BUDGET_PUBLIC_URL -e DEFAULT_LANGUAGE" \
    exec "$(dirname "$0")/go-dev.sh" go run ./cmd/inventory serve "$@"
