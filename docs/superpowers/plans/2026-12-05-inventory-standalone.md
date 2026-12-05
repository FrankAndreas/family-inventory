# family-inventory — Plan 1: the inventory on its own

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A deployable household inventory at the family hub: things with owner, visibility, price, warranty,
notes, custom fields and attachments; search and a start page; disposal and a 30-day bin; outside access without
prices, receipts and budget links. No budget connection yet (Plan 2).

**Architecture:** FastAPI + SQLAlchemy + SQLite (Alembic) behind nginx with a React/Vite SPA, copied and trimmed from
meal-planer (the newest hub app with outside access). All "who sees what" rules live in one plain module,
`visibility.py`, used by every route that lists or serves something; routes stay thin (`*_api.py` = routes only).

**Tech Stack:** as meal-planer today: Python 3.14, FastAPI 0.165, SQLAlchemy 2.1, Alembic 1.20, Pillow 13 +
pillow-heif, family-hub-client (same commit as meals), pytest; React 19, Vite, TypeScript, Tailwind 4, i18next,
react-router 7; Playwright; Docker, nginx-unprivileged, GitHub Actions → GHCR.

**Spec:** `docs/superpowers/specs/2026-12-05-family-inventory-design.md`

Reference app (read, copy, adapt; never import from it): `MP` = `/home/andreas/work/meal-planer`.
Also `FB` = `/home/andreas/work/family-budget-dashboard` for attachments on disk (`backend/app/attachments.py`).

## Global Constraints

- App key `inventory`; change header `X-Requested-With: inventory`; hub login rules, error codes (`not_logged_in`,
  `no_access`, `hub_unavailable`, `csrf`) and outside detection (`Cf-Connecting-Ip`) exactly as MP `auth.py`.
- Roles from the hub: `PARENT`, `CHILD`. Removed people: `is_active` False, hidden.
- Backend errors carry a **code**: `detail` is a snake_case string or `{"code": ..., **params}`; the frontend
  translates `errors.<code>`.
- German default, English optional, per the person's hub language; Swiss spelling (ss), informal "du". Visible
  frontend text only from `src/locales/{de,en}.ts` (MP `check-texts`).
- Visibility values `ALL`, `PARENTS`, `ONLY_ME`. Attachment kinds `PHOTO`, `MANUAL`, `RECEIPT`, `WARRANTY`, `OTHER`;
  "receipts" = `RECEIPT` + `WARRANTY`.
- Money in whole cents (`price_cents: int | None`).
- Warranty default: purchase date + 24 months (prefilled in the form, editable). "Ends soon" = within 60 days.
  Bin: 30 days. Files: at most 25 MB; photos stored as upright JPEG ≤ 1600 px without metadata, thumbnails 320 px.
- Database `data/inventory.db`, files under `data/files/` and `data/thumbs/`, each named by its id only.
  `PORT` default **8089** (check it is free on the NAS before deploying). Images
  `ghcr.io/frankandreas/family-inventory/{backend,frontend}`, containers `inventory-backend`, `inventory-frontend`.
- The repo is public: only invented people, things and numbers in tests and docs.
- Work on branch `build`; `main` holds the docs until the user's review.

## Review Focus

1. **A hidden thing leaks** through search, the start page, a count, or an attachment/thumbnail URL fetched
   directly → absent from lists, 404 on files (never 403, which would confirm it exists). Tests in Tasks 3 and 4.
2. **Outside, a receipt is fetched by its URL**, also with "visible to all" on → 404, and the thing's JSON has no
   `price_cents` value. Tests in Tasks 2 and 4.
3. **A partial change by someone who can't see the price** (a child on a gift, anyone from outside) → the price,
   `price_entered_by` and receipts stay as they were. Test in Task 2.
4. **Notes with `javascript:` links or HTML** → shown as plain text; only `http(s)://` becomes a link
   (`rel="noopener noreferrer"`). Test in Task 6.
5. **A phone photo** (HEIC, rotated, 48 MP, a decompression bomb) or a 30 MB PDF → upright JPEG / 413
   `file_too_large` / 400 `file_unreadable`, never a 500. Test in Task 4.

---

## File Structure

