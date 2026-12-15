import { defineConfig, devices } from '@playwright/test';
import path from 'node:path';
import { HUB_OUTBOX, PYTHON as python } from './tests/helpers';

// The tests start their own family hub (from a family-hub checkout: logins and people, Admin PIN 1111), backend
// (fresh SQLite database and files) and frontend on ports of their own, so a dev server on 8000/5173 and its data are
// never touched. E2E_PYTHON: the Python with the backend's packages. HUB_DIR: a family-hub checkout (default: next to
// this repo); HUB_PYTHON: the Python with the hub's packages (default: E2E_PYTHON).
// E2E_BACKEND=go tests the Go backend (backend-go/) instead of the Python one: its runtime image (E2E_GO_IMAGE, built
// from backend-go/Dockerfile unless given) runs on the host network, as the host user, with the data folder mounted.
export const BACKEND = 'http://localhost:8101';
export const FRONTEND = 'http://localhost:3101';
export const HUB = 'http://localhost:8131';
// A stand-in for the family budget (fake-budget.mjs)
export const BUDGET = 'http://localhost:8141';
const data = path.resolve(__dirname, '.tmp', 'data');
const hubData = path.resolve(__dirname, '.tmp', 'hub');
const hubDir = path.resolve(process.env.HUB_DIR ?? path.join(__dirname, '..', '..', 'family-hub'));
const hubPython = process.env.HUB_PYTHON ? path.resolve(process.env.HUB_PYTHON) : python;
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
const goContainer = 'inventory-e2e-backend-go';
const goImage = process.env.E2E_GO_IMAGE || 'family-inventory-backend-go:e2e';
const goSource = path.resolve(__dirname, '..', 'backend-go');
const goBuild = process.env.E2E_GO_IMAGE ? '' : `docker build -q -t ${goImage} "${goSource}" >/dev/null && `;
const chosen = process.env.E2E_BACKEND || 'python';
if (!['python', 'go'].includes(chosen)) throw new Error(`E2E_BACKEND is "${chosen}", not python or go`);
const backend = chosen === 'go'
    ? {
        // exec: Playwright's SIGTERM reaches docker run, which stops the container (--rm removes it); a container
        // left over from an aborted run is removed first
        command: `docker rm -f ${goContainer} >/dev/null 2>&1; rm -rf "${data}" && mkdir -p "${data}" && ${goBuild}`
            + `exec docker run --rm --name ${goContainer} --network host --user "$(id -u):$(id -g)" `
            + `-v "${data}:${data}" `
            + Object.keys(backendEnv).map(name => `-e ${name} `).join('')
            + `${goImage} serve --port 8101`,
        cwd: __dirname,
        gracefulShutdown: { signal: 'SIGTERM' as const, timeout: 10_000 },
        // A first build of the image takes minutes
        timeout: process.env.E2E_GO_IMAGE ? 60_000 : 600_000,
    }
    : {
        command: `rm -rf "${data}" && mkdir -p "${data}" && "${python}" -m uvicorn app.main:app --port 8101`,
        cwd: path.resolve(__dirname, '..', 'backend'),
        timeout: 60_000,
    };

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
            command: `rm -rf "${hubData}" && mkdir -p "${hubData}" && "${hubPython}" -m uvicorn app.main:app --port 8131`,
            cwd: path.join(hubDir, 'backend'),
            url: `${HUB}/health`,
            env: {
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
            },
            reuseExistingServer: false,
            timeout: 60_000,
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
