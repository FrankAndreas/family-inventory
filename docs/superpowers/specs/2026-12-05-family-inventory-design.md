# family-inventory: the family's household inventory

Date: 2026-12-05. A new app next to family-budget-dashboard, meal-planer, family-chore and family-job-tracking, logged
in through family-hub (FrankAndreas/family-hub). Worked out with the user in conversation; points marked
**(my call)** were settled by Claude and can be corrected.

## Why

- **Receipts for warranty.** When a larger purchase breaks, the receipt and the warranty end must be found in
  seconds, also years later.
- **Information about things.** The manual, a photo, the serial number and other details are kept with the thing.
- **Reordering.** Which filter, bag or spare part fits, noted with the thing.
- **Why a separate app and not part of the budget:** the budget answers "where did the money go"; this app answers
  "what do we have and what do I need for it". Many things here have no booking (gifts) or outlive the bookings. The
  budget is deliberately home-only, while this app is useful in a shop. Children may see things, such as a Lego set
  with its manual, that they should not see in the budget. The user keeps budget and other concerns strictly apart.
- **Why not Homebox** (sysadminsmedia fork, Go + Nuxt): it shares everything within a group, has no visibility per
  thing, and can't log in through the hub (the hub isn't an OIDC provider). It was the model for the features.

## Goals (first version)

1. **Things:** larger purchases where keeping the receipt pays off (appliances, furniture, bikes, electronics,
   tools). Children also add their own (a Lego set given at Christmas, with its manual).
2. **Per thing:**
   - name, manufacturer, model;
   - owner: a person or **Household** (Haushalt);
   - visibility: All / Parents / Only me (rules below);
   - purchase date, price, shop (Kaufort);
   - warranty end date;
   - location: an optional free text ("Keller"), no rooms tree;
   - notes: free text with clickable links, used for reordering ("Filter XY-12, https://www.galaxus.ch/…");
   - custom fields: a list of label + value ("Seriennummer", "Farbcode"), so new kinds of details need no new column;
   - attachments with a type: Photo, Manual, Receipt, Warranty, Other; one photo is the picture of the thing;
   - links to the budget (booking, its item lines, or an investment it came from);
   - "given away / disposed" (archived) with a date **(my call)**: hidden from the start page and search by default,
     kept so the receipt is still there. When marking a thing disposed, the user may delete its manuals and photos
     (agreed); receipts stay unless deleted on their own.
   - **30-day bin** (agreed for disposal; **my call:** for every delete): deleting an attachment or a whole thing moves
     it to a bin for 30 days, where it can be restored; after that it and its files are gone for good. Things in the
     bin follow the same visibility rules and never show up in search, counts or "ends soon".
3. **Start page** (my call, agreed in conversation):
   ```
   ┌──────────────────────────────────────┐
   │ 🔍 Search …                    [+]   │
   │ Warranty ends soon (3)               │
   │   Dishwasher – 24 days left          │
   │ Recently added                       │
   │   Bike · Coffee machine · TV         │
   └──────────────────────────────────────┘
   ```
   "Ends soon" means within 60 days **(my call)**. Search covers name, manufacturer, model, notes, custom field values
   and location. A full list with filters by owner and "warranty running" is one tap away.
4. **From the budget** (approach B below): every booking (also old ones) and every investment in the budget gets an
   inventory button. It opens this app on "New from booking …" / "New from investment …", which fills the form from
   the budget. A receipt with several item lines can become several things; the user picks the lines.
5. **Links both ways:** budget → "Im Inventar ansehen", inventory → "Buchung im Budget" (rules below).
6. **Outside access** through Cloudflare like meals/chores/jobs, without prices, receipts and budget links.
7. **Languages** like the other apps, following the person's hub language (German first) **(my call)**.

## Non-goals (first version)

- Rooms/locations as a tree, QR labels, small things and keys as a focus.
- A structured spare-parts list with article numbers and shop links, or ordering from the app. Notes only; a list
  comes when notes stop being enough.
