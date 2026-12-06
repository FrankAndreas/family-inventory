# Budget connection Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A booking or investment in the budget becomes one or more things in the inventory, with a copy of its receipt, and the two apps link to each other.

**Architecture:** Approach B of the spec: the inventory pulls. The budget gets two read endpoints, one endpoint that asks the inventory for links, a button and deep links. The inventory's backend reads the budget over the home network with the person's own hub login (`Authorization: Bearer <token>`), so the budget's rules decide what may be read. Both sides talk through a small urllib client with a swappable `transport`, like `family_hub_client`, so tests use a fake instead of the other app.

**Tech Stack:** FastAPI, SQLAlchemy, Alembic, SQLite, React + TypeScript (Vite), Playwright; urllib (no new HTTP library).

**Spec:** `docs/superpowers/specs/2026-12-05-family-inventory-design.md`, section "The budget connection (approach B)", plus "Who sees what" and "Who may change what". Plan 1 (`2026-12-05-inventory-standalone.md`) is merged.

**Two repos:**
- `/home/andreas/work/family-budget-dashboard` (tasks B1–B3), branch `feat/inventory-button`, its own PR.
- `/home/andreas/work/family-inventory` (tasks I1–I4), branch `feat/budget-connection`, its own PR.
- Order: B1, I1, I2, I3, I4, B2, B3. B1 fixes the budget's answer that I1–I4 read. B2 needs I1's `/api/budget-links`.

## Global Constraints

