#!/bin/bash
# Nightly auto-update for the inventory app (Docker, e.g. on a Synology NAS).
#
# Pulls the app images (backend, frontend) and, only if a newer image was
# published, backs up the SQLite database, recreates the app containers and waits
# until the backend is healthy. Without a new image it only checks that the
# backend is healthy. The compose/.env configuration is never
# changed by this script.
#
# Usage:   nas-update.sh [--force] [APP_DIR]
#   APP_DIR  folder containing the compose file (compose.yaml, docker-compose.yml, ...)
#            (default: the folder this script is in)
#   --force  recreate the app containers even if no new image was pulled
#            (e.g. after editing the compose file)
#
# Exit codes: 0 = up to date or updated successfully, 1 = failure (including a
#             backend that isn't healthy).
# See README_DOCKER.md ("Automatic updates") for the Task Scheduler setup.

set -uo pipefail

# Task Scheduler runs with a minimal PATH; Docker lives in /usr/local/bin on DSM
export PATH="$PATH:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin"

APP_SERVICES="backend frontend"
BACKUP_KEEP=5        # always keep at least the newest 5 backups
BACKUP_MIN_DAYS=7    # and every backup younger than 7 days
HEALTH_TIMEOUT=300
BACKUP_PAUSE=${BACKUP_PAUSE:-10}    # seconds before a backup that failed is tried again

FORCE=0
APP_DIR=""
for arg in "$@"; do
    case "$arg" in
        --force) FORCE=1 ;;
        -h|--help) sed -n '2,16p' "$0"; exit 0 ;;
        *) APP_DIR="$arg" ;;
    esac
done
APP_DIR="${APP_DIR:-$(cd "$(dirname "$0")" && pwd)}"
cd "$APP_DIR" || { echo "Cannot cd to $APP_DIR"; exit 1; }

LOG_DIR="$APP_DIR/logs"
BACKUP_DIR="$APP_DIR/db-backups"
mkdir -p "$LOG_DIR" "$BACKUP_DIR"
LOG_FILE="$LOG_DIR/update.log"

log() { echo "$(date '+%Y-%m-%d %H:%M:%S') $*" | tee -a "$LOG_FILE"; }
fail() { log "FAILED: $*"; exit 1; }

# A backup in progress: not named like a finished one (inventory-*.gz), so one
# that was cut off is never kept or restored as a backup
PARTIAL="$BACKUP_DIR/.partial"

# Only one run at a time (mkdir is atomic; flock isn't available everywhere).
# A run that was killed (e.g. by a shutdown) leaves its lock: it counts only while
# the process that made it is still this script (and not this very run, which may
# have got the same process id after a restart)
LOCK_DIR="$APP_DIR/.update.lock"
lock_is_stale() {
    local pid
    pid=$(cat "$LOCK_DIR/pid" 2>/dev/null)
    [ -n "$pid" ] || return 1
    [ "$pid" = $$ ] || ! grep -qaF "$(basename "$0")" "/proc/$pid/cmdline" 2>/dev/null
}
if ! mkdir "$LOCK_DIR" 2>/dev/null; then
    if lock_is_stale; then
        log "Taking over the lock of an update that was cut off"
    else
        log "Another update is running (remove $LOCK_DIR if it is stale)"
        exit 1
    fi
fi
echo $$ > "$LOCK_DIR/pid"
trap 'rm -f "$PARTIAL" "$LOCK_DIR/pid"; rmdir "$LOCK_DIR"' EXIT

compose_file=""
for f in compose.yaml compose.yml docker-compose.yaml docker-compose.yml; do
    [ -f "$f" ] && { compose_file=$f; break; }
done
[ -n "$compose_file" ] || fail "no compose file (compose.yaml or docker-compose.yml) in $APP_DIR"

if docker compose version >/dev/null 2>&1; then
    COMPOSE=(docker compose)
elif command -v docker-compose >/dev/null 2>&1; then
    COMPOSE=(docker-compose)
else
    fail "neither 'docker compose' nor 'docker-compose' found"
fi

# Reuse the project name of the running stack, so a project created in the
# Container Manager UI isn't duplicated under the folder name
if [ -z "${COMPOSE_PROJECT_NAME:-}" ]; then
    backend_id=$("${COMPOSE[@]}" ps -q backend 2>/dev/null | head -n1)
    # The container name comes from CONTAINER_PREFIX in .env (a second instance uses its own)
    prefix=$(sed -n 's/^CONTAINER_PREFIX=//p' .env 2>/dev/null | tail -n1 | tr -d "\"' \r")
    backend_name="${prefix:-inventory}-backend"
    [ -z "$backend_id" ] && backend_id=$(docker ps -aq --filter name="^${backend_name}\$" | head -n1)
    if [ -n "$backend_id" ]; then
        project=$(docker inspect -f '{{ index .Config.Labels "com.docker.compose.project" }}' "$backend_id" 2>/dev/null)
        workdir=$(docker inspect -f '{{ index .Config.Labels "com.docker.compose.project.working_dir" }}' "$backend_id" 2>/dev/null)
        # Never take over a stack that was started from another folder
        if [ -n "$workdir" ] && [ "$(cd "$workdir" 2>/dev/null && pwd -P)" != "$(pwd -P)" ]; then
            fail "$backend_name belongs to the stack in $workdir, not $APP_DIR; run the script from that folder or set COMPOSE_PROJECT_NAME"
        fi
        [ -n "$project" ] && export COMPOSE_PROJECT_NAME="$project"
    fi
