# Inventory backend in Go — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A Go backend for family-inventory that replaces the Python one without any change to the frontend, database or files, built on a Go module in family-hub that the survey then uses too.

**Architecture:** family-hub gets a Go module (`go/`) with the hub client, its fake and the picture processing, moved out of family-survey. family-inventory gets `backend-go/` next to the untouched Python backend: Huma on `net/http`, sqlc over SQLite, files on disk. A thing is loaded whole (owner, fields, attachments) by package `store`; `visibility` decides what is seen; the rule packages write; `api` holds only routes.

**Tech Stack:** Go (`go 1.26.10` in go.mod, image `golang:1.27.5-trixie`), Huma v2.41.0, sqlc v1.31.1, mattn/go-sqlite3 v1.14.55, govips v2.20.0, `log/slog`, standard `testing`.

**Spec:** `docs/superpowers/specs/2026-12-15-go-backend-design.md` (this repo). It builds on family-survey `docs/superpowers/specs/2026-12-14-go-backend-design.md`.

## Global Constraints

- The Python backend (`backend/`, `tests/`) is not changed by Tasks 1–13. It is the reference: where this plan and the Python code disagree on behaviour, Python wins, except for the spec's four "Deliberate differences".
- No new features, no schema change. Schema version `0002`; any other version is refused.
- "Survey" below means `~/work/family-survey/backend/` on main; "trial tools" means `git show 211d153:<path>` in family-survey.
- A hidden thing or attachment is always 404 (`thing_not_found`, `attachment_not_found`), never 403.
- Prices, receipts and budget links never go to a request from outside, nor does the backend call the budget for one.
- Errors: `{"detail": "<code>"}` or `{"detail": {"code": …, <params>}}`; validation answers 422 and never repeats what was sent.
- Logs never contain tokens, cookies, Cloudflare assertions or file contents.
- There is one database connection: inside `store.InTx` use only the `tx`, never the `*sql.DB` (it would deadlock), and never decode, write files or call the hub or budget there.
- Stored values: datetimes `YYYY-MM-DD HH:MM:SS.ffffff` (naive UTC), dates `YYYY-MM-DD`, enums by name, ids uuid4 strings.
- Every statement that changes a row of `things` sets `updated_at` to now: SQLAlchemy's `onupdate` does it in Python, also for deleting, restoring, a cleared cover and the bulk change for removed people (checked 2026-12-15). Where nothing changes (clearing a cover the thing doesn't have), no statement runs.
- `hub` and `hub/fakehub` in the shared module must build with `CGO_ENABLED=0`.
- All Go commands run through the repo's `scripts/go-dev.sh`; nothing is installed on the host.
- Test data is invented: the repositories are public.
- PR titles and commits follow Conventional Commits, with the session's trailers. Merging is Andreas's.

## Review Focus

1. **`null` for something that can't be empty** (`name`, `visibility`, `price_public`, `fields` in a PATCH): 422, nothing changed; not a 500 and not silently the default. → Task 7
2. **File names with umlauts, quotes, emoji or line breaks**: the upload works and the download's header is the one Python sends. → Task 8
3. **Unusual pictures** (CMYK or grey JPEG, transparent or 16-bit PNG): a normal RGB JPEG, not an error or a black page. → Task 2
4. **A budget that answers but sends a big receipt slowly** (more than 5 s in total): the import works. → Task 10
5. **Someone uploads a big photo while others use the app**: their requests are answered meanwhile. → Task 8

## Files

| Where | What |
|---|---|
| family-hub `go/hub`, `go/hub/fakehub`, `go/pictures` | shared module |
| `backend-go/cmd/inventory` | `serve`, `healthcheck`, `openapi`, `backup` |
| `internal/{config,ids,pytext,apierr,auth,people,db}` | taken from the survey, adapted |
| `internal/store` | a thing with owner, fields, attachments; transactions |
| `internal/visibility` | who sees and changes what |
| `internal/things`, `internal/search` | adding and changing; finding |
| `internal/files`, `internal/attachments` | files on disk; rules for attachments |
| `internal/bin` | bin, restoring, purge |
| `internal/budget`, `internal/budgetimport` | the budget's client; links, preview, import |
| `internal/api`, `internal/apitest` | routes and JSON types; test world |

---

# PR 1: family-hub, the shared module

Branch `feat/go-module` in `~/work/family-hub`.

### Task 1: Module with the hub client and the fake hub

**Files:**
- Create: `go/go.mod`, `go/go.sum`, `go/dev.Dockerfile`, `go/hub/client.go`, `go/hub/client_test.go`, `go/hub/export_test.go`, `go/hub/fakehub/{fakehub,fakehub_test}.go`, `go/hub/fakehub/testdata/{dump_python_fake.py,python_fake_answers.json}`, `scripts/go-dev.sh`
- Modify: `.github/workflows/pr-checks.yml`, `.github/dependabot.yml`

