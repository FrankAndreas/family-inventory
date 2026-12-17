# Browser tests

Playwright starts its own family hub (port 8131, from its Docker image `HUB_IMAGE`, default
`ghcr.io/frankandreas/family-hub/backend:latest`; Admin PIN `1111`), backend (port 8101, fresh SQLite database and files in `e2e/.tmp`, `DEFAULT_LANGUAGE=en`) and frontend
(port 3101), so dev servers and their data are never touched. `docker pull` the image for a newer hub.

```bash
cd e2e
npm ci
npx playwright install chromium
npm test
```

Projects: `desktop` runs the things, visibility and bin tests; `phone` (Pixel 7) runs the phone layout and accessibility tests.

The backend runs from its runtime image, built from `backend/Dockerfile` (minutes the first time), on the host network
as your user; `E2E_IMAGE` names an image to use instead of building one. Docker must be available.
