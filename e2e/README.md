# Browser tests

Playwright starts its own family hub (port 8131, from a family-hub checkout next to this repo or `HUB_DIR`; Admin PIN
`1111`), backend (port 8101, fresh SQLite database and files in `e2e/.tmp`, `DEFAULT_LANGUAGE=en`) and frontend
(port 3101), so dev servers and their data are never touched. `HUB_PYTHON` is the Python with the hub's packages
(default `E2E_PYTHON`).

```bash
cd e2e
npm ci
npx playwright install chromium
E2E_PYTHON=../venv/bin/python HUB_PYTHON=../../family-hub/.superpowers/venv/bin/python npm test
```

`E2E_PYTHON` is the Python that has the backend's packages (the repo's `venv`). Projects: `desktop` runs the
things, visibility and bin tests; `phone` (Pixel 7) runs the phone layout and accessibility tests.

`E2E_BACKEND=go` runs the same tests against the Go backend (`backend-go/`): its runtime image is built from
`backend-go/Dockerfile` (minutes the first time) and run on the host network as your user; `E2E_GO_IMAGE` names an
image to use instead of building one. Docker must be available. CI runs the tests against both backends.