```
backend/
  requirements.txt, Dockerfile, .dockerignore           # MP, minus ai/mail/bring packages
  app/
    config.py database.py database_setup.py errors.py http_errors.py timeutil.py   # MP, renamed DB file
    hub.py            # HubClient(default_app_key="inventory")
    hub_people.py     # MP; plus: a person going inactive turns their ONLY_ME things into PARENTS
    auth.py           # MP; CSRF_VALUE "inventory"; adds Viewer + get_viewer
    models.py         # User, Thing, ThingField, Attachment
    schemas.py        # pydantic in/out
    visibility.py     # every who-sees/who-changes rule; pure functions + one query filter
    things.py         # create/update/dispose/delete/restore rules on things
    things_api.py     # /things, /home
    search.py         # matching and the start page
    files.py          # storing, normalising, thumbnailing, purging files
    attachments_api.py
    bin.py            # the 30-day bin: listing, restoring, purging
    bin_api.py
    users_api.py      # /me, /users (people for the owner picker)
    main.py
    migrations/{env.py,script.py.mako,versions/0001_inventory.py}
tests/  conftest.py fake_hub.py helpers.py requirements.txt test_*.py
frontend/  MP skeleton; pages Home, Things, ThingView, ThingEdit, Bin, NoAccess
e2e/  MP setup, own hub on port 8131
docker-compose.yml .env.example .deploy.env.example README.md README_DOCKER.md
scripts/{nas-update.sh,deploy-nas.sh,dev-backend.sh,api-types.sh}  .github/{dependabot.yml,workflows/*}
pytest.ini pyproject.toml .gitignore .gitattributes .githooks/pre-commit LICENSE
```

---

### Task 1: Backend skeleton with hub login and people

**Files:**
- Create: everything in `backend/` listed above except `visibility/things/search/files/bin*/attachments_api/things_api`,
  `schemas.py` with the user schemas only; `models.User` only; migration `0001_inventory.py` with `users` only.
- Create: `pytest.ini`, `pyproject.toml`, `.gitignore`, `.gitattributes`, `.githooks/pre-commit`, `LICENSE` (MIT),
  `tests/{conftest.py,fake_hub.py,helpers.py,requirements.txt,test_health.py,test_migrations.py,test_hub_login.py,test_outside_login.py}`

**Interfaces:**
- Produces:
  - `models.UserRole` (`PARENT`, `CHILD`); `models.User` (`users`): `id` int pk autoincrement · `hub_id` int unique ·
    `name` · `name_key` unique · `role` · `language` String(2) nullable · `theme` · `is_active` bool default True;
    property `is_parent`.
  - `auth.Viewer` (frozen dataclass): `user: models.User`, `outside: bool`; properties `id`, `is_parent`.
  - `auth.get_viewer(request, response, db) -> Viewer` (FastAPI dependency; `outside` = `Cf-Connecting-Ip` present);
    `auth.get_current_user` kept as in MP.
  - `GET /api/me` → `{id, name, role, language, theme, outside}`; `GET /api/users` → active people
    `[{id, name, role}]` (any logged-in person; for the owner picker).
  - `GET /api/config` → `{hub_public_url, logout_url, default_language}` as MP.
  - `tests/helpers.py`: `ADMIN = "Admin"`, `bearer(token)`, `login(client, name=ADMIN) -> headers`,
    `add_person(name, role="CHILD") -> headers` (adds to the fake hub, logs in), `remove_from_hub(name)`,
    `outside(name=ADMIN, **extra) -> headers` (as MP `test_outside_login.outside`), `CSRF = {"X-Requested-With": "inventory"}`.

Copy MP's files and remove what this app doesn't have: settings row, mail addresses, AI, inbox, Bring, e-mail sync in
`hub_people._apply` (no `email` column), name-based linking of pre-hub rows (`at_switch`; there are none here).
`conftest.py`: MP's, without the seeded pre-hub Admin row and `settings_store`; the fake hub lists Admin as PARENT.

- [ ] **Step 1: Write the failing tests**

`test_health.py`, `test_migrations.py` (fresh DB upgrades to `database_setup.HEAD == "0001"`, idempotent, migration
columns == model columns, as MP). `test_hub_login.py`, adapted from MP's: no login → 401 `not_logged_in`; a person
the hub doesn't give `inventory` access → 403 `no_access`; hub down → 503 `hub_unavailable`; cookie + POST without
header → 403 `csrf`; `/api/me` of a child has `role == "CHILD"`; a person removed in the hub is absent from
`/api/users`. `test_outside_login.py`: MP's first four tests with `"inventory"` as header value, and:

