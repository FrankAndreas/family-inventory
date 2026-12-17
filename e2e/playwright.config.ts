import { defineConfig, devices } from '@playwright/test';
import path from 'node:path';
import { HUB_OUTBOX } from './tests/helpers';

// The tests start their own family hub (the hub's Docker image, HUB_IMAGE: logins and people, Admin PIN 1111), backend
// (fresh SQLite database and files) and frontend on ports of their own, so a dev server on 8000/5173 and its data are
// never touched. HUB_IMAGE defaults to ghcr.io/frankandreas/family-hub/backend:latest
// (`docker pull` it for a newer hub). The backend's runtime image (E2E_IMAGE, built from backend/Dockerfile unless given) runs
// on the host network, as the host user, with the data folder mounted.
export const BACKEND = 'http://localhost:8101';
export const FRONTEND = 'http://localhost:3101';
export const HUB = 'http://localhost:8131';
// A stand-in for the family budget (fake-budget.mjs)
export const BUDGET = 'http://localhost:8141';
const data = path.resolve(__dirname, '.tmp', 'data');
const hubData = path.resolve(__dirname, '.tmp', 'hub');
const backendEnv: Record<string, string> = {
    DATABASE_URL: `sqlite:///${data}/e2e.db`,
    DATA_DIR: data,
    HUB_URL: HUB,
    HUB_PUBLIC_URL: HUB,
    HUB_APP_KEY: 'inventory',
    BUDGET_URL: BUDGET,
    BUDGET_PUBLIC_URL: BUDGET,
    DEFAULT_LANGUAGE: 'en',
};
const container = 'inventory-e2e-backend';
const image = process.env.E2E_IMAGE || 'family-inventory-backend:e2e';
const source = path.resolve(__dirname, '..', 'backend');
const build = process.env.E2E_IMAGE ? '' : `docker build -q -t ${image} "${source}" >/dev/null && `;
const backend = {
    // exec: Playwright's SIGTERM reaches docker run, which stops the container (--rm removes it); a container
    // left over from an aborted run is removed first
    command: `docker rm -f ${container} >/dev/null 2>&1; rm -rf "${data}" && mkdir -p "${data}" && ${build}`
        + `exec docker run --rm --name ${container} --network host --user "$(id -u):$(id -g)" `
        + `-v "${data}:${data}" `
        + Object.keys(backendEnv).map(name => `-e ${name} `).join('')
        + `${image} serve --port 8101`,
    cwd: __dirname,
    gracefulShutdown: { signal: 'SIGTERM' as const, timeout: 10_000 },
    // A first build of the image takes minutes
    timeout: process.env.E2E_IMAGE ? 60_000 : 600_000,
};
const hubImage = process.env.HUB_IMAGE || 'ghcr.io/frankandreas/family-hub/backend:latest';
const hubContainer = 'inventory-e2e-hub';
const hubEnv: Record<string, string> = {
    DATABASE_URL: `sqlite:///${hubData}/hub.db`,
    DATA_DIR: hubData,
    INITIAL_ADMIN_PIN: '1111',
    DEFAULT_LANGUAGE: 'en',
    // Plain http in the tests: a Secure cookie would never come back
    COOKIE_INSECURE: '1',
    // The hub's mails go to a file, never sent
    RESEND_API_KEY: 'test',
    MAIL_FROM: 'hub@example.org',
    HUB_PUBLIC_URL: HUB,
    MAIL_OUTBOX: HUB_OUTBOX,
};
const hubCommand = `docker rm -f ${hubContainer} >/dev/null 2>&1; rm -rf "${hubData}" && mkdir -p "${hubData}" && exec docker run --rm `
    + `--name ${hubContainer} --network host --user "$(id -u):$(id -g)" -v "${hubData}:${hubData}" `
    + Object.keys(hubEnv).map(name => `-e ${name} `).join('') + `${hubImage} serve --port 8131`;

export default defineConfig({
    testDir: './tests',
    // One backend and database for all tests; each test works with people of its own
    workers: 1,
    retries: process.env.CI ? 1 : 0,
    reporter: process.env.CI ? [['list'], ['html', { open: 'never' }]] : 'list',
    use: {
        baseURL: FRONTEND,
        // The tests find elements by their English texts
        locale: 'en-US',
        trace: 'retain-on-failure',
        screenshot: 'only-on-failure',
    },
    projects: [
        { name: 'desktop', testIgnore: /phone\.spec\.ts/, use: { ...devices['Desktop Chrome'] } },
        { name: 'phone', use: { ...devices['Pixel 7'] }, testMatch: /(phone|axe)\.spec\.ts/ },
    ],
    webServer: [
        {
            command: hubCommand,
            cwd: __dirname,
            url: `${HUB}/health`,
            env: hubEnv,
            gracefulShutdown: { signal: 'SIGTERM' as const, timeout: 10_000 },
            reuseExistingServer: false,
            timeout: 120_000,
        },
        {
            command: 'node fake-budget.mjs',
            cwd: __dirname,
            url: `${BUDGET}/health`,
            reuseExistingServer: false,
            timeout: 30_000,
        },
        {
            ...backend,
            url: `${BACKEND}/health`,
            env: backendEnv,
            reuseExistingServer: false,
        },
        {
            // theme:copy as predev does: the page loads /theme-init.js first
            command: 'npm run theme:copy && npx vite --port 3101 --strictPort',
            cwd: path.resolve(__dirname, '..', 'frontend'),
            url: FRONTEND,
            // Vite forwards /api to the test backend, so the hub's cookie is the page's own (as with nginx)
            env: { API_PROXY: BACKEND },
            reuseExistingServer: false,
            timeout: 60_000,
        },
    ],
});
