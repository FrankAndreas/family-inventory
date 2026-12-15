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
# By default only the types (`components`) are compared: the routes' own entries (`paths`, `operations`) follow with
# the routes. --full compares the whole file.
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

scripts/go-dev.sh go run ./cmd/inventory openapi > "$tmp/openapi.json"
(cd frontend && npx --no-install openapi-typescript "$tmp/openapi.json" --alphabetize -o "$tmp/go.ts" >/dev/null \
    && npx --no-install openapi-typescript openapi.json --alphabetize -o "$tmp/frontend.ts" >/dev/null)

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