```python
def test_me_says_outside(client):
    assert client.get("/api/me", headers=outside()).json()["outside"] is True
    assert client.get("/api/me", headers=login(client)).json()["outside"] is False
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `python3.14 -m venv venv && venv/bin/pip install -r backend/requirements.txt -r tests/requirements.txt && venv/bin/pytest`
Expected: FAIL (`ModuleNotFoundError: app`)

- [ ] **Step 3: Implement** by copying and trimming MP as described; `main.py` includes `users_api` only for now.

- [ ] **Step 4: Run tests to verify they pass**

Run: `venv/bin/pytest`
Expected: all pass

- [ ] **Step 5: Commit**

```bash
git add -A && git commit -m "feat: backend skeleton with hub login and people"
```

---

### Task 2: Things and the visibility rules

**Files:**
- Create: `backend/app/visibility.py`, `backend/app/things.py`, `backend/app/things_api.py`
- Modify: `backend/app/models.py`, `backend/app/schemas.py`, `backend/app/hub_people.py`, `backend/app/main.py`,
  migration `0001_inventory.py` (nothing deployed yet: edit it, don't add 0002)
- Test: `tests/test_visibility.py`, `tests/test_things.py`

**Interfaces:**
- Consumes: `auth.Viewer`, `auth.get_viewer`, `models.User`.
- Produces:
  - `models.Visibility` (`ALL`, `PARENTS`, `ONLY_ME`).
  - `models.Thing` (`things`): `id` str uuid pk · `name` str not null · `manufacturer`, `model`, `shop`, `location`,
    `notes` str nullable · `owner_id` FK users nullable (None = Household) · `visibility` · `purchase_date` date ·
    `price_cents` int · `price_entered_by` FK users · `price_public` bool default False · `warranty_until` date ·
    `disposed_on` date · `cover_id` str nullable (an attachment id) · `created_by` FK users · `created_at`,
    `updated_at`, `deleted_at` datetime. Relationship `fields` ordered by `position`.
  - `models.ThingField` (`thing_fields`): `id` int pk · `thing_id` FK cascade · `position` int · `label` str(60) ·
    `value` str(500).
  - `visibility.can_see(viewer, thing) -> bool`, `visibility.can_change(viewer, thing) -> bool`,
    `visibility.sees_price(viewer, thing) -> bool`,
    `visibility.visible_things(db, viewer, deleted=False) -> sqlalchemy.Select` (the one query every list starts from).
  - `things.create(db, viewer, data: schemas.ThingIn) -> Thing`, `things.update(db, viewer, thing, data: schemas.ThingPatch) -> Thing`,
    `things.get_visible(db, viewer, thing_id) -> Thing` (raises `NotFound("thing_not_found")` when absent *or* not visible).
  - `schemas.ThingOut`: all columns except `deleted_at`, plus `owner_name`, `fields: [{label, value}]`,
    `owner_removed: bool` (owner no longer in the hub: the page shows "(entfernt)"), `price_hidden: bool`; `price_cents`, `price_entered_by`, `price_public` are `None`/`False` when `price_hidden`.
    `schemas.thing_out(viewer, thing) -> ThingOut` builds it (the only place that decides what goes out).
  - Routes: `POST /api/things` (201), `GET /api/things/{id}`, `PATCH /api/things/{id}`.

Rules (from the spec, all in `visibility.py`):
- `can_see`: not deleted (bin is Task 5), and `ALL` → everyone; `PARENTS` → parents and the owner; `ONLY_ME` → owner only.
- `can_change`: `can_see` and (parent or owner is the viewer).
- `sees_price`: not `viewer.outside`, `can_see`, and (parent or `price_public` or `price_entered_by == viewer.id`).
- `visible_things` expresses `can_see` in SQL so lists, counts and search never load what the viewer can't see.

Rules on changes (in `things.py`, each a `Refused` code):
- a child creates only with `owner_id` = themselves (→ 403 `own_things_only`); only parents change `owner_id` (403 `parents_only`);
- `owner_id` None with `ONLY_ME` → 400 `household_not_private`;
- only parents set `price_public` (403 `parents_only`);
- setting `price_cents` records `price_entered_by = viewer.id`; setting it from outside → 403 `not_from_outside`;
- `PATCH` changes only the fields sent (`model_dump(exclude_unset=True)`); `fields`, when sent, replaces the list;
- someone who doesn't `sees_price` can't send `price_cents`/`price_public` (403 `parents_only`), and the price stays.

`hub_people._apply`: when a row goes from active to inactive, its `ONLY_ME` things become `PARENTS` (one-way).

- [ ] **Step 1: Write the failing tests**

`tests/test_visibility.py`: a table-driven test over viewers {parent A, parent B, child C (owner), child D, outside
parent A} × things {household ALL, household PARENTS, A's ONLY_ME, C's ALL, C's PARENTS, C's ONLY_ME}, asserting
`GET /api/things/{id}` is 200 or 404 per the rules above. Plus:

```python
def test_gift_price_hidden_from_the_child(client):
    a, c = login(client), add_person("Kim")
    kim_id = client.get("/api/me", headers=c).json()["id"]
    thing = create_thing(client, a, name="Lego Zug", owner_id=kim_id, visibility="ALL", price_cents=12990)
    seen = client.get(f"/api/things/{thing['id']}", headers=c).json()
    assert seen["price_hidden"] is True and seen["price_cents"] is None

