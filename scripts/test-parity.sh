#!/usr/bin/env bash
# Checks that every Python backend test has a Go counterpart: for each `def test_foo_bar` in tests/*.py a Go
# `func TestFooBar` somewhere in backend-go (letter case aside, for Go's initialisms: TestMalformedIDIs404), or a
# line in backend-go/parity-exceptions.txt saying why not (`tests/<file>.py::<test>  <reason>`). Parametrised tests
# count once (one def), so pytest collects more; an exception for a test that no longer exists fails too.
#   scripts/test-parity.sh
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
exceptions="$root/backend-go/parity-exceptions.txt"

# test_foo_bar -> TestFooBar
go_name() {
    local name="${1#test_}" out="Test" part parts
    IFS=_ read -ra parts <<<"$name"
    for part in "${parts[@]}"; do
        out+="${part^}"
    done
    printf '%s\n' "$out"
}

# A test that is skipped or not built proves nothing
if grep -rnE '\.Skip(f|Now)?\(|^//go:build|^// \+build' "$root/backend-go" --include='*_test.go'; then
    echo "a Go test is skipped, or built only sometimes (see above)" >&2
    exit 1
fi
if find "$root/backend-go" -name '*_test.go' | sed 's/_test\.go$//' \
    | grep -E '/[._][^/]*$|/testdata/|_(linux|windows|darwin|freebsd|amd64|arm64|arm|386)$'; then
    echo "a Go test file is never built, or only on some systems (see above)" >&2
    exit 1
fi
go_tests="$(grep -rhoE '^func Test[A-Za-z0-9_]+\(t \*testing\.T\)' "$root/backend-go" --include='*_test.go' \
    | sed -E 's/^func (Test[A-Za-z0-9_]+).*/\1/' | sort -u)"

# Exceptions: the id before the first whitespace; a line without a reason is an error
lines="$(grep -vE '^\s*(#|$)' "$exceptions" || true)"
excepted="$(awk '{ print $1 }' <<<"$lines")"
if awk 'NF == 1 { bad = 1 } END { exit !bad }' <<<"$lines"; then
    echo "parity-exceptions.txt: every line needs a reason after the test" >&2
    exit 1
fi

problems=0
checked=0
for file in "$root"/tests/test_*.py; do
    while read -r test; do
        checked=$((checked + 1))
        id="tests/$(basename "$file")::$test"
        if grep -qxF "$id" <<<"$excepted"; then
            continue
        fi
        if ! grep -qixF "$(go_name "$test")" <<<"$go_tests"; then
            echo "missing: $id (no Go $(go_name "$test"), no exception)"
            problems=$((problems + 1))
        fi
    done < <(grep -oE '^(async )?def test_[A-Za-z0-9_]+' "$file" | sed -E 's/^(async )?def //' | sort -u)
done

# An exception for a test that no longer exists is stale
while read -r id; do
    [ -n "$id" ] || continue
    if ! grep -qE "^(async )?def ${id##*::}\(" "$root/${id%%::*}" 2>/dev/null; then
        echo "stale exception: $id (no such Python test)"
        problems=$((problems + 1))
    fi
done <<<"$excepted"

if [ "$checked" -eq 0 ]; then
    echo "no Python tests found in $root/tests" >&2
    exit 1
fi
if [ "$problems" -gt 0 ]; then
    echo "$problems problem(s); $checked Python tests checked" >&2
    exit 1
fi
echo "parity ok: $checked Python tests"