fi
compose() { "${COMPOSE[@]}" "$@"; }

# Container of a service, running or stopped; not a one-off container ("compose
# run") that a backup cut off has left behind
container_of() {
    local ids id
    ids=$(compose ps -a -q "$1" 2>/dev/null) || return 1
    for id in $ids; do
        [ "$(docker inspect -f '{{ index .Config.Labels "com.docker.compose.oneoff" }}' "$id" 2>/dev/null)" = True ] && continue
        echo "$id"
        return 0
    done
    return 0
}

# Wait up to $HEALTH_TIMEOUT seconds for the backend's Docker healthcheck;
# leaves the last status in $status
wait_healthy() {
    local deadline=$(( $(date +%s) + HEALTH_TIMEOUT ))
    status=""
    while [ "$(date +%s)" -lt "$deadline" ]; do
        status=$(docker inspect -f '{{if .State.Health}}{{.State.Health.Status}}{{else}}{{.State.Status}}{{end}}' "$(container_of backend)" 2>/dev/null)
        [ "$status" = "healthy" ] && return 0
        sleep 10
    done
    return 1
}

# True if the service's container is missing or runs an older image than the local tag
needs_update() {
    local service=$1 cid image running latest
    cid=$(container_of "$service")
    [ -z "$cid" ] && return 0
    image=$(docker inspect -f '{{.Config.Image}}' "$cid") || return 0
    running=$(docker inspect -f '{{.Image}}' "$cid")
    latest=$(docker image inspect -f '{{.Id}}' "$image" 2>/dev/null) || return 0
    [ "$running" != "$latest" ]
}

log "Checking for updates in $APP_DIR (project: ${COMPOSE_PROJECT_NAME:-default})"
compose pull --quiet $APP_SERVICES >>"$LOG_FILE" 2>&1 || fail "docker pull failed (network or registry login?)"

changed=""
for service in $APP_SERVICES; do
    needs_update "$service" && changed="$changed $service"
done

if [ -z "$changed" ] && [ "$FORCE" -eq 0 ]; then
    # Nothing to install, but report a broken app (e.g. a backend crash-looping
    # after a change to .env) instead of calling it up to date
    if ! wait_healthy; then
        compose logs --tail 50 backend >>"$LOG_FILE" 2>&1
        fail "up to date, but the backend is not healthy (status: ${status:-unknown}); last logs in $LOG_FILE"
    fi
    log "Up to date"
    exit 0
fi
log "Updating:${changed:- (forced)}"

# Runs "sh -c <arguments>" in the running backend, if Docker calls it healthy. If
# not (or there is none), in a one-off backend container. A backend that keeps
# crashing can look running and end a moment later, in the middle of the command:
# Docker reports that in many ways, or not at all, and half of the output is out
# by then. It never gets healthy.
backend_sh() {
    if [ -n "$backend_cid" ] && [ "$(docker inspect -f '{{.State.Status}} {{if .State.Health}}{{.State.Health.Status}}{{end}}' "$backend_cid")" = "running healthy" ]; then
        compose exec -T backend sh -c "$@"
        return
    fi
    compose run --rm --no-deps -T --entrypoint sh backend -c "$@"
}

# Back up the database first: a new version may change it when it starts.
# Writes the backup to stdout, using the backend's own backup command (a consistent
# copy even while the backend is writing). An installation that still runs the
# former Python backend, or went back to it (README_DOCKER.md, "Coming from the
# Python backend"), has no such command in its container: there its Python makes
# the same copy. The container's sh looks which of the two it has.
backup_sqlite() {
    # shellcheck disable=SC2016  # $0 (the Python code) is expanded by the container's sh
    backend_sh 'if command -v inventory >/dev/null 2>&1; then exec inventory backup -; else exec python -c "$0"; fi' '
import os, sqlite3, sys, tempfile
path = os.environ["DATABASE_URL"].split("sqlite:///", 1)[1]
tmp = tempfile.NamedTemporaryFile(suffix=".db", delete=False)
tmp.close()
src = sqlite3.connect("file:%s?mode=ro" % path, uri=True)
dst = sqlite3.connect(tmp.name)
src.backup(dst)
dst.close()
src.close()
with open(tmp.name, "rb") as f:
    sys.stdout.buffer.write(f.read())
os.unlink(tmp.name)
'
}

