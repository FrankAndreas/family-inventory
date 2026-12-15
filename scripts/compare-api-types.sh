#!/usr/bin/env bash
# Holds the Go backend's API types against the frontend's: generates apiSchema.ts from the Go backend's `openapi`
# output (into a temporary file, with the frontend's own openapi-typescript), strips the comments from it and from
# the frontend's, and diffs the two. An empty diff means the frontend's types fit the Go API.
# Every difference is fixed in the Go types and tags, never in the frontend.
# Limits (lengths, numbers) and formats (date, date-time) are not compared: the generated types carry them at most in
# their comments.
#
# Huma writes a schema's properties in alphabetical order, FastAPI in the order of the fields, so both sides are
# generated with --alphabetize, the frontend's from frontend/openapi.json: the snapshot its apiSchema.ts is generated
# from (the frontend's `check-types` fails when they differ), so that is the same file without the field order.
#
# By default only the types (`components`) are compared. --full compares the whole file: also every route's path, method,
# parameters, request body and success answers. Two things of the routes are taken out on both sides first, since nothing
# in the frontend uses them:
#   - the tail FastAPI adds to an operation's id (path and method: create_thing_api_things_post -> create_thing)
#   - the declared error answers (4xx, 5xx, default): FastAPI declares a 422, Huma a default
#   scripts/compare-api-types.sh [--full]
set -euo pipefail
cd "$(dirname "$0")/.."

full=false
case "${1:-}" in
    "") ;;
    --full) full=true ;;
    *) echo "usage: $0 [--full]" >&2; exit 2 ;;
esac

# A stale frontend/openapi.json (or apiSchema.ts) would make the comparison meaningless
(cd frontend && npm run --silent check-types)

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

scripts/go-dev.sh go run ./cmd/inventory openapi > "$tmp/go.json"
cp frontend/openapi.json "$tmp/frontend.json"
if $full; then
    node - "$tmp/go.json" "$tmp/frontend.json" <<'EOF'
const fs = require('node:fs');
for (const file of process.argv.slice(2)) {
    const doc = JSON.parse(fs.readFileSync(file, 'utf8'));
    for (const [path, operations] of Object.entries(doc.paths)) {
        for (const [method, operation] of Object.entries(operations)) {
            const tail = `${path.replace(/\W/g, '_')}_${method}`;
            if (operation.operationId.endsWith(tail)) operation.operationId = operation.operationId.slice(0, -tail.length);
            for (const status of Object.keys(operation.responses)) {
                if (/^([45]\d\d|default)$/.test(status)) delete operation.responses[status];
            }
        }
    }
    fs.writeFileSync(file, JSON.stringify(doc));
}
EOF
fi
(cd frontend && for side in go frontend; do
    npx --no-install openapi-typescript "$tmp/$side.json" --alphabetize -o "$tmp/$side.ts" >/dev/null
done)

# Without comments, and (unless --full) only the components section
strip() {
    perl -0pe 's{^[ \t]*/\*.*?\*/[ \t]*\n}{}gms; s{[ \t]*/\*\*.*?\*/}{}gs' "$1" | {
        if $full; then cat; else sed -n '/^export interface components {/,/^export type \$defs/p'; fi
    }
}
strip "$tmp/go.ts" > "$tmp/go.stripped.ts"
strip "$tmp/frontend.ts" > "$tmp/frontend.stripped.ts"

# Two empty files would be "equal"
for side in go frontend; do
    if [ ! -s "$tmp/$side.stripped.ts" ]; then
        echo "$0: nothing left to compare of $side.ts: did openapi-typescript's output change?" >&2
        exit 1
    fi
done

if diff -u --label frontend/src/apiSchema.ts --label "Go backend" "$tmp/frontend.stripped.ts" "$tmp/go.stripped.ts"; then
    echo "The Go API's types match the frontend's ($($full && echo whole file || echo components))."
else
    exit 1
fi
