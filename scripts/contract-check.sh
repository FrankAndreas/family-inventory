#!/usr/bin/env bash
# The contract check of the Go backend: starts a family hub (from a family-hub checkout, as the browser tests do), the
# browser tests' stand-in for the budget, the Python backend and the Go backend (its runtime image, on the host network)
# on fresh data, runs the same API session against both and compares the answers (scripts/contract_session.py). Then it
# swaps the folders: each backend starts on the other's data, and everything is read again and compared with what the
# data's author answered. Last come the answers without a budget and without a hub. In between it prints the memory each
# backend uses (scripts/measure-memory.sh), idle and after the session with its picture uploads.
#   scripts/contract-check.sh
# PYTHON: the Python with the backend's packages (default venv/bin/python); HUB_DIR: a family-hub checkout (default:
# next to this repo); HUB_PYTHON: the Python with the hub's packages (default: HUB_DIR/venv/bin/python);
# GO_IMAGE: an image of backend-go to use instead of building one; KEEP: a file to keep both sessions' answers in (JSON).
# Everything is in a temporary folder, removed at the end.
# Ports 8132 (hub), 8142 (budget), 8102 (Python) and 8103 (Go) must be free.
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
python="$(realpath -s "${PYTHON:-$root/venv/bin/python}")"
hub_dir="$(realpath -s "${HUB_DIR:-$root/../family-hub}")"
hub_python="$(realpath -s "${HUB_PYTHON:-$hub_dir/venv/bin/python}")"
hub=http://localhost:8132
budget=http://localhost:8142
py=http://localhost:8102
go=http://localhost:8103
container=inventory-contract-backend-go

stop() {  # a process started here, until it has ended
    [ -n "$1" ] || return 0
    kill "$1" 2>/dev/null || true
    wait "$1" 2>/dev/null || true
}
cleanup() {
    docker rm -f "$container" >/dev/null 2>&1 || true
    stop "$python_pid"; stop "$budget_pid"; stop "$hub_pid"
    rm -rf "$tmp"
}

ports_free() {
    local port
    for port in 8132 8142 8102 8103; do
        if (exec 3<>"/dev/tcp/localhost/$port") 2>/dev/null; then
            echo "port $port is taken" >&2
            exit 1
        fi
    done
}

# Before the build, so a second run by mistake leaves the first one's image alone, and again after it: another run could
# have started meanwhile. From the build on the image goes by its id, which no other build can move
ports_free
if [ -z "${GO_IMAGE:-}" ]; then
    image="$(docker build -q -t family-inventory-backend-go:contract "$root/backend-go")"
    ports_free
else
    image="$GO_IMAGE"
fi
# Only now: the container of a run that holds the ports is not this one's to remove
tmp="$(mktemp -d)"
hub_pid="" budget_pid="" python_pid=""
trap cleanup EXIT
trap 'exit 130' INT TERM