# True if the file is a whole backup of a database with content: the backup command
# makes a valid copy of an empty file, too. An inventory database has the table
# alembic_version. Says on stderr what is wrong
backup_is_good() {
    local head page pages
    gzip -t "$1" || { echo "The backup is not a whole gzip file" >&2; return 1; }
    [ "$(gzip -dc "$1" | head -c 15)" = "SQLite format 3" ] \
        || { echo "The backup is not a SQLite database" >&2; return 1; }
    # A copy that was cut off without an error is shorter than it says itself: SQLite keeps the page size in the
    # bytes 16 and 17 (1 means 65536) and the number of pages in 28 to 31
    # shellcheck disable=SC2207  # numbers, split on purpose
    head=($(gzip -dc "$1" | head -c 32 | od -An -v -tu1))
    page=$(( head[16] * 256 + head[17] ))
    [ "$page" -ne 1 ] || page=65536
    pages=$(( ((head[28] * 256 + head[29]) * 256 + head[30]) * 256 + head[31] ))
    [ "$(gzip -dc "$1" | wc -c)" -eq $(( page * pages )) ] \
        || { echo "The backup is incomplete: not the $pages pages of $page bytes it should have" >&2; return 1; }
    [ "$(gzip -dc "$1" | grep -ac alembic_version)" -gt 0 ] \
        || { echo "The backup has no inventory tables: the database is empty" >&2; return 1; }
}

# Makes a checked backup in the file $1, which is either the whole backup or left as it was. Tried up to three times: on a
# busy machine Docker may lose the end of what a container writes
make_backup() {
    local try
    for try in 1 2 3; do
        # Removed first: the rest of a run that was killed may still be writing to it
        rm -f "$PARTIAL"
        { backup_sqlite | gzip > "$PARTIAL" && backup_is_good "$PARTIAL" && mv "$PARTIAL" "$1"; } 2>>"$LOG_FILE" \
            && return 0
        [ "$try" -lt 3 ] || return 1
        log "Copying the database failed (reason in $LOG_FILE), trying again"
        sleep "$BACKUP_PAUSE"
    done
}

backend_cid=$(container_of backend) || fail "cannot look up the backend container, not updating"
if [ -n "$backend_cid" ]; then
    database_url=$(docker inspect -f '{{range .Config.Env}}{{println .}}{{end}}' "$backend_cid" \
        | sed -n 's/^DATABASE_URL=//p' | head -n1)
    has_database=yes
else
    # A first installation, or a database whose container was removed ("docker-compose down")
    # shellcheck disable=SC2016  # expanded by the container's sh
    answer=$(backend_sh 'if [ -e "${DATABASE_URL#sqlite:///}" ]; then echo "yes $DATABASE_URL"; else echo "no $DATABASE_URL"; fi' \
        2>>"$LOG_FILE") || fail "cannot look for a database, not updating (reason in $LOG_FILE)"
    has_database=${answer%% *}
    database_url=${answer#* }
fi
case "$database_url" in
    sqlite:///*) ;;
    *) fail "the backend's DATABASE_URL is not a sqlite:/// URL, so its database can't be backed up; not updating" ;;
esac
if [ "$has_database" = no ]; then
    log "No database to back up yet (first installation)"
else
    backup="$BACKUP_DIR/inventory-$(date '+%Y%m%d-%H%M%S').sqlite.gz"
    make_backup "$backup" || fail "database backup failed, not updating (reason in $LOG_FILE)"
    log "Database backup: $backup"
    # Delete a backup only if it is beyond the newest $BACKUP_KEEP and older than $BACKUP_MIN_DAYS days
    ls -1t "$BACKUP_DIR"/inventory-*.gz 2>/dev/null | tail -n +$((BACKUP_KEEP + 1)) | while read -r old; do
        if [ -n "$(find "$old" -mmin +$((BACKUP_MIN_DAYS * 24 * 60)))" ]; then
            rm -f "$old" && log "Removed old backup $(basename "$old")"
        fi
    done
fi

# Keep the running images as :previous, so pruning can't remove them and a
# rollback stays possible (see "Rolling back an update" in README_DOCKER.md)
for service in $changed; do
    cid=$(container_of "$service")
    [ -z "$cid" ] && continue
    image=$(docker inspect -f '{{.Config.Image}}' "$cid")
    docker tag "$(docker inspect -f '{{.Image}}' "$cid")" "${image%:*}:previous" \
        && log "Kept current $service image as ${image%:*}:previous"
done

compose up -d $APP_SERVICES >>"$LOG_FILE" 2>&1 || fail "docker compose up failed"
# nginx resolves the backend's address once at startup; a recreated backend may have a new one
# (also without a new image: --force after an edit of the compose file)
if [ "$(container_of backend)" != "$backend_cid" ]; then
    compose restart frontend >>"$LOG_FILE" 2>&1 || fail "restarting frontend failed"
fi

if ! wait_healthy; then
    compose logs --tail 50 backend >>"$LOG_FILE" 2>&1
    fail "backend not healthy after ${HEALTH_TIMEOUT}s (status: ${status:-unknown}); last logs in $LOG_FILE, backup in $BACKUP_DIR"
fi

# Remove superseded (dangling) images to save disk space
docker image prune -f >/dev/null 2>&1

log "Update complete, backend healthy"