def test_own_price_stays_visible_to_the_child(client):
    c = add_person("Kim")
    kim_id = client.get("/api/me", headers=c).json()["id"]
    thing = create_thing(client, c, name="Velo", owner_id=kim_id, visibility="ONLY_ME", price_cents=45000)
    assert client.get(f"/api/things/{thing['id']}", headers=c).json()["price_cents"] == 45000

def test_outside_never_gets_the_price(client):
    thing = create_thing(client, login(client), name="TV", visibility="ALL", price_cents=89900, price_public=True)
    assert client.get(f"/api/things/{thing['id']}", headers=outside()).json()["price_cents"] is None

def test_child_patch_keeps_the_hidden_price(client):
    ...  # parent creates the gift with price 12990; child PATCHes {"notes": "Anleitung im Schrank"} → 200;
         # parent then sees price_cents == 12990 and price_entered_by == parent's id

def test_removed_owner_only_me_becomes_parents(client):
    ...  # C's ONLY_ME thing; remove_from_hub("Kim"); parent A now gets 200 and visibility == "PARENTS"
```

`tests/test_things.py`: create with all fields and custom fields round-trips; PATCH replaces `fields`; each refusal
code above; a child can't create for someone else; household + `ONLY_ME` refused; outside PATCH with `price_cents`
→ 403 `not_from_outside`; outside PATCH without header → 403 `csrf`.

`create_thing(client, headers, **fields)` goes into `tests/helpers.py` (POST with `CSRF`, asserts 201, returns JSON).

- [ ] **Step 2: Run tests to verify they fail**

Run: `venv/bin/pytest tests/test_visibility.py tests/test_things.py -q`
Expected: FAIL (404 on `/api/things`)

- [ ] **Step 3: Implement** models, migration, `visibility.py`, `things.py`, `things_api.py`, `schemas.thing_out`, the
`hub_people` change.

- [ ] **Step 4: Run tests to verify they pass**

Run: `venv/bin/pytest -q`
Expected: all pass

- [ ] **Step 5: Commit**

```bash
git add -A && git commit -m "feat: things with owner, visibility and hidden prices"
```

---

### Task 3: Search, list and the start page

**Files:**
- Create: `backend/app/search.py`
- Modify: `backend/app/things_api.py`, `backend/app/schemas.py`
- Test: `tests/test_search.py`

**Interfaces:**
- Consumes: `visibility.visible_things`, `schemas.thing_out`.
- Produces:
  - `search.matches(thing, query: str) -> bool`: every word of the query (accent- and case-insensitive:
    NFKD, drop combining marks, `casefold`) occurs in name, manufacturer, model, location, notes or a field value.
  - `search.ending_soon(things, today) -> list[Thing]`: not disposed, `warranty_until` in `[today, today + 60 days]`, soonest first.
  - `GET /api/things?q=&owner=<id|household>&warranty=running&disposed=false|true|all` → `[ThingSummary]`, sorted by name
    (accent-insensitive). `ThingSummary`: `id, name, manufacturer, model, owner_id, owner_name, visibility,
    warranty_until, disposed_on, cover_id`.
  - `GET /api/home` → `{ending_soon: [ThingSummary], recent: [ThingSummary]}` (recent = last 6 created, not disposed).

Filtering happens in Python over `visible_things` (a family has hundreds of things, not millions) **(plan's call)**.

- [ ] **Step 1: Write the failing tests**

`test_search.py`: "kaffee" finds "Kaffeemaschine"; "kuhlschrank" and "KÜHLSCHRANK" both find "Kühlschrank"; a word found only in a custom field value ("SN-0042") matches; two words must both match;
`disposed=false` (default) hides disposed things; `owner=household`. Review Focus 1:

```python
def test_search_and_home_skip_hidden_things(client, today):
    a, b = login(client), add_person("Robin", "PARENT")
    robin_id = client.get("/api/me", headers=b).json()["id"]
    create_thing(client, b, name="Geheimkiste", owner_id=robin_id, visibility="ONLY_ME",
                 warranty_until=str(today + timedelta(days=10)))
    assert client.get("/api/things?q=geheim", headers=a).json() == []
    home = client.get("/api/home", headers=a).json()
    assert home == {"ending_soon": [], "recent": []}