**Interfaces:**
- Consumes: survey `internal/hub/**` (move the code with its tests).
- Produces: module `github.com/frankandreas/family-hub/go`. Package `hub`: as in the survey, plus the field `Client.DefaultAppKey string` (used when `HUB_APP_KEY` is empty). Package `fakehub`: as in the survey.

- [ ] **Step 1:** Create `go/go.mod` (module path above, `go 1.26.10`), `go/dev.Dockerfile` (the survey's without sqlc) and `scripts/go-dev.sh` (the survey's; image `family-hub-go-dev`, cache volume `family-hub-go-cache`, folder `go/`). Run `scripts/go-dev.sh go version` → prints go1.27.5.
- [ ] **Step 2: failing tests.** Copy the survey's three test files with the new import path and add to `client_test.go`:

```go
func TestAppKeyFromTheEnvironmentOrTheDefault(t *testing.T) {
	c := &hub.Client{DefaultAppKey: "inventory"}
	t.Setenv("HUB_APP_KEY", "")
	if got := c.AppKey(); got != "inventory" { t.Errorf("default: %q", got) }
	t.Setenv("HUB_APP_KEY", " other ")
	if got := c.AppKey(); got != "other" { t.Errorf("from the environment: %q", got) }
}
```

  Run `scripts/go-dev.sh go test ./hub/...` → FAIL (package missing).