- The budget is home-only: its auth refuses anything with `Cf-Connecting-Ip`. The inventory never calls the budget for a request from outside. Those endpoints answer 403 `not_from_outside`, the code Plan 1 uses for prices outside.
- Outside, the inventory never shows prices, receipts or budget links (spec). `ThingOut.budget_linked` is `false` from outside.
- Login between the apps: forward the request's hub token (cookie `hub_session` or `Authorization: Bearer`, via `auth.request_token`) as `Authorization: Bearer <token>`. Bearer needs no CSRF header in either app. Never log the token.
- Settings, all optional; empty means the connection is off and no button or link is shown:
  - inventory: `BUDGET_URL` (LAN, backend to backend, like `HUB_URL`) and `BUDGET_PUBLIC_URL` (the browser's address of the budget);
  - budget: `INVENTORY_URL` and `INVENTORY_PUBLIC_URL`.
- Timeout for calls between the apps: `TIMEOUT_SECONDS = 5`.
- Money between the apps is integer cents. Budget amounts are floats in francs: `round(abs(x) * 100)` for a booking, `round(x * 100)` for an item (it keeps its sign; negative is a discount or deposit).
- People between the apps are named by **hub id**, never by an app's own user id.
- Copied receipts: only `image/*` and `application/pdf`. Other attachment types (e-mails `message/rfc822`) are listed as "not copied", not refused. They are stored as kind `RECEIPT` through `attachments.add`, `uploaded_by` = the viewer.
- Visibility default when taken from the budget: `ALL` for Household things (owner None), `PARENTS` otherwise (spec, my call).
- Warranty default: purchase date + 24 months (`warranty.ts` `defaultWarranty`, from Plan 1).
- The repos are public: invented test data only, never real bookings, receipts or serial numbers.
- Budget architecture: `*_api.py` holds routes only, rules live in plain modules (`tests/test_architecture.py` checks this).
- Texts in German and English in both apps' locales. The budget's `npm run check-texts` and `check-colors` must pass.

## Review Focus

1. **A receipt with discount or deposit lines** (negative amount): those lines can't be picked as things. A booking whose lines are all negative offers one thing for the whole booking. *Test in I2 and I3.*
2. **Taking the same booking over a second time:** the "new from booking" page lists the things already linked (and how many are hidden) above the form, so a duplicate is never made by accident. It stays possible on purpose. *Test in I2 and I4.*
3. **A line's person who isn't in the inventory** (a dependent child without inventory access, a removed person, no person): no owner is suggested. The form falls back to Household for parents and to the child themself for a child. It never errors. *Test in I2.*
4. **The budget is down, not configured, or refuses** (not allowed, deleted booking): the page says so, nothing is created, and no half-made things or orphaned files are left. In the budget, an inventory that doesn't answer makes the button say "Inventar" and open the "new" page. *Test in I2 and B2.*
5. **A child with Jugendlohn takes over their own booking:** the owner is fixed to the child, and they see the price and receipt afterwards (`price_entered_by` and `uploaded_by` are the child). A child naming another owner gets 403 `own_things_only`, and nothing is created. *Test in I2.*

---

### Task B1: Budget read endpoints for the inventory

Repo: family-budget-dashboard, branch `feat/inventory-button` from `main`.

**Files:**
- Create: `backend/app/inventory_view.py` (rules: what the inventory may read)
- Create: `backend/app/inventory_api.py` (routes only); register in `backend/app/main.py` with prefix `/api/v1`
- Modify: `backend/app/transactions_api.py` (single booking read, for the deep link in B3)
- Modify: `backend/app/schemas.py`
- Test: `tests/test_inventory_view.py`

**Interfaces:**
- Produces (I1–I4 rely on these exact shapes):
  - `GET /api/v1/inventory/transactions/{id}` → `InventoryTransaction`:
    `{id: str, date: "YYYY-MM-DD" (local date of the booking), text: str (description, or "" if None), amount_cents: int, account_owner_hub_id: int|null, member_hub_id: int|null, asset_id: str|null (set only when asset_purchase), items: [{id, name, amount_cents, person_hub_id: int|null}], attachments: [{id, filename, content_type}]}`.
    Not found or not readable: 404 `transaction_not_found` (the existing code). Use `attachments.can_access(db, user, t, write=False)`.
  - `GET /api/v1/inventory/assets/{id}` → `InventoryAsset`:
    `{id, name, price_cents: int|null, purchase_date: "YYYY-MM-DD"|null, owner_hub_id: int|null, common: bool (split_id set), purchase_transaction_id: str|null}`.
    Parents only (`auth.require_parent`), `assets.get_asset`, so 404 `investment_not_found`.
  - `GET /api/v1/transactions/{id}` → `schemas.Transaction` (annotated like the list), same access check, 404 `transaction_not_found`.
- In `inventory_view.py`: `transaction_view(db, user, transaction_id) -> dict` and `asset_view(db, user, asset_id) -> dict`; `hub_id_of(db, user_id: str|None) -> int|None`.

- [ ] **Step 1: Write failing tests** in `tests/test_inventory_view.py` with the helpers in `tests/helpers.py`:
  - `test_booking_with_items_for_inventory`: a receipt with lines "Velo" 899.00 (person = a Jugendlohn child) and "Rabatt" -50.00 → `amount_cents == 84900`, `items[0] == {"id": ..., "name": "Velo", "amount_cents": 89900, "person_hub_id": <child hub id>}`, `items[1]["amount_cents"] == -5000`.
  - `test_attachments_listed_with_type`: an uploaded PDF appears as `{id, filename, content_type: "application/pdf"}`.
  - `test_other_parents_private_booking_is_404`: parent B, without a share, gets 404 `transaction_not_found` for parent A's booking.
  - `test_jugendlohn_child_reads_own_booking` → 200. `test_dependent_child_refused` → 403 `read_only_child`.
  - `test_purchase_booking_names_its_asset`: a booking marked as an asset purchase → `asset_id` set; a follow-up cost → `asset_id is None`.
  - `test_asset_for_inventory`: a common asset → `common is True`, `owner_hub_id is None`, `purchase_transaction_id` = its purchase booking. A child gets 403. Another parent's private asset gets 404.
  - `test_single_transaction_read`: `GET /api/v1/transactions/{id}` returns the booking with `items` and `attachments`. Another parent's private booking gets 404.
  - `test_outside_refused`: with header `Cf-Connecting-Ip` → 401 (existing auth).
- [ ] **Step 2:** Run `pytest tests/test_inventory_view.py -v`. Expected: FAIL (404 routes).
- [ ] **Step 3:** Implement the schemas, `inventory_view.py`, `inventory_api.py` and the single read in `transactions_api.py`.
- [ ] **Step 4:** Run `pytest tests/test_inventory_view.py tests/test_architecture.py -v`, then the whole `pytest -n auto`. Expected: PASS.
- [ ] **Step 5:** Commit `feat: read endpoints for the inventory`.

---

### Task I1: Budget ids on things, the budget client, link lookup

Repo: family-inventory, branch `feat/budget-connection` from `main`.

**Files:**
- Create: `backend/app/budget.py` (client), `backend/app/migrations/versions/0002_budget_links.py`, `tests/fake_budget.py`
- Modify: `backend/app/models.py`, `backend/app/schemas.py`, `backend/app/things_api.py`, `backend/app/things.py` if needed
- Create: `backend/app/budget_api.py` (routes; rules in `backend/app/budget_links.py`)
- Test: `tests/test_budget_links.py`, `tests/test_migrations.py` (extend)

**Interfaces:**
- Model `Thing`: `budget_transaction_id = Column(String(36), index=True)`, `budget_item_id = Column(String(36))` (a hint only: the budget recreates lines when edited), `budget_asset_id = Column(String(36), index=True)`. These are not in `ThingPatch`: only I2 sets them.
- `budget.py`:
  - `class BudgetUnavailable(Exception)`, `class BudgetRefused(Exception)` with `.status: int`.
  - `class BudgetClient` with attribute `transport: Callable[[str, dict[str, str]], tuple[int, bytes, str]]` (url, headers → status, body, content type; the default uses `urllib.request.urlopen`, timeout `TIMEOUT_SECONDS`). Methods:
    - `configured() -> bool` (BUDGET_URL set);
    - `public_url() -> str` (BUDGET_PUBLIC_URL, trailing `/` stripped);
    - `transaction(token, id) -> dict`, `asset(token, id) -> dict` (the B1 shapes);
    - `attachment(token, id) -> tuple[bytes, str]` (body and content type; `GET {BUDGET_URL}/api/v1/attachments/{id}`).
  - Status 404/403 → `BudgetRefused(status)`. Connection errors, timeouts and 5xx → `BudgetUnavailable`.
  - `client = BudgetClient()`. Settings are read per call (`config.env`).
- `tests/fake_budget.py`: `FakeBudget` callable as a transport. It holds `transactions: dict[id, dict]`, `assets`, `files: dict[id, (bytes, type)]` and `allowed_tokens: dict[id, set[token]]`, and records `calls`. Installed by an autouse fixture in `conftest.py` (`monkeypatch.setattr(budget.client, "transport", fake)`), with `BUDGET_URL=http://budget.test` and `BUDGET_PUBLIC_URL=http://budget.local.test` set via monkeypatch.
- `GET /api/budget-links?transaction=<id>&asset=<id>` (at least one): `{visible: [{id, name}], hidden: int}`. It matches things with `budget_transaction_id == transaction OR budget_asset_id == asset`. Things in the bin don't count at all. Disposed things count. `visible` uses `visibility.can_see`; the rest go into `hidden`. From outside: 403 `not_from_outside`. Neither parameter: 422.
- `GET /api/things?budget_transaction=<id>` / `?budget_asset=<id>`: the existing list, filtered the same OR way (I3's "Im Inventar ansehen" target).
- `ThingOut.budget_linked: bool`: any budget id is set and the viewer is not outside.

- [ ] **Step 1: Write failing tests** `tests/test_budget_links.py`:
  - `test_links_count_visible_and_hidden`: things A (ALL) and B (ONLY_ME of child Lena) linked to transaction `t1`. Admin → `visible == [{"id": A.id, "name": ...}]`, `hidden == 1`.
  - `test_asset_and_purchase_booking_are_one`: a thing with `budget_transaction_id="t1"`, `budget_asset_id="a1"`. Asking `?asset=a1` finds it. Asking `?transaction=t1&asset=a1` finds it once.
  - `test_binned_things_not_counted`.
  - `test_links_refused_outside` → 403 `not_from_outside`.
  - `test_list_filtered_by_booking`.
  - `test_budget_linked_flag`: true at home, false outside.
  - `test_client_maps_errors`: transport returns 404 → `BudgetRefused(404)`; raises `URLError` → `BudgetUnavailable`; returns 502 → `BudgetUnavailable`; the request carries `Authorization: Bearer tok-Admin`.
  - Migration test: upgrade head on a Plan 1 database keeps its rows and adds the three columns.
- [ ] **Step 2:** Run `pytest tests/test_budget_links.py -v`. Expected: FAIL.
- [ ] **Step 3:** Implement the migration, model, client, fake, routes and filter.
- [ ] **Step 4:** Run `pytest`. Expected: all PASS (Plan 1's 156 plus the new ones). Run `npm run gen:api` (or the repo's OpenAPI step that `apiSchema.ts --check` uses) so the frontend's types match.
- [ ] **Step 5:** Commit `feat: things remember their booking; links lookup for the budget`.

---

### Task I2: New things from a booking or investment, with receipts copied

Repo: family-inventory.

**Files:**
- Create: `backend/app/budget_import.py` (rules)
- Modify: `backend/app/budget_api.py` (routes), `backend/app/things.py` (split the checks out of `create`), `backend/app/schemas.py`
- Test: `tests/test_budget_import.py`

**Interfaces:**
- Consumes: B1 shapes, I1 `budget.client`, `things.create`, `attachments.add`.
- `things.check_new(db, viewer, data: ThingIn) -> None`: the checks `create` runs today. `create` calls it, so all things can be checked before any is made.
- `GET /api/budget/transactions/{id}` and `GET /api/budget/assets/{id}` → `BudgetPreview`:
  ```
  {source: "transaction"|"asset", id, transaction_id: str|null, asset_id: str|null,
   date: "YYYY-MM-DD"|null, text: str, amount_cents: int|null,
   suggested_owner_id: int|null,          # inventory user id
   items: [{id, name, amount_cents, suggested_owner_id: int|null, pickable: bool}],   # pickable: amount_cents > 0
   receipts: [{id, filename, content_type, copied: bool}],   # copied false: not an image or PDF
   links: {visible: [{id, name}], hidden: int}}
  ```
  - For an asset: `name` → `text`, `price_cents` → `amount_cents`, no items. Its receipts and the `transaction_id` come from `purchase_transaction_id`, when there is one (a second budget call).
  - For a purchase booking: `asset_id` comes from the budget's answer.
  - `links` uses both ids (I1's rules).
  - Suggestions map a hub id to the active inventory user with that `hub_id`. For a line: `person_hub_id`. For the whole booking: `member_hub_id`, else none. For an asset: `owner_hub_id`; `common` → None (Household). Unknown, removed or none → None.
- `POST /api/budget/things` with body `BudgetThingsIn`:
  ```
  {source: "transaction"|"asset", id: str,
   things: [ThingIn & {budget_item_id: str|null}]  (1..20)}
  ```
  - Order: the backend reads the budget again with the viewer's token (never trusts the page). Then it fetches every copyable receipt. Then `check_new` for every thing. Then it creates them all and copies every receipt to every thing (kind `RECEIPT`, the budget's filename).
  - It sets `budget_transaction_id` and `budget_asset_id` from the budget's answer, and `budget_item_id` only if that id is a line of the booking (otherwise it is ignored).
  - Answer: 201 `{things: [ThingOut]}`.
  - If anything fails after creating started, it deletes what it made, rows and files (`files.remove`). No half-made purchase.
- Errors:
  - from outside: 403 `not_from_outside`;
  - `BUDGET_URL` empty: 404 `budget_not_configured`;
  - `BudgetRefused`: 404 `budget_not_found`;
  - `BudgetUnavailable`: 503 `budget_unavailable`;
  - Plan 1's rules (`own_things_only` and others) as they are.

- [ ] **Step 1: Write failing tests** `tests/test_budget_import.py` (FakeBudget from I1):
  - `test_preview_booking`: lines Velo 89900 (person = Lena, who is in the inventory) and Rabatt -5000. Expect: `items[0].suggested_owner_id == Lena.id`, `items[0].pickable is True`, `items[1].pickable is False`, `receipts[0].copied is True` for a PDF and `False` for `message/rfc822`.
  - `test_preview_unknown_person_no_suggestion`: the line's hub id is not in the inventory, or the person was removed → `suggested_owner_id is None`.
  - `test_preview_asset_reads_purchase_booking`: the asset has a purchase booking with a PDF → `transaction_id` set, receipts from that booking, `amount_cents` = price. A `common` asset → `suggested_owner_id is None`.
  - `test_preview_shows_existing_links`: after one import, the preview of the same booking has `links.visible` with that thing.
  - `test_create_two_things_from_lines_copies_receipt_to_each`: two things, each with one `RECEIPT` attachment holding the same bytes, `uploaded_by == viewer`, `price_entered_by == viewer`, `budget_transaction_id == "t1"`, `budget_item_id` set.
  - `test_stale_item_id_ignored`: `budget_item_id` not among the lines → the thing is made with `budget_item_id is None`.
  - `test_child_with_jugendlohn_own_booking`: Lena, owner Lena → 201, and Lena sees `price_cents` and the receipt. Owner = Admin → 403 `own_things_only` and no thing exists.
  - `test_refused_by_budget`: the budget answers 404 → 404 `budget_not_found`, no things.
  - `test_budget_down_nothing_left`: the receipt fetch raises `BudgetUnavailable` → 503 `budget_unavailable`, `things` table empty, files folder empty.
  - `test_outside_refused` → 403 `not_from_outside` for preview and create.
  - `test_not_configured`: `BUDGET_URL` empty → 404 `budget_not_configured`.
  - `test_token_forwarded`: FakeBudget saw `Authorization: Bearer tok-Lena` on every call of Lena's import.
- [ ] **Step 2:** Run `pytest tests/test_budget_import.py -v`. Expected: FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** Run `pytest`. Expected: all PASS. Regenerate the OpenAPI types.
- [ ] **Step 5:** Commit `feat: new things from a budget booking or investment`.

---

### Task I3: Inventory pages: new from budget, the filtered list, the link back

Repo: family-inventory.

**Files:**
- Create: `frontend/src/pages/NewFromBudget.tsx`, `frontend/src/budgetImport.ts` (pure helpers), `frontend/src/budgetImport.test.ts`
- Modify:
  - `frontend/src/App.tsx`: `/neu` shows `NewFromBudget` when `budget_transaction` or `budget_asset` is in the query, otherwise `ThingEdit`;
  - `frontend/src/pages/Things.tsx`: reads `budget_transaction` and `budget_asset` from the query and shows a "Aus der Buchung" heading with a link to clear it;
  - `frontend/src/pages/ThingView.tsx`;
  - `frontend/src/api.ts`, `frontend/src/locales/{de,en}.json`.

**Interfaces:**
- Consumes: I1 and I2 endpoints. `GET /api/things/{id}/budget-link` is added here in the backend: `budget_api.py` + `budget_links.py`, with a test in `tests/test_budget_links.py`.
  - Answer: `{url}`, where the url is `f"{BUDGET_PUBLIC_URL}/?booking={budget_transaction_id}"`, or `?asset={budget_asset_id}` when there is no booking id.
  - Only parents, at home, on a thing with a budget id, and only after the budget confirms with the viewer's token (`client.transaction` or `client.asset`).
  - Otherwise 404 `budget_not_found`; from outside 403 `not_from_outside`; budget down 503 `budget_unavailable`.
- `budgetImport.ts`:
  - `pickableLines(preview) -> Item[]`;
  - `draftFor(preview, item|null, me) -> ThingDraft`:
    - name: the line name, else `preview.text`;
    - price: the line's `amount_cents`, else `preview.amount_cents`;
    - date: `preview.date`;
    - shop: `preview.text` only when built from a line, so a booking text isn't also the name;
    - owner: the suggestion, else `null` (Household) for a parent, `me.id` for a child, and always `me.id` for a child;
    - visibility: `ALL` if the owner is null, else `PARENTS`;
    - warranty: `defaultWarranty(date)`.
  - `toImportBody(preview, drafts) -> BudgetThingsIn`.

- [ ] **Step 1: Write failing tests**
  - `budgetImport.test.ts`:
    - negative lines aren't pickable;
    - a booking without pickable lines gives one draft from the booking;
    - a child's draft is always owned by the child;
    - the visibility default is ALL only for Household;
    - the warranty is the date + 24 months, clamped (e.g. 2024-02-29 → 2026-02-28);
    - `toImportBody` sends `budget_item_id` per line.
  - pytest:
    - `test_budget_link_for_parent_at_home`;
    - `test_budget_link_child_404`;
    - `test_budget_link_outside_403`;
    - `test_budget_link_when_budget_refuses_404`.
- [ ] **Step 2:** Run `npx vitest run src/budgetImport.test.ts` and `pytest tests/test_budget_links.py -v`. Expected: FAIL.
- [ ] **Step 3: Implement the page.**
  - Above the form: "Schon im Inventar" with links to the visible things and "+ n nicht sichtbar", when the preview has links.
  - With pickable lines: a checkbox list of them, none ticked. Without pickable lines: one form from the booking.
  - A compact form per picked line: name, owner (parents only), visibility, price, warranty. Shared for all: date and shop.
  - Below: the receipts, the ones not copied marked "nicht übernommen".
  - Save → POST. One thing: open it. Several: go to the list filtered to that booking.
  - Outside (`me.outside`): only a notice that this needs the home network, and no call to the budget.
  - Errors use the codes above with the locales.
- [ ] **Step 4: ThingView.** When `thing.budget_linked && me.role === 'PARENT' && !me.outside`, fetch `/api/things/{id}/budget-link` and show "Buchung im Budget ↗" (opens in a new tab). On 404 or 503, show nothing.
- [ ] **Step 5:** Run `npm run lint`, `npm run build`, `npx vitest run` and `pytest`. Expected: PASS.
- [ ] **Step 6:** Commit `feat: take things over from the budget, link back`.

---

### Task I4: Browser test with a stand-in budget; settings and docs

Repo: family-inventory.

**Files:**
- Create: `e2e/fake-budget.mjs` (node `http` server on port 8141. It answers B1's two read endpoints and `GET /api/v1/attachments/{id}` from fixed invented data: booking `t-velo` with lines "Kinder-Velo" 34900 for the child of the test and "Rabatt" -2000, and a small PDF. Any `Bearer` token is accepted; the budget's own rules are tested in B1.)
- Create: `e2e/tests/budget.spec.ts`
- Modify: `e2e/playwright.config.ts` (a webServer for the fake, and `BUDGET_URL=http://localhost:8141` and `BUDGET_PUBLIC_URL=http://localhost:8141` for the backend), `docker-compose.yml` (`BUDGET_URL`, `BUDGET_PUBLIC_URL`), `.env.example`, `README_DOCKER.md` (a section "Verbindung zum Budget"), `README.md`.

- [ ] **Step 1: Write the browser test** `budget.spec.ts`:
  - `take a booking line over as a thing`: open `/neu?budget_transaction=t-velo`. "Rabatt" has no checkbox. Tick "Kinder-Velo", save. The thing's page shows the price and a receipt (as the parent). Open the same URL again: "Schon im Inventar: Kinder-Velo" is shown.
  - `budget link from the thing`: the parent sees "Buchung im Budget", and its href is `http://localhost:8141/?booking=t-velo`.
- [ ] **Step 2:** Run `cd e2e && npx playwright test tests/budget.spec.ts`. Expected: PASS. Then the whole suite: PASS.
- [ ] **Step 3:** Commit `test: taking a booking over, end to end; budget settings`. Push, open the PR, and wait for CI green.

---

### Task B2: Budget asks the inventory for links

Repo: family-budget-dashboard, branch `feat/inventory-button`.

**Files:**
- Create: `backend/app/inventory_client.py` (urllib client, swappable `transport`, like I1's `budget.py`), `tests/fake_inventory.py`
- Modify: `backend/app/inventory_view.py` (`links(db, user, token, transaction_id|None, asset_id|None) -> dict`), `backend/app/inventory_api.py`, `docker-compose.yml`, `.env.example`, `README_DOCKER.md` (or the repo's deploy doc)
- Test: `tests/test_inventory_links.py`

**Interfaces:**
- `GET /api/v1/inventory/links?transaction=<id>` or `?asset=<id>` → `{configured: bool, reachable: bool, new_url: str|null, list_url: str|null, visible: [{id, name, url}], hidden: int}`.
  - First the budget's own check: the booking must be readable (`attachments.can_access`), or the asset visible (`assets.get_asset`, parents). Otherwise 404 `transaction_not_found` / `investment_not_found`.
  - A purchase booking also sends its `asset_id`. An asset also sends its purchase booking's id. So "one purchase" counts once (spec).
  - Calls `GET {INVENTORY_URL}/api/budget-links?...` with the request's token as Bearer.
  - `new_url` = `{INVENTORY_PUBLIC_URL}/neu?budget_transaction=<id>` (or `budget_asset`).
  - `list_url` = `{INVENTORY_PUBLIC_URL}/sachen?budget_transaction=<id>` (or `budget_asset`).
  - A visible thing's `url` = `{INVENTORY_PUBLIC_URL}/sachen/<thing id>`.
  - `INVENTORY_URL` or `INVENTORY_PUBLIC_URL` empty → `{configured: false, reachable: false, null, null, [], 0}`.
  - The inventory not answering, or answering with an error → `configured: true, reachable: false, new_url` set, `[]`, `0`. Logged as a warning, never a 5xx.

- [ ] **Step 1: Write failing tests** `tests/test_inventory_links.py`:
  - `test_links_from_inventory`: the fake answers `{visible:[{id:"x", name:"Velo"}], hidden: 1}` → `visible[0].url` ends in `/sachen/x`, `hidden == 1`, and the call carried `Authorization: Bearer <the admin's token>`.
  - `test_purchase_booking_sends_both_ids`: the fake saw `transaction=` and `asset=`.
  - `test_not_configured`.
  - `test_inventory_down_is_not_an_error`: the transport raises → 200 with `reachable false` and `new_url` set.
  - `test_other_parents_booking_404_and_inventory_not_asked`.
- [ ] **Step 2:** Run `pytest tests/test_inventory_links.py -v`. Expected: FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** Run `pytest -n auto`. Expected: PASS.
- [ ] **Step 5:** Commit `feat: the budget asks the inventory which things a booking became`.

---

### Task B3: Budget button and deep links

Repo: family-budget-dashboard.

**Files:**
- Create: `frontend/src/components/InventoryButton.tsx`, `frontend/src/inventory.ts` (fetch helper for B2's endpoint)
- Modify:
  - `frontend/src/components/transactions/BookingRow.tsx` (in the expanded details);
  - `frontend/src/components/AssetCard.tsx`;
  - `frontend/src/pages/dashboard/Dashboard.tsx` (deep links);
  - `frontend/src/api.ts` / types for `GET /api/v1/transactions/{id}`;
  - `frontend/src/locales/*`.
- Test: an e2e spec in `e2e/tests/` (the repo's Playwright suite): `inventory-links.spec.ts`.

**Interfaces:**
- `InventoryButton({kind: 'transaction'|'asset', id})`:
  - It loads B2 when it is shown (expanded booking, or asset card), never for the whole list. Nothing is shown while loading or when `configured` is false.
  - `visible.length + hidden > 0`: a link "Im Inventar ansehen (n)", n = visible + hidden, to `list_url`.
  - `reachable` is false: "Inventar" to `new_url`.
  - Otherwise: "📦 Ins Inventar" to `new_url`.
  - Each opens in a new tab.
- Shown on expense bookings only, not on transfers or income (the `look` helpers the row already has). Dependent children never reach these pages.
- Deep links, read once on the dashboard's first load and then removed from the address (`history.replaceState`):
  - `/?booking=<id>`: load `GET /api/v1/transactions/{id}`, switch to the tab that lists bookings, select its account, expand that booking, scroll it into view.
  - `/?asset=<id>`: switch to `investments` and scroll to that card.
  - Not readable: the usual error line with the text "Buchung nicht gefunden" / "Investition nicht gefunden".

- [ ] **Step 1: Write the browser test** `inventory-links.spec.ts`:
  - `deep link opens the booking`: make an account and a booking through the API, open `/?booking=<id>`, and the booking's details are visible.
  - `deep link to a missing booking`: shows "Booking not found".
  - With no `INVENTORY_URL` in the e2e setup, the expanded booking shows no inventory button.
- [ ] **Step 2:** Run the spec (repo's e2e command). Expected: FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** Run `npm run lint`, `npm run build`, the e2e suite and `pytest -n auto`. Expected: PASS.
- [ ] **Step 5:** Commit `feat: Ins Inventar button and links to bookings`. Push, open the PR, and wait for CI green.

---

## After both PRs

Deploy notes for the user (in both PR descriptions):
- inventory `.env`: `BUDGET_URL=http://<NAS_IP>:8081` and `BUDGET_PUBLIC_URL=https://budget.local.<domain>`;
- budget `.env`: `INVENTORY_URL=http://<NAS_IP>:8089` and `INVENTORY_PUBLIC_URL=https://inventar.local.<domain>`.

Either side works without the other: empty settings mean no button and no link.