```

`ending_soon`: day 0 and day 60 included, day 61 and yesterday excluded, disposed excluded. The `today` fixture as MP.

- [ ] **Step 2: Run to verify failure** — Run: `venv/bin/pytest tests/test_search.py -q` — Expected: FAIL
- [ ] **Step 3: Implement** `search.py` and the two routes.
- [ ] **Step 4: Run to verify pass** — Run: `venv/bin/pytest -q` — Expected: all pass
- [ ] **Step 5: Commit** — `git add -A && git commit -m "feat: search, list and start page"`

---

### Task 4: Attachments

**Files:**
- Create: `backend/app/files.py`, `backend/app/attachments_api.py`
- Modify: `backend/app/models.py`, `backend/app/schemas.py`, `backend/app/visibility.py`, migration `0001`, `main.py`
- Test: `tests/test_attachments.py`, `tests/files/` (tiny generated fixtures only: create images with Pillow in the test)

**Interfaces:**
- Consumes: `things.get_visible`, `visibility.can_change`.
- Produces:
  - `models.AttachmentKind` (`PHOTO`, `MANUAL`, `RECEIPT`, `WARRANTY`, `OTHER`); `models.Attachment` (`attachments`):
    `id` str uuid · `thing_id` FK cascade · `kind` · `filename` (shown only) · `content_type` · `size` ·
    `has_thumbnail` bool · `uploaded_by` FK users · `created_at` · `deleted_at`.
  - `visibility.sees_attachment(viewer, thing, attachment) -> bool`: `can_see(thing)`, not deleted, and for
    `RECEIPT`/`WARRANTY` additionally not outside and (parent or `price_public` or `uploaded_by == viewer.id`).
  - `files.store(upload_bytes: bytes, content_type: str, attachment_id: str) -> tuple[str, int, bool]`
    (stored content type, size, has thumbnail). Images (JPEG, PNG, WebP, HEIC) → upright JPEG ≤ 1600 px, no
    metadata, plus `thumbs/<id>.jpg` 320 px; PDFs stored as they are, no thumbnail; anything else →
    `Refused("file_unreadable")`. Decoding limited to 64 MP (MP `photos.MAX_PIXELS`). Runs in a worker thread.
  - `files.path(attachment_id) -> Path`, `files.thumb_path(attachment_id) -> Path`, `files.remove(attachment_id) -> None`.
  - Routes: `POST /api/things/{id}/attachments` (multipart `file`, form `kind`) → 201 `AttachmentOut`;
    `GET /api/attachments/{id}` (file, `Content-Disposition: inline` with the shown filename, `Cache-Control: private`);
    `GET /api/attachments/{id}/thumbnail`; `PATCH /api/attachments/{id}` `{kind}`.
    `ThingOut.attachments`: only those the viewer `sees_attachment`, plus `receipts_hidden: int` (how many were left out,
    so the page can say "1 Beleg nur für Eltern" — omitted from outside: always 0 there **(plan's call)**).
  - `PATCH /api/things/{id}` accepts `cover_id` (must be a visible `PHOTO` of that thing, else 400 `cover_not_a_photo`).

Rules: uploading needs `can_change`; `RECEIPT`/`WARRANTY` from outside → 403 `not_from_outside`; > 25 MB → 413
`file_too_large` (check while reading, don't read it all first); every refusal to *read* is 404 `attachment_not_found`.

- [ ] **Step 1: Write the failing tests**

Upload a JPEG with EXIF orientation 6 → stored upright (width/height swapped), no EXIF; PNG → JPEG; PDF kept,
`has_thumbnail` False; text file → 400 `file_unreadable`; 26 MB → 413; a 20000×20000 PNG header (decompression
bomb) → 400 `file_unreadable`. Visibility (Review Focus 1, 2):

```python
def test_receipt_url_from_outside_is_404_even_when_public(client):
    a = login(client)
    thing = create_thing(client, a, name="TV", visibility="ALL", price_public=True)
    receipt = upload(client, a, thing["id"], kind="RECEIPT", pdf=True)
    assert client.get(f"/api/attachments/{receipt['id']}", headers=outside()).status_code == 404
    assert client.get(f"/api/attachments/{receipt['id']}", headers=a).status_code == 200

