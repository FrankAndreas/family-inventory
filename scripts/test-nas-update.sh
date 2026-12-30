#!/usr/bin/env bash
# Tests the backup scripts/nas-update.sh makes before an update: a copy of the database that comes without its end is
# noticed and made again. "docker" is a stand-in, so no container is started. Needs python3.
#   scripts/test-nas-update.sh
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
script="${NAS_UPDATE:-$root/scripts/nas-update.sh}"
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
app="$tmp/app"
mkdir "$tmp/bin"

# A database as the backend's backup command writes it, of many pages; the one without tables is whole, too
python3 - "$tmp" <<'EOF'
import sqlite3, sys
db = sqlite3.connect(sys.argv[1] + "/whole.db")
db.execute("CREATE TABLE alembic_version (version_num TEXT)")
db.execute("CREATE TABLE notes (name TEXT)")
db.executemany("INSERT INTO notes VALUES (?)", [("x" * 1000,)] * 200)
db.commit()
db = sqlite3.connect(sys.argv[1] + "/empty.db")
db.execute("CREATE TABLE other (name TEXT)")
db.commit()
EOF

# The containers run an older image than the one that was pulled, until "compose up". The file "copies" says what each
# copy of the database is, one line for each: whole, cut or empty; the last one counts for all that follow
cat > "$tmp/bin/docker" <<EOF
#!/usr/bin/env bash
tmp="$tmp"
EOF
cat >> "$tmp/bin/docker" <<'EOF'
case "$*" in
    "compose ps "*) echo "container-${*: -1}" ;;
    "compose exec -T backend sh -c "*backup*)
        echo copy >> "$tmp/copied"
        what=$(head -n "$(wc -l < "$tmp/copied")" "$tmp/copies" | tail -n 1)
        case "$what" in
            whole) cat "$tmp/whole.db" ;;
            cut) head -c 20000 "$tmp/whole.db" ;;
            empty) cat "$tmp/empty.db" ;;
        esac ;;
    "compose up "*) touch "$tmp/updated" ;;
    "compose version" | "compose pull "* | "compose restart "* | "tag "* | "image prune "*) ;;
    "image inspect "*) echo new ;;
    "inspect "*com.docker.compose.oneoff*) echo ;;
    "inspect "*working_dir*) echo "$tmp/app" ;;
    "inspect "*com.docker.compose.project*) echo test ;;
    "inspect "*Config.Env*) echo "DATABASE_URL=sqlite:///./data/inventory.db" ;;
    "inspect "*Config.Image*) echo "example/image:latest" ;;
    "inspect "*"{{.State.Status}} "*) echo "running healthy" ;;
    "inspect "*State.Health*) echo healthy ;;
    "inspect "*"{{.Image}}"*) if [ -e "$tmp/updated" ]; then echo new; else echo old; fi ;;
    *) echo "docker: unexpected $*" >&2; exit 1 ;;
esac
EOF
chmod +x "$tmp/bin/docker"

failed=0
same() {
    if [ "$2" = "$3" ]; then echo "   ok: $1"; return; fi
    echo "   FAIL: $1: $2, not $3"
    failed=1
    sed 's/^/   | /' "$tmp/output" "$app/logs/update.log"
}
says() { same "says \"$1\"" "$(grep -cF -- "$1" "$app/logs/update.log")" "$2"; }
update() { # <what each copy is>...
    rm -rf "$app" "$tmp/updated" "$tmp/copied"
    mkdir "$app"
    touch "$app/compose.yaml" "$tmp/copied"
    printf '%s\n' "$@" > "$tmp/copies"
    code=0
    PATH="$tmp/bin:$PATH" BACKUP_PAUSE=0 bash "$script" "$app" > "$tmp/output" 2>&1 || code=$?
}
updated() { # after this many copies
    same "exit code" "$code" 0
    same "copies made" "$(wc -l < "$tmp/copied")" "$1"
    same "updated" "$(test -e "$tmp/updated" && echo yes)" yes
    same "the backup is the whole database" "$(gzip -dc "$app"/db-backups/inventory-*.gz | cmp - "$tmp/whole.db" && echo yes)" yes
}
not_updated() {
    same "exit code" "$code" 1
    same "copies made" "$(wc -l < "$tmp/copied")" 3
    same "nothing is updated" "$(test -e "$tmp/updated" || echo yes)" yes
    same "nothing is kept as a backup" "$(find "$app/db-backups" -type f | wc -l)" 0
    says "FAILED: database backup failed, not updating" 1
}

echo "== A whole copy"
update whole
updated 1
says "trying again" 0

echo "== The first copy is cut off"
update cut whole
updated 2
says "The backup is incomplete" 1
says "trying again" 1

echo "== Every copy is cut off"
update cut
not_updated
says "The backup is incomplete" 3

echo "== A database without tables"
update empty
not_updated
says "the database is empty" 3

[ "$failed" = 0 ] || { echo "FAILED"; exit 1; }
echo "All passed"