wait_for() {
    local _
    for _ in $(seq 1 120); do
        if curl -fsS -o /dev/null "$1" 2>/dev/null; then return 0; fi
        sleep 0.5
    done
    echo "$1 did not answer" >&2
    tail -n 30 "$tmp"/*.log >&2 || true
    docker logs --tail 30 "$container" >&2 || true
    return 1
}

# Both backends with the same settings: start_backends <Python's data folder> <Go's> <the budget's address, or empty>
start_backends() {
    local settings=(HUB_URL="$hub" HUB_PUBLIC_URL="$hub" HUB_APP_KEY=inventory BUDGET_URL="$3" BUDGET_PUBLIC_URL="$3"
        DEFAULT_LANGUAGE=en TZ=Europe/Zurich)
    (cd "$root/backend" && exec env "${settings[@]}" DATABASE_URL="sqlite:///$1/inventory.db" DATA_DIR="$1" \
        "$python" -m uvicorn app.main:app --port 8102 >>"$tmp/python.log" 2>&1) &
    python_pid=$!
    local setting options=()
    for setting in "${settings[@]}"; do options+=(-e "$setting"); done
    # The folder as compose mounts it; GOMEMLIMIT stays unset, as in compose
    docker run -d --name "$container" --network host --user "$(id -u):$(id -g)" -v "$2:/app/data" "${options[@]}" \
        -e DATABASE_URL=sqlite:///./data/inventory.db -e DATA_DIR=./data "$image" serve --port 8103 >/dev/null
    wait_for "$py/health"
    wait_for "$go/health"
}

stop_backends() {
    stop "$python_pid"
    python_pid=""
    docker stop "$container" >/dev/null
    docker logs "$container" >>"$tmp/go.log" 2>&1
    docker rm "$container" >/dev/null
}

memory() {
    echo "Memory $1:"
    "$root/scripts/measure-memory.sh" "$python_pid" | sed -n '1,7s/^/  /p'
    "$root/scripts/measure-memory.sh" "$container" | sed -n '1,7s/^/  /p'
}

status=0
session() {  # one mode; differences are kept for the end, anything else ends the check
    local code=0
    "$python" "$root/scripts/contract_session.py" "$1" --state "$tmp/state" --hub "$hub" --python "$py" --go "$go" \
        || code=$?
    case "$code" in
        0) ;;
        3) status=1 ;;
        *) tail -n 30 "$tmp"/*.log >&2; exit 1 ;;
    esac
}

docker rm -f "$container" >/dev/null 2>&1 || true
mkdir -p "$tmp/hub" "$tmp/state" "$tmp/data-python" "$tmp/data-go"

# The hub as in e2e/playwright.config.ts (Admin PIN 1111, mails to a file, plain http cookies). For the visitors from
# outside it checks Cloudflare Access's tokens as always, but with a key made here instead of Cloudflare's
(cd "$hub_dir/backend" && DATABASE_URL="sqlite:///$tmp/hub/hub.db" DATA_DIR="$tmp/hub" INITIAL_ADMIN_PIN=1111 \
    DEFAULT_LANGUAGE=en COOKIE_INSECURE=1 RESEND_API_KEY=test MAIL_FROM=hub@example.org HUB_PUBLIC_URL="$hub" \
    MAIL_OUTBOX="$tmp/state/outbox.jsonl" CF_TEAM_DOMAIN=family.example.org CF_AUDIENCE="$(printf 'a%.0s' {1..64})" \
    PYTHONPATH=. exec "$hub_python" - "$tmp/state/cloudflare-tokens.json" >"$tmp/hub.log" 2>&1 <<'PY'
import json, os, sys, time
import jwt, uvicorn
from cryptography.hazmat.primitives.asymmetric import rsa
from app import cloudflare

key = rsa.generate_private_key(public_exponent=65537, key_size=2048)
public = json.loads(jwt.algorithms.RSAAlgorithm.to_jwk(key.public_key())) | {"kid": "contract", "alg": "RS256"}
cloudflare._fetch = lambda url: {"keys": [public]}
team, audience = os.environ["CF_TEAM_DOMAIN"], os.environ["CF_AUDIENCE"]
tokens = {
    email: jwt.encode(
        {"email": email, "aud": [audience], "iss": f"https://{team}", "exp": int(time.time()) + 3600},
        key, algorithm="RS256", headers={"kid": "contract"},
    )
    for email in ("pat@example.org", "kim@example.org", "stranger@example.org")
}
with open(sys.argv[1], "w") as file:
    json.dump(tokens, file)
uvicorn.run("app.main:app", port=8132)
PY
) &
hub_pid=$!
PORT=8142 node "$root/e2e/fake-budget.mjs" >"$tmp/budget.log" 2>&1 &
budget_pid=$!
wait_for "$hub/health"
wait_for "$budget/health"

echo "== The same session against both"
start_backends "$tmp/data-python" "$tmp/data-go" "$budget"
sleep 2
memory idle
session session
[ -z "${KEEP:-}" ] || cp "$tmp/state/session.json" "$KEEP"
memory "after the session"
stop_backends

echo "== Swapped: Python on Go's data, Go on Python's"
start_backends "$tmp/data-go" "$tmp/data-python" "$budget"
session swapped
stop_backends

echo "== Without a budget, then without a hub"
start_backends "$tmp/data-python" "$tmp/data-go" ""
session no-budget
stop "$hub_pid"
hub_pid=""
session no-hub
stop_backends

if grep -E ' (WARN|ERROR) ' "$tmp/go.log" | grep -vE "The family (budget|hub) can't be (read|reached)"; then
    echo "the Go backend logged a warning or an error that isn't the session's doing" >&2
    status=1
fi
if [ "$status" = 0 ]; then echo "contract ok"; else echo "contract check failed" >&2; fi
exit "$status"