def test_hidden_things_files_are_404(client):
    ...  # parent B's ONLY_ME thing with a photo: parent A gets 404 on file and thumbnail

def test_child_sees_own_receipt_not_gift_receipt(client):
    ...  # receipt uploaded by the parent on the child's ALL thing → child 404, receipts_hidden == 1;
         # receipt the child uploads on the same thing → child 200
```

`upload(client, headers, thing_id, kind, pdf=False) -> dict` goes into `helpers.py`.

- [ ] **Step 2: Run to verify failure** — `venv/bin/pytest tests/test_attachments.py -q` — FAIL
- [ ] **Step 3: Implement** `files.py` (adapt MP `photos.py`; storage under `config.data_dir()`), the routes, the model.
- [ ] **Step 4: Run to verify pass** — `venv/bin/pytest -q` — all pass
- [ ] **Step 5: Commit** — `git add -A && git commit -m "feat: attachments with hidden receipts"`

---

### Task 5: Disposal and the 30-day bin

**Files:**
- Create: `backend/app/bin.py`, `backend/app/bin_api.py`
- Modify: `backend/app/things.py`, `backend/app/things_api.py`, `backend/app/attachments_api.py`, `backend/app/main.py`
- Test: `tests/test_bin.py`

**Interfaces:**
- Consumes: `visibility.*`, `files.remove`.
- Produces:
  - `POST /api/things/{id}/dispose` `{disposed_on: date, remove_manuals_and_photos: bool}`: sets `disposed_on`;
    with the flag, the thing's `PHOTO` and `MANUAL` attachments go to the bin (receipts stay). Undo: `PATCH` with
    `disposed_on: null`.
  - `DELETE /api/things/{id}`, `DELETE /api/attachments/{id}` → set `deleted_at` (needs `can_change`; for an
    attachment also `sees_attachment`). A deleted thing hides its attachments with it.
  - `GET /api/bin` → `{things: [ThingSummary + deleted_at, purge_on], attachments: [AttachmentOut + thing_name, deleted_at, purge_on]}`:
    only what the viewer could change and see if it weren't deleted; nothing from outside for receipts.
  - `POST /api/bin/things/{id}/restore`, `POST /api/bin/attachments/{id}/restore` (an attachment of a deleted
    thing can't be restored alone: 409 `thing_in_bin`).
  - `bin.purge(db, now) -> int`: removes rows and files deleted more than 30 days ago. Runs at start (`main.start`)
    and at most once an hour, from `GET /api/home` **(plan's call: no scheduler on the NAS)**.

- [ ] **Step 1: Write the failing tests**

Deleted thing disappears from `/api/things`, `/api/home`, `GET /api/things/{id}` (404) and its files (404);
restore brings it back with its attachments; dispose with the flag moves photo + manual, keeps receipt; a child
deleting a household thing they can see → 403 `parents_only`; the bin lists only what the viewer could change
(a child doesn't see a parent's deleted thing there); purge at day 31 deletes row and file
(`files.path(id).exists()` False), at day 29 keeps both; purge of a thing removes its attachments' files.

- [ ] **Step 2: Run to verify failure** — `venv/bin/pytest tests/test_bin.py -q` — FAIL
- [ ] **Step 3: Implement**
- [ ] **Step 4: Run to verify pass** — `venv/bin/pytest -q` — all pass
- [ ] **Step 5: Commit** — `git add -A && git commit -m "feat: disposal and a 30-day bin"`

---

### Task 6: Frontend skeleton, start page and thing view

**Files:**
- Create: MP's frontend skeleton (`package.json`, Vite/TS/ESLint/Tailwind config, `index.html`, `nginx.conf`,
  `security-headers.conf`, `Dockerfile`, `scripts/check-texts.mjs`, `scripts/check-colors.mjs`,
  `src/{main.tsx,App.tsx,AuthContext.tsx,api.ts,hubAddress.ts,i18n.ts,i18next.d.ts,language.ts,index.css,ui.ts,useWide.ts}`,
  `src/components/{Layout.tsx,Modal.tsx,AuthImage.tsx}`, `src/pages/NoAccess.tsx`), with `X-Requested-With: inventory`.
- Create: `src/notes.ts` (+ `notes.test.ts`), `src/warranty.ts` (+ `warranty.test.ts`), `src/things.ts` (API calls),
  `src/pages/{Home.tsx,Things.tsx,ThingView.tsx}`, `src/locales/{de,en}.ts`, `scripts/api-types.sh` + `src/apiSchema.ts` as MP.

**Interfaces:**
- Consumes: Tasks 1–5 endpoints.
- Produces:
  - `notes.toParts(text: string) -> Array<{text: string} | {href: string}>`: only `https?://` URLs become links,
    trailing `.,;:)` not part of the URL; everything else plain text (rendered as React text, never HTML).
  - `warranty.daysLeft(until: string, today: Date) -> number`, `warranty.status(until: string | null, today: Date) -> "none" | "running" | "soon" | "ended"` (soon = ≤ 60 days).
  - Routes: `/` Home (search box, "Garantie läuft bald ab", "Zuletzt erfasst", **+**), `/sachen` list with filters,
    `/sachen/:id` view (cover photo, facts, fields, notes with links, attachments grouped by kind with thumbnails via
    `AuthImage`, "1 Beleg nur für Eltern" when `receipts_hidden`, price only when present).

