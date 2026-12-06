# family-inventory

The family's household inventory, a sibling of the other family apps (same stack, look and login). What do we own, where is it, how long is the warranty, where is the manual? German by default, English per
person.

## Features

- **Things** with name, brand, model, place, shop, owner (a person or the household), purchase date, price, warranty,
  notes and details of their own ("Seriennummer").
- **Files** per thing: photos (phone photos, also HEIC, are stored upright and without location data), manuals,
  receipts, warranty cards, other files (25 MB at most).
- **Warranty** prefilled as purchase date + 24 months; the start page lists warranties ending within 60 days.
- **Search** by name, brand, model, place and details.
- **Who sees what:** a thing is visible to everyone, to parents, or only to its owner (a child may hide a thing
  from the parents). Prices and receipts are for parents, whoever entered them, or everyone if the owner allows it, and
  **never from outside the home network**.
- **Disposing and the bin:** a thing that is gone from the household keeps its receipts; deleted things and files stay
  30 days in the bin and can be restored.
- **One login for the family** through the family hub (FrankAndreas/family-hub), with parent and child roles.
- **Optional connection to the family budget:** parents at home take things over from a booking, with price and receipts, and
  find the booking again from the thing (`BUDGET_URL`, see README_DOCKER.md "Verbindung zum Budget").

## Running it

Two Docker containers (FastAPI backend with SQLite and files in `data/`, nginx with the React frontend) on port 8089.
Installation on a Synology NAS, HTTPS at home, outside access and automatic updates:
[`README_DOCKER.md`](README_DOCKER.md).

Background: the design in [`docs/superpowers/specs/`](docs/superpowers/specs/2026-12-05-family-inventory-design.md) and
the implementation plans in [`docs/superpowers/plans/`](docs/superpowers/plans/).

## Development

```bash
python3 -m venv venv
venv/bin/pip install -r backend/requirements.txt -r tests/requirements.txt
scripts/dev-backend.sh                      # API on :8000, database in backend/data; logins from a family hub on :8086
cd frontend && npm install && npm run dev   # app on :5173, /api forwarded to :8000
git config core.hooksPath .githooks         # pre-commit: frontend type-check and lint when frontend files change
```

## Tests

```bash
venv/bin/pytest                                      # backend
cd frontend && npm test && npm run lint && npm run build
cd e2e && E2E_PYTHON=../venv/bin/python npm test     # browser tests, see e2e/README.md
```

Visible texts live in `frontend/src/locales/{de,en}.ts`; `npm run lint` fails on text written directly in components.

The frontend's types for the backend's requests and answers are generated from its API (`frontend/src/apiSchema.ts`,
from the snapshot `frontend/openapi.json`). After changing a schema or a route, run `scripts/api-types.sh`; until
then a backend test and `npm run lint` fail.

## License

MIT, see [`LICENSE`](LICENSE).