- Warranty reminders by e-mail or push. The start page shows what ends soon.
- Its own receipt scanning or AI. Receipts are scanned once, in the budget.
- Totals of value (e.g. for household insurance), imports from other tools, exports. Possible later.
- Changing anything in the budget beyond the button, the link and one read endpoint per object.

## Anti-goals (a failure even if it works)

- **A hidden thing shows up anywhere:** search, counts, "ends soon", a file or thumbnail fetched by its address, the
  budget's link, an error message that names it. Every place that lists or serves something checks visibility.
- **Prices or receipts reach someone outside**, or a child, against the rules below.
- **Double entry:** having to scan or type a purchase twice for budget and inventory.
- **Inventory concepts creep into the budget:** owner, visibility, warranty stay in this app.

## Constraints

- **Stack as the other apps:** FastAPI + SQLAlchemy + Alembic on SQLite, React + TypeScript (Vite), Docker on the
  NAS (DS720+, 4 cores, little RAM: keep the container small, thumbnails not full images in lists). Deploy scripts,
  CI, Dependabot setup and conventions follow meal-planer and family-budget-dashboard.
- **Login:** the shared `family-hub-client` package (as in budget and meals), app key `inventory` **(my call)**. Same
  login rules as meals (cookie `hub_session` at home, Cloudflare Access token outside decided by `Cf-Connecting-Ip`,
  `X-Requested-With: inventory` on changes, error codes `not_logged_in` / `no_access` / `hub_unavailable` / `csrf`,
  people from `/api/apps/inventory/people`, removed people hidden).
- **Roles come from the hub:** parent or child.
- **The repo is public:** no real serial numbers, key numbers, receipts or bank data in code, tests or docs; examples
  are made up.
- **Files:** on disk next to the database (not in it), each under its own id, never the uploaded name, like the
  budget's attachments. Photos, PDFs; up to 25 MB per file (manuals are large) **(my call)**. Images get a thumbnail.

## Approaches considered

- **Homebox (as is):** all features at once; no visibility per thing, own login next to the hub. Ruled out.
- **A module inside the budget app:** shares receipts directly; but the budget is home-only and full of money
  rules, and children must not get into it. Ruled out.
- **Own app, budget pushes (A):** the budget asks owner, visibility and lines itself and sends thing + receipt to
  the inventory's API. One step for the user, but inventory concepts live in two apps.
- **Own app, inventory pulls (B), chosen by the user:** the budget only has a button and a link. The inventory's own
  form asks owner, visibility, warranty and lines; its backend fetches the booking and the receipt from the budget
  over the home network, with the user's login, so the budget's own rules decide what may be read. Costs one switch
  of tab; works at home only, which is where the budget is anyway.

## Who sees what (decided with the user)

| Visibility | Who sees the thing |
|---|---|
| **All** | the whole family |
| **Parents** | both parents, and the owner if the owner is a child |
| **Only me** | only the owner, parent or child alike (a child may hide something from the parents) |

- **Household** things can be All or Parents, not Only me.
- **Price and receipts** (the price field and attachments of type Receipt and Warranty) are seen by parents only,
  also on an All thing. A per-thing switch "Price and receipts visible to all" makes them visible to everyone who
  sees the thing **(my call: the switch; the default was agreed)**. Only parents may flip the switch (agreed). So a
  child sees the Lego set and its manual, not what it cost.
- **Whoever entered a price or uploaded a receipt always sees it** (agreed): the thing remembers who entered the price,
  each attachment who uploaded it. A child who types the price of something they bought themselves, or takes it over
  from their own booking, keeps seeing it; a gift the parents added from the budget stays without price for the
  child.
- This also holds on an Only me thing: a child owner sees price and receipts there only if they entered them or the
  switch is on.
- **Outside** (a request via Cloudflare): never price, Receipt/Warranty attachments or budget links, whatever the
  switch says; they are left out of the answer, not just hidden in the page, and their files can't be fetched.
- **Removed people** (no longer listed by the hub): hidden like in the other apps; their things stay. Their Only me
  things become Parents, so nothing stays invisible for ever. Their things show the owner as "(entfernt)".