- [ ] **Step 1: Write the failing tests**

```ts
// notes.test.ts
expect(toParts('Filter XY-12, https://www.galaxus.ch/de/s1/product/123.')).toEqual([
  { text: 'Filter XY-12, ' }, { href: 'https://www.galaxus.ch/de/s1/product/123' }, { text: '.' }]);
expect(toParts('javascript:alert(1) <b>x</b>')).toEqual([{ text: 'javascript:alert(1) <b>x</b>' }]);
// warranty.test.ts
expect(status('2026-12-05', new Date('2026-12-05'))).toBe('soon');
expect(status('2027-02-04', new Date('2026-12-05'))).toBe('running');   // 61 days
expect(status('2026-12-04', new Date('2026-12-05'))).toBe('ended');
expect(status(null, new Date('2026-12-05'))).toBe('none');
```

- [ ] **Step 2: Run to verify failure** — `cd frontend && npm ci && npx vitest run` — FAIL
- [ ] **Step 3: Implement** the skeleton and the three pages; links `target="_blank" rel="noopener noreferrer"`.
- [ ] **Step 4: Verify** — `npx vitest run && npm run lint && npm run build` — all pass
- [ ] **Step 5: Commit** — `git add -A && git commit -m "feat: frontend skeleton, start page and thing view"`

---

### Task 7: Edit form, attachments, disposal and bin in the frontend

**Files:**
- Create: `src/pages/{ThingEdit.tsx,Bin.tsx}`, `src/components/{FieldsEditor.tsx,AttachmentUpload.tsx,DisposeDialog.tsx,VisibilityPicker.tsx}`,
  `src/thingForm.ts` (+ `thingForm.test.ts`)
- Modify: `src/App.tsx`, `src/locales/{de,en}.ts`, `src/things.ts`