- [ ] **Step 3:** Move `client.go` and `fakehub.go`. Replace the import of the survey's `config` by an unexported `env(name, def string) string` with the same body; drop the constant `defaultAppKey`.
- [ ] **Step 4:** Run `scripts/go-dev.sh go test ./hub/...` → PASS, and `scripts/go-dev.sh env CGO_ENABLED=0 go build ./hub/...` → no output.
- [ ] **Step 5:** Correct the path in the docstring of `dump_python_fake.py`. Regenerate with `PYTHONPATH=client python3 go/hub/fakehub/testdata/dump_python_fake.py`; `git diff --stat` on the JSON shows nothing (it equals the survey's copy).
- [ ] **Step 6:** CI job `go` ("Go module") in `pr-checks.yml`: run the script from step 5 and then `git diff --exit-code go/hub/fakehub/testdata`; build the dev image as the survey's job does (cache scope `go-dev`); run `go vet ./... && go test ./...` and the `CGO_ENABLED=0` build. Dependabot: `gomod` and `docker` for `/go`, in the style of the existing entries.
- [ ] **Step 7:** Commit `feat(go): hub client and fake hub as a Go module`.

### Task 2: Picture processing with options

**Files:**
- Create: `go/pictures/pictures.go`, `go/pictures/pictures_test.go`, `go/pictures/export_test.go`, `go/pictures/testdata/` (the survey's samples, plus `cmyk.jpg`, `grey.jpg`, `transparent.png`, `grey16.png`)

**Interfaces:**
- Consumes: survey `internal/pictures/process.go` and its tests.
- Produces:

```go
type Format string // JPEG "jpeg", PNG "png", WebP "webp", GIF "gif", HEIC "heic"
type Output string // OutputWebP "webp", OutputJPEG "jpeg"
type Options struct {
	Formats               []Format
	MaxPixels             int64
	Edge, ThumbEdge       int
	Output                Output
	Quality, ThumbQuality int
}
type Processed struct { Content, Thumb []byte; Width, Height int }
var ErrUnreadable = errors.New("picture unreadable")
func Start() error
func Process(ctx context.Context, data []byte, o Options) (Processed, error)
```

- [ ] **Step 1: failing tests.** Port the survey's processing tests (those in `pictures_test.go` that call `Process`) with the survey's options: formats all five, `MaxPixels 89478485`, `Edge 1600`, `ThumbEdge 400`, WebP, 82, 82. Add, with the inventory's options (no GIF, `64_000_000`, 1600, 320, JPEG, 85, 80):
  - `TestJPEGOutputIsAnUprightJPEGWithoutMetadata`: `jpeg_3000x1000_orientation6_gps.jpg` → content and thumb decode with `image/jpeg`; 533×1600 (± 1) and at most 320 a side; no `Exif` bytes in either.
  - `TestAFormatNotAskedForIsUnreadable`: the GIF sample → `errors.Is(err, ErrUnreadable)`.
  - `TestMorePixelsThanAllowedIsUnreadable`: `jpeg_800x600.jpg` with `MaxPixels: 479_999` → `ErrUnreadable`; with `480_000` → no error.
  - `TestUnusualPicturesBecomeRGBJPEGs`: the four new samples, each with a red (200,30,30) area (grey ones: mid-grey) → decoded colour model is YCbCr, centre pixel within 12 per channel of the original.
  - `TestUnknownOutputIsRefused`: `Output: ""` → an error that is not `ErrUnreadable`.

  Run `scripts/go-dev.sh go test ./pictures` → FAIL.
- [ ] **Step 2:** Implement from `process.go`. The size limit in bytes, the SHA-256 and `apierr` stay out (the apps' business). For JPEG: convert to sRGB (`vips_colourspace`), flatten transparency on black, save with `keep` none. Embedded colour profiles are dropped without converting, as today. Keep the one-at-a-time slot, the cancellation and `malloc_trim`.
- [ ] **Step 3:** Run → PASS. `scripts/go-dev.sh go vet ./...` → clean.
- [ ] **Step 4:** `go/README.md`: what the packages do, that only `pictures` needs libvips, how to use each (one short example), how to release (after the merge: `git tag go/v0.1.0 && git push origin go/v0.1.0`; minor for additions, major never without moving the apps). Link it from `README.md` ("For apps") and `client/README.md`; the latter says that a change to the Python fake needs the golden file regenerated.
- [ ] **Step 5:** Commit `feat(go): picture processing in the shared module`. Push, open the PR `feat: shared Go module with the hub client and picture handling`.

Until it is merged, the inventory uses the pushed commit (`go get github.com/frankandreas/family-hub/go@<commit>`). After the merge: push the tag `go/v0.1.0` on main's merge commit and switch the inventory to it.

---

# PR 2: family-inventory, the Go backend

Branch `feat/go-backend`, from `docs/go-backend-design`. Paths are in `backend-go/` unless they start with another folder.

### Task 3: Skeleton, database and CI

**Files:**
- Create: `scripts/go-dev.sh`, `scripts/dump-schema.sh`, `dev.Dockerfile`, `Dockerfile`, `.dockerignore`, `go.mod`, `sqlc.yaml`, `cmd/inventory/{main,main_test}.go`, `internal/config/*`, `internal/ids/*`, `internal/pytext/{pytext,pytext_test}.go`, `internal/apierr/*`, `internal/db/{db,backup,time,date}.go` with tests, `internal/db/{create_0002,schema_0002}.sql`, `internal/db/queries/`, `internal/api/{api,cors,health_test}.go`
- Modify: `.github/workflows/pr-checks.yml`, `.github/dependabot.yml`

**Interfaces:**
- Consumes: the survey's files of the same names; trial tools `scripts/go-dev.sh`, `scripts/dump-schema.sh`.
- Produces: module `github.com/frankandreas/family-inventory/backend`. `db.Open(url) (*sql.DB, error)`, `db.Setup(*sql.DB) error`, `db.Backup(url, dest string, stdout io.Writer) error`, `db.Time`, `db.NullTime`; new `db.Date{time.Time}` and `db.NullDate = sql.Null[db.Date]` (scan text or time, value and JSON `YYYY-MM-DD`). `pytext.Strip`, `Casefold`, `Len`, `Cut`, new `pytext.Split(s string) []string` (Python's `str.split()`). `api.Deps{DB *sql.DB; Hub *hub.Client; Auth *auth.Auth; Budget *budget.Client; Now func() time.Time}` (fields arrive with their tasks), `api.New(Deps) http.Handler`, `api.Document() ([]byte, error)`.

- [ ] **Step 1:** Scripts and images from the survey/trial tools with `survey` → `inventory` (image `family-inventory-go-dev`, volume `family-inventory-go-cache`). `scripts/dump-schema.sh` writes `schema_0002.sql` and `create_0002.sql` from Alembic head `0002`; commit both.
- [ ] **Step 2: failing tests:**
  - `TestHealth`: `GET /health` → 200 `{"status":"ok"}`.
  - From the survey's `db_test.go`: creates Alembic's schema, accepts `0002`, refuses `0001` and `0003` naming the version, the backup tests, the time formats. Named for parity: `TestFreshDatabaseUpgradesToHead`, `TestSetupIsIdempotent`, `TestConstraintsAreNamed`.
  - `TestDateIsStoredAndSentAsPythonDoes`: `2026-10-30` through a `DATE` column; the raw text is `2026-10-30`, the JSON `"2026-10-30"`, NULL stays null.
  - `TestSplitAsPython`: `" a\tb\u00a0c\x1fd "` → `[a b c d]`.
  - `TestTimeZoneIsBuiltIn` (in `cmd/inventory`): with `ZONEINFO` pointing to an empty folder, `time.LoadLocation("Europe/Zurich")` succeeds.

  Run `scripts/go-dev.sh go test ./...` → FAIL.
- [ ] **Step 3:** Implement. `main.go` imports `time/tzdata`; the default database is `sqlite:///./data/inventory.db`; API title "Family Inventory API", version "0.1.0". Run → PASS.
- [ ] **Step 4:** Unknown keys: the survey's `allowUnknownProperties` loosens every type. Here it skips the types Python marks `extra="forbid"`, listed in `strictTypes = {"ThingPatch", "ThingIn", "DisposeIn", "AttachmentPatch", "BudgetThingIn", "BudgetThingsIn"}`. (Tested with the routes, Tasks 7–10.)
- [ ] **Step 5:** `docker build backend-go` succeeds; a container with `inventory healthcheck` exits 0. CI job "Go backend tests" as the trial's `backend-go` job, without the parity step (Task 11 adds it). Dependabot `gomod` and `docker` for `/backend-go`.
- [ ] **Step 6:** Commit `feat(go): skeleton, database setup and CI job`.

### Task 4: Login and people

**Files:**
- Create: `internal/auth/auth.go`, `internal/people/{people,people_test}.go`, `internal/db/queries/users.sql`, `internal/api/{users,schemas}.go`, `internal/api/{hub_login,outside_login,login_routes,main}_test.go`, `internal/apitest/apitest.go`

**Interfaces:**
- Consumes: shared `hub`, `fakehub`; Task 3.
- Produces: `auth.Viewer{q.User; Outside bool}` with `IsParent() bool`; `auth.New`, `(*Auth).Middleware`, `auth.ViewerFrom(ctx) Viewer`, `auth.RequestToken(r) (string, bool)` — as in the survey, `CSRFValue = "inventory"`. `people.New`, `Refresh`, `RefreshSoon`, `WaitForRunning`, `InBackground`. In `api`: `loggedIn`, `request(ctx)`, `Time`, `UserRole`. `apitest.New(t) *World` with the parent `Admin` logged in and fields `Hub`, `DB`, `DataDir`; `SetNow`, `Do`, `Get`, `Call`, `AddPerson`, `RemoveFromHub`, `Login`, `Bearer`, `Cookie`, `Outside`.

- [ ] **Step 1: failing tests:** port all 27 tests of `tests/test_hub_login.py` and 5 of `tests/test_outside_login.py`; from the survey `login_routes_test.go` (every `/api` route but `/api/config` needs a login), the CORS test and its tests of the background refresh. Parity names throughout: `test_foo_bar` → `TestFooBar`.
- [ ] **Step 2:** Implement from the survey, with these differences: there is no `color` (the look is the theme alone); `apply` sets a removed person's `ONLY_ME` things to `PARENTS` in the same transaction:

```sql
-- name: RemovedPersonsThingsToParents :exec
UPDATE things SET visibility = 'PARENTS', updated_at = sqlc.arg(now) WHERE visibility = 'ONLY_ME' AND owner_id = sqlc.arg(owner_id);
```

- [ ] **Step 3:** Run → PASS. Commit `feat(go): hub login, people and the user routes`.

### Task 5: Things as stored, and who sees them

**Files:**
- Create: `internal/store/{store,store_test}.go`, `internal/visibility/{visibility,visibility_test}.go`, `internal/db/queries/{things,attachments}.sql`

**Interfaces:**
- Produces:

```go
package store
type Thing struct {
	q.Thing
	Owner       *q.User          // nil: the Household
	Fields      []q.ThingField   // by position
	Attachments []q.Attachment   // by created_at, then rowid; also those in the bin
}
func Get(ctx context.Context, tx q.DBTX, id string) (*Thing, error)                     // nil when there is none
func Visible(ctx context.Context, tx q.DBTX, v auth.Viewer, deleted bool) ([]*Thing, error)
func OfAttachment(ctx context.Context, tx q.DBTX, id string) (*q.Attachment, *Thing, error) // nil, nil when there is none
func InTx(ctx context.Context, conn *sql.DB, fn func(tx *sql.Tx) error) error
func IsReceipt(a q.Attachment) bool // RECEIPT, WARRANTY

package visibility
func CanSee(v auth.Viewer, t *store.Thing) bool
func CanChange(v auth.Viewer, t *store.Thing) bool
func SeesPrice(v auth.Viewer, t *store.Thing) bool
func SeesReceipt(v auth.Viewer, t *store.Thing, a q.Attachment) bool
func SeesAttachment(v auth.Viewer, t *store.Thing, a q.Attachment) bool
```

- [ ] **Step 1: failing tests:**
  - `TestTheQuerySaysWhatCanSeeSays`: for every combination of viewer (parent, child, other child), outside or not, owner (none, parent, child, other child), visibility (3) and deleted or not: `Visible(v, false)` holds the thing exactly when `CanSee`; `Visible(v, true)` exactly when it is deleted and `CanSee` would hold if it weren't.
  - `TestSeesPrice` and `TestSeesAttachment`, tables over parent/child/outside × `price_public` × who entered the price or uploaded the file (nobody, viewer, other) × who added the thing; expected values written out from the docstrings of `visibility.py`.
  - `TestVisibleLoadsFieldsAndAttachmentsInOrder`.
- [ ] **Step 2:** Implement. The visibility rule is in SQL once, in the query `VisibleThings`; fields, attachments and owners are then loaded with `sqlc.slice` by id, so a list costs four queries.
- [ ] **Step 3:** Run → PASS. Commit `feat(go): things as stored and who sees them`.

### Task 6: API types

**Files:**
- Create: `internal/opt/{opt,opt_test}.go`, `internal/api/out.go`, `internal/api/schemas_test.go`, `scripts/compare-api-types.sh`
- Modify: `internal/api/schemas.go`

**Interfaces:**
- Produces: `opt.Of[T any]{Set, Null bool; Value T}` with `UnmarshalJSON` and a Huma `Schema`; every type of `backend/app/schemas.py` under its Python name; `thingOut(v auth.Viewer, t *store.Thing) ThingOut`, `thingSummary(t) ThingSummary`, `attachmentOut(a) AttachmentOut`, `binOut(things, attachments) BinOut`. `things.Changes` (Task 7) is filled from `ThingPatch`.

- [ ] **Step 1: failing tests:** `TestOptTellsMissingFromNull` (`{}`, `{"shop":null}`, `{"shop":"x"}`); `TestThingOutLeavesOutWhatTheViewerMustNotSee` (child on a parent's gift: price fields null/null/false, `price_hidden` true, `receipts_hidden` 1; outside: no receipts, `receipts_hidden` 0, `budget_linked` false); `TestEmptyListsAreNotNull`.
- [ ] **Step 2:** Implement. Limits from `schemas.py`: name 1–200 after trimming, short texts 200, notes 10 000, field label 1–60 after trimming, field value 500, at most 50 fields, `price_cents` ≥ 0, 1–20 budget things, budget id 1–36. Lengths count code points.
- [ ] **Step 3:** `scripts/compare-api-types.sh` from the trial tools. Run it → empty diff of the types. Commit `feat(go): the API's types`.

### Task 7: Adding, changing, finding things

**Files:**
- Create: `internal/things/things.go`, `internal/search/{search,search_test}.go`, `internal/api/things.go`, `internal/api/{things,visibility,search}_test.go`

**Interfaces:**
- Produces:

```go
package things
type Field struct{ Label, Value string }
type Changes struct { // one member per key of ThingPatch; Set says whether it was sent
	Name, Manufacturer, Model, Shop, Location, Notes, CoverID opt.Of[string]
	OwnerID, PriceCents opt.Of[int64]; Visibility opt.Of[string]; PricePublic opt.Of[bool]
	PurchaseDate, WarrantyUntil, DisposedOn opt.Of[db.Date]; Fields opt.Of[[]Field]
}
func GetVisible(ctx, tx q.DBTX, v auth.Viewer, id string) (*store.Thing, error) // 404 thing_not_found
func CheckNew(ctx, tx q.DBTX, v auth.Viewer, c Changes) (Changes, error)         // may drop an unchanged price switch
func Insert(ctx, tx q.DBTX, v auth.Viewer, c Changes, link BudgetLink, now db.Time) (id string, err error)
func Update(ctx, tx q.DBTX, v auth.Viewer, t *store.Thing, c Changes, now db.Time) error
func Delete(ctx, tx q.DBTX, v auth.Viewer, t *store.Thing, now db.Time) error
func Dispose(ctx, tx q.DBTX, v auth.Viewer, t *store.Thing, on db.Date, removeFiles bool, now db.Time) error
type BudgetLink struct{ TransactionID, ItemID, AssetID *string }

package search
func Fold(s string) string
func Matches(t *store.Thing, query string) bool
func EndingSoon(ts []*store.Thing, today db.Date) []*store.Thing
func WarrantyRunning(t *store.Thing, today db.Date) bool
```

- [ ] **Step 1: failing tests:** port `tests/test_things.py` (21), `tests/test_visibility.py` (16) and `tests/test_search.py` (13). Add:
  - `TestPatchRefusesNullForWhatCantBeEmpty`: `name`, `visibility`, `price_public`, `fields` each sent as `null` → 422 and the thing unchanged.
  - `TestUpdatedAtMovesWithEveryChange`: a PATCH of a text, a PATCH of only the custom fields and a delete each move `updated_at`; reading doesn't.
  - `TestUnknownKeysAreRefused`: `{"nmae":"x"}` on POST, PATCH and dispose → 422; an unknown key inside a custom field is ignored.
  - `TestTodayIsTheDayAtHome`: `TZ=Europe/Zurich`, now 2026-10-30 23:30 UTC, warranty until 2026-10-30 → not in `?warranty=running`.
  - `TestFoldAsPython`: `"Straße"` → `"strasse"`, `"Äpfel"` → `"apfel"`, `"ﬁlter"` → `"filter"`.
- [ ] **Step 2:** Implement. Each route loads, checks and writes within one `store.InTx`. The order of the checks is Python's (`things.py`), because it decides which error is answered. `Fold`: NFKD, drop runes whose combining class isn't 0, then `pytext.Casefold`. Lists are filtered in Go after `store.Visible`. `/api/home` without the purge (Task 9); the `budget_*` filters of `/api/things` come with Task 10.
- [ ] **Step 3:** Run → PASS. Commit `feat(go): adding, changing and finding things`.

### Task 8: Files and attachments

**Files:**
- Create: `internal/files/{files,files_test}.go`, `internal/attachments/attachments.go`, `internal/api/attachments.go`, `internal/api/attachments_test.go`, `internal/apitest` (`PDF`, `JPEG`, `Upload`)

**Interfaces:**
- Produces:

```go
package files
const MaxBytes = 25 * 1024 * 1024
type Prepared struct { Content, Thumb []byte; ContentType string }  // Thumb nil: no picture
func Prepare(ctx context.Context, data []byte, contentType string) (Prepared, error) // 400 file_unreadable
func (p Prepared) Write(id string) error   // under another name first, then renamed; nothing left on failure
func Path(id string) (string, error)       // only a uuid
func ThumbPath(id string) (string, error)
func Remove(id string) error               // a missing file is fine

package attachments
func ShownName(filename, contentType string) string
func CheckUpload(v auth.Viewer, t *store.Thing, kind string) error
func CheckPhoto(kind string, hasThumbnail bool) error // 400 photo_not_an_image
func Insert(ctx, tx q.DBTX, v auth.Viewer, thingID, kind, filename, id string, p files.Prepared, now db.Time) error
func GetVisible(ctx, tx q.DBTX, v auth.Viewer, id string) (*q.Attachment, *store.Thing, error)
func ChangeKind(ctx, tx q.DBTX, v auth.Viewer, a *q.Attachment, t *store.Thing, kind string) error
func Delete(ctx, tx q.DBTX, v auth.Viewer, a *q.Attachment, t *store.Thing, now db.Time) error
func ToBin(ctx, tx q.DBTX, a q.Attachment, t *store.Thing, now db.Time) error // also clears the cover
```

- [ ] **Step 1: failing tests:** port `tests/test_attachments.py` (23). Add:
  - `TestShownNamesInTheHeader`: for `Müller "Beleg".pdf`, `📷.jpg`, `a\r\nb.pdf`, `C:\fotos\x.heic`: the stored name and the `Content-Disposition` equal Python's. Get the expected values by running the same uploads against the Python backend once, and write them into the test.
  - `TestAPdfCanBeReadInParts`: `Range: bytes=0-4` → 206 `%PDF-`, with `Cache-Control: private` and `nosniff`.
  - `TestOthersAreAnsweredWhileAPictureIsProcessed`: with processing held by a test hook in `files` (`WhilePreparing(f func()) (restore func())` in `export_test.go` or, as `api` tests need it, in `files/filestest`), `GET /api/things` answers within 2 s.
  - `TestAFailedInsertLeavesNoFile`: the thing is deleted from the database while the picture is processed → error and empty `files/` and `thumbs/`.
- [ ] **Step 2:** Implement. Upload order: see the thing and check the right to change; read at most `MaxBytes`+1 (413 `file_too_large`); `Prepare`; `CheckPhoto`; `Write`; then one transaction that loads and checks the thing again and inserts. If it fails, the file is removed. `Prepare` uses the shared module with the inventory's options from Task 2; content starting with `%PDF-` is kept as it is. Multipart as in the survey's `pictures.go`; the form type keeps the name it has in `frontend/openapi.json`. Files are sent with `http.ServeContent`; `Content-Disposition` is `inline; filename="…"` when the name needs no escaping, else `inline; filename*=utf-8''<percent-encoded>`.
- [ ] **Step 3:** `things.Dispose` now bins photos and manuals through `attachments.ToBin`. Run all → PASS. Commit `feat(go): files and attachments`.

### Task 9: The bin

**Files:**
- Create: `internal/bin/bin.go`, `internal/api/bin.go`, `internal/api/bin_test.go`
- Modify: `internal/api/things.go` (home), `cmd/inventory/main.go` (purge at start)

**Interfaces:**
- Produces: `bin.Things(ctx, tx, v) ([]*store.Thing, error)`, `bin.Attachments(ctx, tx, v) ([]Binned, error)` with `Binned{q.Attachment; ThingName string}`, `bin.RestoreThing(ctx, tx, v, id) error`, `bin.RestoreAttachment(ctx, tx, v, id) error`, `bin.PurgeOn(deletedAt db.Time) db.Time`, `bin.Purger{DB *sql.DB; Log *slog.Logger}` with `IfDue(ctx, now db.Time)` (at most hourly, safe for concurrent use, logs and swallows failures) and `Run(ctx, now) (int, error)`.

- [ ] **Step 1: failing tests:** port `tests/test_bin.py` (18). Add `TestUpdatedAtMovesWithRestoringAndALostCover`: restoring a thing, and binning its cover photo, move `updated_at`; binning another file doesn't. `TestPurgeRunsAtStart` calls the function `serve` uses.
- [ ] **Step 2:** Implement. Purge: rows in one transaction, files after the commit, one stuck file doesn't keep the others. Both lists are newest first; the purge cutoff is strictly older than 30 days.
- [ ] **Step 3:** Run → PASS. Commit `feat(go): the bin`.

### Task 10: The budget connection

**Files:**
- Create: `internal/budget/{client,client_test}.go`, `internal/budget/fakebudget/fakebudget.go`, `internal/budgetimport/{links,import}.go`, `internal/api/budget.go`, `internal/api/{budget_links,budget_import}_test.go`
- Modify: `internal/api/things.go` (filters `budget_transaction`, `budget_asset`)

**Interfaces:**
- Produces:

```go
package budget
type Transport func(ctx context.Context, url string, headers map[string]string) (status int, body []byte, contentType string, err error)
type Client struct { Transport Transport; AnswerWithin, FileWithin time.Duration } // zero: 5 s, 60 s
var ErrUnavailable error
type Refused struct{ Status int } // an error
func (c *Client) Configured() bool
func (c *Client) PublicURL() string
func (c *Client) Transaction(ctx, token, id string) (Transaction, error)
func (c *Client) Asset(ctx, token, id string) (Asset, error)
func (c *Client) Attachment(ctx, token, id string) (body []byte, contentType string, err error)

package budgetimport
func Lookup(ctx, tx q.DBTX, v auth.Viewer, transaction, asset string) (visible []*store.Thing, hidden int, err error)
func IsLinked(t *store.Thing, transaction, asset string) bool
func LinkBack(ctx, c *budget.Client, v auth.Viewer, t *store.Thing, token string) (string, error)
func Preview(ctx, conn *sql.DB, c *budget.Client, v auth.Viewer, token, source, id string) (PreviewData, error)
func Create(ctx, conn *sql.DB, c *budget.Client, v auth.Viewer, token string, in Request, now func() db.Time) ([]*store.Thing, error)
type Request struct { Source, ID string; Things []NewThing }
type NewThing struct { things.Changes; ItemID *string }
```

  `Transaction`, `Asset`: the keys `budget_import.py` reads. Ids may come as number or text and are kept as text. `PreviewData` mirrors `schemas.BudgetPreview`.

- [ ] **Step 1: failing tests:** port `tests/test_budget_links.py` (22) and `tests/test_budget_import.py` (23), with `fakebudget` as the port of `tests/fake_budget.py`. Add, against an `httptest` server with `AnswerWithin: 100ms, FileWithin: 2s`:
  - `TestASlowFileStillArrives`: headers at once, the body over 400 ms → complete.
  - `TestABudgetThatDoesntAnswerIsUnavailable`: headers after 1 s → `ErrUnavailable` in under 500 ms.
  - `TestAnAnswerOver25MBIsUnavailable`.
  - `TestAFailedImportLeavesNoFiles`: the second thing's insert fails (a trigger in the test database raises) → no thing, no file, and an answer of 500 without details.
  - `TestAReceiptIsProcessedOnceForAllThings`: three things, one picture receipt → one `Prepare`, three files of equal content with different ids.
- [ ] **Step 2:** Implement. Redirects are not followed and count as unavailable, as do 5xx and unreadable JSON; other statuses are `Refused`. Ids are escaped as one path segment, with `""`, `.` and `..` refused as 404. The token is taken only after the outside check. `Create`: read purchase, receipts and prepare them; check every thing; write the files; insert all things and attachments in one transaction, checking again inside it; on any error remove the files written.
- [ ] **Step 3:** Run → PASS. `scripts/compare-api-types.sh --full` → empty diff (all 24 routes). Commit `feat(go): the budget connection`.

### Task 11: Proof against Python

**Files:**
- Create: `scripts/{test-parity,contract-check,measure-memory}.sh`, `scripts/contract_session.py`, `backend-go/parity-exceptions.txt`
- Modify: `e2e/playwright.config.ts`, `e2e/README.md`, `.github/workflows/pr-checks.yml`

**Interfaces:**
- Consumes: trial tools of the same names.

- [ ] **Step 1:** `test-parity.sh` without the family-hub part (those tests live there now). Exceptions allowed: `test_migration_matches_models` (no ORM models) and `test_budget_columns_keep_plan_one_rows` (Alembic history). Any other line needs a reason a reviewer accepts. Run → `parity ok: 174 Python tests`.
- [ ] **Step 2:** `contract_session.py`: the session covers all 24 routes as parent, child, other child and an outside visitor; things of all three visibilities; a gift with hidden price and receipt; JPEG, PNG, WebP, HEIC and PDF uploads; every refusal code in the routes; the bin with restoring; both kinds of budget import against `e2e/fake-budget.mjs`. Ids and times are normalised; pictures are compared by type and size ± 1 px; 422 by status and code. Run `scripts/contract-check.sh` → no differences.
- [ ] **Step 3:** The same script then swaps the folders: Python starts on Go's data and Go on Python's, and all lists, things and files are read again and compared with what their author answered. Run → no differences.
- [ ] **Step 4:** Browser tests: `E2E_BACKEND=go` and `E2E_GO_IMAGE` as in the trial's `playwright.config.ts`. CI runs them for both backends (matrix) and the parity check. Run both locally → all pass.
- [ ] **Step 5:** Commit `test(go): parity, contract check and browser tests against both backends`.

### Task 12: Image, update script and instructions

**Files:**
- Modify: `.github/workflows/ci-cd.yml`, `docker-compose.yml`, `scripts/nas-update.sh`, `README.md`, `README_DOCKER.md`

- [ ] **Step 1:** CI publishes `ghcr.io/frankandreas/family-inventory/backend-go` from `backend-go/` (a third entry of the matrix).
- [ ] **Step 2:** `docker-compose.yml`: Python stays the default; comments mark the two lines to swap (image, and healthcheck `[ "CMD", "inventory", "healthcheck" ]`); add `GOMEMLIMIT=64MiB`.
- [ ] **Step 3:** `nas-update.sh`: the backup uses `inventory backup -` when the container has that command, else Python, as the trial's script. Check both on local containers: `gzip -dc … | head -c 15` → `SQLite format 3`.
- [ ] **Step 4:** `README_DOCKER.md`, "Trying the Go backend": make the package public; copy `nas-update.sh` first; swap the two lines; `nas-update.sh --force`; how to go back. Note that the database must have been opened once by the current Python version (schema `0002`).
- [ ] **Step 5:** Switch the go.mod to `go/v0.1.0` if family-hub's PR is merged. If it isn't, say so in the PR and don't mark it ready. `docker compose config --quiet`, all Go tests, both browser runs → pass.
- [ ] **Step 6:** Commit `ci: publish the Go backend's image, update script for both backends`. Push, open the PR `feat: Go backend next to the Python one`.

---

# PR 3: family-survey on the shared module

### Task 13: The survey uses the module

Branch `refactor/shared-go-module` in `~/work/family-survey`, after the tag `go/v0.1.0` exists and Task 11 passes.

**Files:**
- Delete: `backend/internal/hub/`, the cgo part of `backend/internal/pictures/process.go`, the picture samples and tests that moved
- Modify: imports in `auth`, `people`, `apitest`, `api`, `cmd/survey/main.go`; `backend/go.mod`

**Interfaces:**
- Produces: `pictures.Process(ctx, data) (Processed, error)` keeps its signature in the survey: it checks `limits.MaxUploadBytes` (413 `picture_too_big`), calls the module with the survey's options, turns `ErrUnreadable` into 422 `picture_unreadable` and adds the SHA-256.

- [ ] **Step 1:** Save `scripts/go-dev.sh go run ./cmd/survey openapi` to the scratchpad. Change the code; every `hub.Client{}` in the app gets `DefaultAppKey: "survey"`.
- [ ] **Step 2:** `scripts/go-dev.sh go test ./...` → PASS with no test changed other than imports and the moved ones; the OpenAPI document is unchanged (`diff` → empty); the browser tests pass.
- [ ] **Step 3:** Commit and open the PR `refactor: hub client and picture handling from the shared Go module`.

---

# PR 4: family-inventory without Python (only when Andreas says so)

### Task 14: Go takes over

**Files:**
- Delete: `backend/`, `tests/`, `pytest.ini`, `pyproject.toml`, `scripts/{dev-backend,dump-schema,test-parity,contract-check,compare-api-types,measure-memory}.sh`, `scripts/contract_session.py`, `parity-exceptions.txt`
- Move: `backend-go/` → `backend/`
- Modify: CI, dependabot, `.githooks/pre-commit`, `scripts/{go-dev,api-types,nas-update}.sh`, `docker-compose.yml`, `e2e/`, READMEs, the spec (an "Outcome" note)

- [ ] **Step 1:** Follow family-survey commit `e669729`. CI publishes the Go image as `…/backend` and, until the NAS uses the plain name, also as `…/backend-go`. `frontend/openapi.json` is now written from `inventory openapi`.
- [ ] **Step 2:** `grep -rniE "python|uvicorn|alembic|pytest" --exclude-dir=node_modules --exclude-dir=docs .` → only what is still true: the hub in the browser tests, and the table name `alembic_version`.
- [ ] **Step 3:** All checks pass. Open the PR `refactor!: the Go backend replaces the Python one`.
- [ ] **Step 4:** After the NAS uses the plain name: a small PR drops the `-go` image from CI; Andreas deletes the package.