## Who may change what (decided with the user, details my call)

| | Add | Change, add manuals and photos | Delete |
|---|---|---|---|
| Parent | anything, also from the budget | everything they can see | everything they can see |
| Child | own things (owner = the child), also from their own budget bookings | own things, also if a parent added them | own things |

- Only parents change the owner. A child may set their own things to Only me.
- **Children with Jugendlohn may use "Ins Inventar"** on bookings the budget lets them see (agreed); the owner is then
  always the child. Dependent children (the budget's `/me` and `/my-costs` only) don't get the button. The budget's
  own rules decide which bookings a child can read, so the inventory needs no extra check beyond its answer.
- A child may enter a price and upload receipts on their own things; see "whoever entered it always sees it".
- If a child sets a thing a parent added from the budget to Only me, the parents no longer see it in the inventory.
  The booking in the budget stays as it is; its inventory link counts the thing as "not visible".

## The budget connection (approach B)

### In the budget (small)
- On a booking's detail and on an investment: a button **"Ins Inventar"** that opens
  `<INVENTORY_URL>/new?budget_transaction=<id>` or `…?budget_asset=<id>`.
- When the inventory already has things linked to it, the button reads **"Im Inventar ansehen (n)"** and opens the
  inventory's list filtered to that booking. The budget learns this by asking the inventory backend to backend,
  with the user's login: `GET /api/budget-links?transaction=<id>` → `{visible: [{id, name}], hidden: <count>}`.
  If the inventory doesn't answer, the button just says "Inventar" and opens the "new" page, which shows existing
  links itself.
- One new read endpoint per object (with the budget's existing visibility rules), for the inventory to call:
  - booking: date, text/merchant, amount, account owner, item lines (name, amount, the person's **hub id**),
    attachments (id, type, name);
  - investment: name, price, purchase date, owner's hub id or "common", attachments if any.
  Receipt files are read through the budget's existing `GET /attachments/{id}`.

### In the inventory
- "New from booking/investment" (home only; outside it explains that it needs the home network): the backend reads
  the object from the budget with the user's token (`Authorization: Bearer`, `BUDGET_URL` on the LAN like `HUB_URL`).
  If the budget refuses (not allowed, not found), the page says so and nothing is created.
- The form is prefilled:
  - one thing per picked item line (or one for the whole booking without lines);
  - name from the line or the booking text, price from the line or the amount, date, shop from the merchant;
  - owner suggested from the line's person or the investment's owner; "common" → Household;
  - visibility default All for Household things, Parents otherwise **(my call)**;
  - warranty end = purchase date + 24 months, editable.
- On save the receipt files are **copied** into the inventory (as type Receipt), so they stay available when the
  budget is out of reach. The thing stores the budget transaction id, item line id or asset id.
- **An investment and the booking that bought it are one purchase** **(my call)**: in the budget an investment has no
  attachments of its own, its receipt sits on its purchase booking. "New from investment" reads that booking too and
  copies its receipt; the link lookup and the "(n)" count treat the investment and its purchase booking as the same,
  so one purchase can't become two things by accident.
- **The booking id is the real link, the item line id only a hint** **(my call)**: the budget recreates a booking's
  item lines whenever they are edited (`items.apply`), so a stored line id can go stale. A stale line id is simply
  ignored; the thing stays linked to the booking.
- Links shown on a thing: "Buchung im Budget" to the budget's booking page, only at home, only to parents, and only
  if the budget confirms the user may see that booking **(my call: parents-only is a simplification; the budget's
  answer is the real check)**.

## Left to the builder

- Port, home/outside host names (suggestion: `inventar.local.<domain>` / `inventar.<domain>`), compose and
  `.env` names.
- Table layout, API shapes beyond the ones above, pagination, thumbnail size, frontend structure.
- Exact budget page/route to deep-link to, and the budget's new endpoint paths.
- How the "new from budget" page lets the user pick lines (checkbox list is fine).
- Order of work: the inventory on its own first (manual add, attachments, visibility, outside), then the budget
  connection.