**Interfaces:**
- Consumes: `GET /api/me` (`role`, `outside`), `GET /api/users`, Tasks 2–5 endpoints.
- Produces:
  - `thingForm.toPatch(original: ThingOut, form: ThingForm) -> ThingPatch`: only changed fields; never
    `price_cents`/`price_public` when `original.price_hidden` (Review Focus 3 on the client too).
  - `thingForm.defaultWarranty(purchaseDate: string) -> string` (+24 months; 31.01. → 28./29.02.).
  - `thingForm.visibilityChoices(owner: number | null) -> Visibility[]` (no `ONLY_ME` for Household).
  - Form rules shown, not only enforced: owner picker parents only; a child's owner is fixed to themselves;
    "Preis und Belege für alle sichtbar" parents only; price field and receipt kinds hidden from outside (with a
    line saying they're only available at home); upload accepts `image/*,application/pdf`, camera on phones
    (`capture` not forced).
  - Routes: `/neu`, `/sachen/:id/bearbeiten`, `/papierkorb`; dispose dialog on the view (date default today,
    checkbox "Anleitungen und Fotos löschen"); delete asks once and says "30 Tage im Papierkorb".

- [ ] **Step 1: Write the failing tests** (`thingForm.test.ts`): `toPatch` sends only `notes` when only notes changed;
  omits price when `price_hidden`; `defaultWarranty('2026-01-31') === '2028-01-31'`, `defaultWarranty('2024-02-29') === '2026-02-28'`;
  `visibilityChoices(null)` lacks `ONLY_ME`.
- [ ] **Step 2: Run to verify failure** — `npx vitest run` — FAIL
- [ ] **Step 3: Implement**
- [ ] **Step 4: Verify** — `npx vitest run && npm run lint && npm run build` — all pass
- [ ] **Step 5: Commit** — `git add -A && git commit -m "feat: edit, attachments, disposal and bin pages"`

---

### Task 8: Browser tests, Docker, CI and NAS deployment

**Files:**
- Create: `e2e/` from MP (`playwright.config.ts` with its own hub on **8131**, backend/frontend on free ports,
  `tests/helpers.ts`), `e2e/tests/{things.spec.ts,visibility.spec.ts,phone.spec.ts,axe.spec.ts}`
- Create: `docker-compose.yml`, `.env.example`, `.deploy.env.example`, `README.md`, `README_DOCKER.md`,
  `scripts/{nas-update.sh,deploy-nas.sh,dev-backend.sh}`, `.github/dependabot.yml` (with cooldown + auto-merge as the
  other repos), `.github/workflows/{pr-checks.yml,pull-request.yml,pr-title.yml,ci-cd.yml}` — all adapted from MP.

**Interfaces:**
- Consumes: everything above.
- Produces: images, compose with `PORT` default 8089, `HUB_URL`, `HUB_PUBLIC_URL`, `HUB_APP_KEY=inventory`, `PUID`/`PGID`, a `data` volume.

- [ ] **Step 1: Write the e2e tests**
  - `things.spec.ts`: parent adds "Kaffeemaschine" with price, warranty prefilled +24 months, a custom field
    "Seriennummer", a photo and a PDF manual; finds it by searching "kaffee"; disposes it with "delete manuals and
    photos"; restores the manual from the bin.
  - `visibility.spec.ts`: a child sees the gift without price and receipt and with "1 Beleg nur für Eltern",
    adds a manual, sets their own thing to "Nur ich"; the parent no longer finds it.
  - `phone.spec.ts`: start page and add form on Pixel 7, no horizontal scrolling.
  - `axe.spec.ts`: no serious violations on Home, view, edit.
- [ ] **Step 2: Run** — `cd e2e && npm ci && npx playwright test` — Expected: all pass (fix what fails in the owning code)
- [ ] **Step 3: Docker and CI** — `docker compose build` and `docker compose config` succeed; workflow files copied
  from MP with app names, images and the hub port replaced (`grep -ri meal .github docker-compose.yml` finds nothing); README_DOCKER explains the hub tile (app key `inventory`), the
  Cloudflare route for outside access and the backup of `data/`.
- [ ] **Step 4: Full check** — `venv/bin/pytest -q && (cd frontend && npm run lint && npx vitest run && npm run build)` — all pass
- [ ] **Step 5: Commit** — `git add -A && git commit -m "ci: browser tests, Docker images and NAS deployment"`

Deploying needs the user: the GitHub repo (public, created by the user), the hub tile with key `inventory`, the
DSM proxy for `inventar.local.<domain>`, the Cloudflare route. Report these as next steps, don't do them.

---

## Next plan

**Plan 2 — Budget connection** (both repos): budget read endpoints for a booking and an investment (with the item
lines' hub ids and the purchase booking of an investment), `GET /api/budget-links`, the inventory's
"New from booking/investment" page that pulls and copies the receipt, the budget's "Ins Inventar" /
"Im Inventar ansehen (n)" button and the "Buchung im Budget" link. Written after Plan 1 is merged.
