# Inventory backend in Go — design

Date: 2026-12-15. Status: approved (2026-12-15).

> **Outcome (2026-12-16):** Go replaced Python. The Go backend runs on the NAS since 2026-12-16, and Andreas decided
> the same day to delete Python, its tests and the trial tools (last commit with them: `81d09fa`); `backend-go/` is now
> `backend/`. Memory of its own (`RssAnon + VmSwap`), measured on a laptop, not on the NAS: 8.7 MiB idle and 19.5 MiB
> after a session with uploads, instead of Python's 75.8 and 119.7.
>
> Other than planned:
> - The image is published under both names, `backend` and `backend-go`, until the NAS uses the plain one.
> - `nas-update.sh` can still back up through a running Python container, for installations that come from Python.
> - `scripts/dev-backend.sh` stays, for the Go backend.
> - The deleted `scripts/test-parity.sh` also failed CI when a Go test was skipped or built only on some systems. Nothing
>   checks that now.
> - The migration runner is still to come, with the first schema change (`0003`).

Follows the family survey's move (family-survey `docs/superpowers/specs/2026-12-14-go-backend-design.md`, "the survey
design" below). What that one settled and this one doesn't mention applies here too.

## Why

The NAS has 1.75 GB RAM for ~25 containers and swaps heavily. The survey's backend reloads in about 5 s in Go instead
of 25 s, and uses far less memory of its own (locally 15 instead of 98 MiB). Andreas moves the family apps one by one;
the inventory is second. It is also where the code every app needs (the hub's client, pictures) becomes shared.

## Goals

- A Go backend that is a drop-in replacement: same API, SQLite file, files on disk and environment; the frontend and
  the browser tests work unchanged.
- The hub client, its fake and the picture handling in one Go module in family-hub, used by the inventory and then by
  the survey.
- At the end Python is gone and the Go backend has the plain name.

## Non-goals

- New features. The backend is frozen until the switch.
- Sharing more than that module: login middleware, people, visibility, errors and database set-up stay in each app.
- A migration runner. It comes with the first schema change (`0003`).
- A trial period with measurements: the survey settled that question.

## Anti-goals (a failure even if it "works")

- Weaker privacy: a price, receipt, budget link or hidden thing visible to someone who doesn't see it today.
- A database or file the Python backend can't use any more: until Python is deleted, switching back is a small edit.
- Apps that need only the hub client having to install libvips.

## Approaches considered

1. **The shared code as a Go module in family-hub** — *Andreas's choice.* Next to the Python client and the hub it
   must match; apps pin a version. Costs a family-hub PR first.
2. Copy from the survey, share later: quickest start, but every login fix is then made per app.
3. A repository of its own: one more to maintain, and away from the hub's tests.

The stack is the survey's: Huma on `net/http`, sqlc, `mattn/go-sqlite3`, libvips through govips.

## Part 1: the shared module (family-hub `go/`)

Module `github.com/frankandreas/family-hub/go`, released by tags `go/v0.1.0` and so on. Both repositories are public, so
apps fetch it without a login. Nothing publishes it: the tag is the release. Three packages, moved from the survey:

- **`hub`**: the client. The default app key, a constant in the survey, becomes a field (`DefaultAppKey`). It reads
  its own environment variables instead of importing an app's config. No cgo.
- **`hub/fakehub`**: the fake hub for the apps' tests. No cgo.
- **`pictures`**: an upload in, a processed picture out; no database, no HTTP. The app says what it wants:

  | Option | Survey | Inventory |
  |---|---|---|
  | formats taken | JPEG, PNG, WebP, GIF, HEIC | JPEG, PNG, WebP, HEIC |
  | most pixels | 89,478,485 | 64,000,000 |
  | long side, thumbnail side | as in its `limits.go` | 1600, 320 |
  | output, quality, thumbnail quality | WebP 82, 82 | JPEG 85, 80 |

  Errors are plain Go values (`ErrUnreadable`); each app turns them into its own codes. The size limit in bytes stays
  in the apps. One picture at a time, and memory handed back afterwards, as in the survey.

**Kept in step with the hub:** family-hub's tests already compare the Python fake with the real hub. The Go fake is
compared with a golden file written by the Python fake; that file's script moves here too, and CI fails when the file is
out of date. So a change in the hub reaches the Go fake's tests.

family-hub CI gets one job (vet and tests in a dev image with libvips); Dependabot also watches `go/`. A short
`go/README.md` says how to use the module and how to release it.

**The survey** moves onto the module in a PR of its own, after the inventory's backend passes its tests, so the module's
shape is proven by two users. No behaviour change there.

## Part 2: the Go backend (family-inventory `backend-go/`)

Commands as in the survey: `inventory serve`, `inventory healthcheck`, `inventory backup`. Image
`ghcr.io/frankandreas/family-inventory/backend-go` until Python is deleted.

### The contract

All 24 routes, with paths, parameters, status codes, error codes, JSON fields and `null`s as today. 422 answers must
match by status and by `Value error, <code>` messages only, and never repeat what was sent. `openapi.json` keeps its
schema names; `check-types` and `tsc` must pass. Points the survey didn't have:

- **Partial changes.** `PATCH /api/things/{id}` tells "not sent" from "sent as null"; `null` for `name`, `visibility`,
  `price_public` or `fields` is refused. Unknown keys are refused where they are today (`ThingPatch`, `ThingIn`,
  `DisposeIn`, `AttachmentPatch`, the budget's inputs).
- **Files** are served with `Cache-Control: private`, `nosniff`, the stored type and an inline `Content-Disposition`
  encoded as today. Range requests keep working (PDF viewers use them). *My call:* Go may also answer 304, after the same
  visibility check.

### Rules carried over exactly

- **Seeing and changing** (`visibility.py`, `things.py`): the whole "who sees what" table. Hidden is always "not found".
  The rule exists once in Go and once in SQL, as today, and a test compares the two over every combination.
- **Prices and receipts:** never from outside; who entered a price, or uploaded a receipt, sees it; the switch is the
  parents' only. An outside request sending the switch is refused whatever its stored value (issue #3).
- **The bin:** 30 days, cleared at start and at most hourly from the start page; rows first, then files; a failed clearing
  never breaks the page.
- **People:** as today, including that a removed person's "Only me" things become "Parents", in the same transaction.
- **Search:** accents and case ignored, every word must occur; sorting by the folded name.
- **Budget connection:** the person's own hub token, home only, redirects never followed, ids escaped as one path segment.

### Deliberate differences

All are my calls:

1. **People refresh in the background**, as in the survey, so nobody waits for the hub's routine refresh. Unknown people,
   a changed role or theme, and the owner picker still refresh within the request.
2. **Things from the budget are written in one transaction.** Python commits step by step and undoes by hand. In Go the
   receipts are fetched and processed first, files are written next, then all rows at once; on failure the files are
   removed. A receipt is processed once and its file copied per thing.
3. **The budget gets 5 s to start answering and 60 s for a whole file.** Python's 5 s counts per read, Go's simple timeout
   would count the whole download and fail on a slow one. Answers are capped at 25 MB; the budget's own limit is 10 MB.
4. **Pictures aren't byte-identical** to Pillow's. Tests compare format, orientation, missing metadata and size (± 1 px).
   A JPEG with damaged EXIF is stored (as in the survey), where Python answers 500: Pillow trips over it.
5. **An empty answer (204) has no Content-Type.** Python sends `application/json` with nothing after it.
6. **A range past a file's end** is a 416 with the same `Content-Range`, but Go says so in words and keeps the file's
   `nosniff` and `Content-Disposition`; Python's answer is empty.
7. **What is transparent in a picture becomes white.** Python makes it black, and black drawings on it unreadable.
8. **A hidden file of a thing in the bin is absent:** restoring it is a 404 `attachment_not_found`. Python's
   `thing_in_bin` or `thing_not_found` tells that the file exists.
9. **A filter sent empty counts as not sent** (`?owner=`, `?warranty=`, `?disposed=`). Python answers an empty list or a
   422. The page never sends one.
10. **`If-None-Match` with a file's own ETag is answered with 304,** after the same visibility check as any read. Python
    sends the file again.
11. **Two 422s name other places (`loc`),** which the page doesn't read: a `null` name is listed twice, and broken JSON
    comes without its position.

The contract check (`ALLOWED` in `scripts/contract_session.py`) allows 4 to 11, at single steps only. 1 to 3 don't show in
it: they are about timing and about what is left after a failure.

### Database and files

- Schema version `0002`. Go creates it in an empty database, identical to Alembic's, and refuses any other version.
- Values stored as SQLAlchemy stores them: times as UTC text with microseconds, dates as `YYYY-MM-DD`, enums by name.
- One connection. Nothing slow (decoding, the hub, the budget, file writes) happens while a transaction holds it.
- `files/<id>` and `thumbs/<id>.jpg` as today: only a uuid becomes a path, and files are written under another name first.
- Time zone data is built into the binary, because `TZ` decides what "today" is for warranties.

## Tests

- Each of the 174 Python tests gets a Go counterpart or a written reason. The survey's parity check enforces it in CI.
- The contract check runs one scripted session against both backends and compares the answers. It includes the fake budget,
  an outside visitor, a child and a parent.
- The browser tests run against both backends in CI until Python is deleted.
- Switching back is tested: a database and files written by Go are opened and read by Python, and the other way round.

The trial tools come from family-survey commit `211d153`.

## Rollout

1. family-hub PR with the module; after its merge, the tag `go/v0.1.0`.
2. family-inventory PR with `backend-go/`, the trial tools, CI, the new `nas-update.sh` (its backup works with both
   backends) and the switching steps in `README_DOCKER.md`.
3. family-survey PR: the module instead of its own copies.
4. Andreas makes the new image package public, copies `nas-update.sh` to the NAS first, then switches the backend's
   image and healthcheck lines.
5. When Andreas is content: a PR deletes Python, its tests and the trial tools; `backend-go/` becomes `backend/` and the
   image takes the plain name. The NAS is switched to it, then the `-go` package can go.

Merging, the NAS and package visibility are Andreas's. Going back before step 5 means undoing the two lines.

## Left to the builder

- Package layout in `internal/`, test helpers, the exact Go shape of the picture options and of "sent or not" values.
- How the work is split into commits.
