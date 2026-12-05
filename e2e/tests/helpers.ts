import path from 'node:path';
import { expect, request as playwrightRequest, type APIRequestContext, type Page } from '@playwright/test';

// The Python with the backend's packages; a path is made absolute (Python warns about relative ones with "..")
const configured = process.env.E2E_PYTHON ?? 'python3';
export const PYTHON = configured.includes('/') ? path.resolve(configured) : configured;

export const API = 'http://localhost:8101/api';
// The family hub the inventory logs in through (a real one, from a family-hub checkout: playwright.config.ts)
export const HUB = 'http://localhost:8131';
export const FRONTEND = 'http://localhost:3101';
export const ADMIN_PIN = '1111';
export const PIN = '2468';
// The hub takes changes only with its own header, and the manage cookie of the login
const HUB_HEADERS = { 'X-Requested-With': 'hub' };

// token: the hub login the inventory gets (hub_session, also as Bearer); hubCookies: what the hub needs for a change
export interface Person { name: string; token: string; hubCookies: string }

// The hub writes its mails here in the tests (MAIL_OUTBOX, inside the hub's data, which every run starts afresh)
export const HUB_OUTBOX = path.resolve(__dirname, '..', '.tmp', 'hub', 'outbox.jsonl');

export const uniqueName = (prefix: string) => `${prefix}${Date.now().toString(36).slice(-4)}${Math.random().toString(36).slice(2, 5)}`;

// A login at the hub, in a throwaway API context: logging out would end the login, so the cookies are only read
async function hubCookies(name: string, pin: string): Promise<{ token: string; cookies: string }> {
    const context = await playwrightRequest.newContext();
    try {
        const response = await context.post(`${HUB}/api/login`, { data: { name, pin }, headers: HUB_HEADERS });
        expect(response.ok(), await response.text()).toBeTruthy();
        const found = response.headersArray()
            .filter(h => h.name.toLowerCase() === 'set-cookie' && /^hub_(session|manage)=/.test(h.value))
            .map(h => h.value.split(';')[0]);
        const session = found.find(c => c.startsWith('hub_session='));
        expect(session, 'the hub sets hub_session').toBeTruthy();
        return { token: session!.slice('hub_session='.length), cookies: found.join('; ') };
    } finally {
        await context.dispose();
    }
}

async function asHubAdmin<T = any>(request: APIRequestContext, method: string, path: string, data?: unknown): Promise<T> {
    const { cookies } = await hubCookies('Admin', ADMIN_PIN);
    const response = await request.fetch(`${HUB}${path}`, { method, data, headers: { ...HUB_HEADERS, Cookie: cookies } });
    expect(response.ok(), `${method} ${path}: ${await response.text()}`).toBeTruthy();
    return response.json();
}

// Who may use the inventory: the hub tile with the key "inventory" (made on first use, with Admin)
export async function giveAccess(request: APIRequestContext, personId: number, access: boolean): Promise<void> {
    const tiles = await asHubAdmin<{ id: number; app_key: string | null; people: number[] }[]>(request, 'GET', '/api/tiles/manage');
    let tile = tiles.find(t => t.app_key === 'inventory');
    if (!tile) {
        const admin = (await asHubAdmin<{ id: number; name: string }[]>(request, 'GET', '/api/people')).find(p => p.name === 'Admin')!;
        tile = await asHubAdmin(request, 'POST', '/api/tiles', { name: 'Inventar', local_url: FRONTEND, app_key: 'inventory', people: [admin.id] });
    }
    const people = access ? [...new Set([...tile!.people, personId])] : tile!.people.filter(id => id !== personId);
    await asHubAdmin(request, 'PATCH', `/api/tiles/${tile!.id}`, { people });
}

// A person added in the hub, with access to the inventory unless access=false
export async function addToHub(request: APIRequestContext, name: string, role: 'PARENT' | 'CHILD', access = true): Promise<number> {
    const person = await asHubAdmin<{ id: number }>(request, 'POST', '/api/people', { name, pin: PIN, role });
    if (access) await giveAccess(request, person.id, true);
    return person.id;
}

export async function hubLogin(name: string, pin = name === 'Admin' ? ADMIN_PIN : PIN): Promise<Person> {
    const { token, cookies } = await hubCookies(name, pin);
    return { name, token, hubCookies: cookies };
}

// A person of the test's own, added in the hub with access to the inventory, and logged in there
export async function newPerson(request: APIRequestContext, role: 'PARENT' | 'CHILD' = 'PARENT'): Promise<Person> {
    const name = uniqueName(role === 'PARENT' ? 'P' : 'K');
    await addToHub(request, name, role);
    return hubLogin(name);
}

const pageErrors = new WeakMap<Page, string[]>();

// Log in with the person's hub login (the cookie the hub sets at home), and collect errors in the browser console (the
// test checks they are empty). The listeners go on once per page: a test that logs in twice would otherwise accept
// each dialog twice.
export async function login(page: Page, name: string, pin?: string): Promise<string[]> {
    let errors = pageErrors.get(page);
    if (!errors) {
        const collected: string[] = [];
        errors = collected;
        pageErrors.set(page, collected);
        page.on('pageerror', e => collected.push(String(e)));
        page.on('console', m => { if (m.type() === 'error') collected.push(m.text()); });
        page.on('dialog', d => d.accept());
    }
    const { token: session } = await hubLogin(name, pin);
    await page.context().clearCookies();
    await page.context().addCookies([{ name: 'hub_session', value: session, url: FRONTEND }]);
    await page.goto('/');
    await expect(page.getByRole('button', { name: /log out|abmelden/i })).toBeVisible();
    return errors;
}

export async function call<T = any>(
    request: APIRequestContext, person: Person, method: 'GET' | 'POST' | 'PUT' | 'PATCH' | 'DELETE', path: string, data?: unknown,
): Promise<T> {
    const response = await request.fetch(`${API}${path}`, { method, data, headers: { Authorization: `Bearer ${person.token}` } });
    expect(response.ok(), `${method} ${path}: ${await response.text()}`).toBeTruthy();
    return response.status() === 204 ? (undefined as T) : response.json();
}

// A thing made through the API, for tests that are about something else than typing one in
export async function createThing(request: APIRequestContext, person: Person, fields: Record<string, unknown> = {}) {
    return call(request, person, 'POST', '/things', { name: uniqueName('Ding '), ...fields });
}

// A file added to a thing through the API
export async function addFile(
    request: APIRequestContext, person: Person, thingId: string, kind: string, file: { name: string; mimeType: string; buffer: Buffer },
) {
    const response = await request.post(`${API}/things/${thingId}/attachments`, {
        multipart: { kind, file },
        headers: { Authorization: `Bearer ${person.token}` },
    });
    expect(response.ok(), await response.text()).toBeTruthy();
    return response.json();
}

// A 1×1 pixel photo and a one-page PDF with invented content
export const PNG = {
    name: 'kaffeemaschine.png',
    mimeType: 'image/png',
    buffer: Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==', 'base64'),
};
export const PDF = {
    name: 'anleitung.pdf',
    mimeType: 'application/pdf',
    buffer: Buffer.from('%PDF-1.4\n1 0 obj<</Type/Catalog/Pages 2 0 R>>endobj\n2 0 obj<</Type/Pages/Kids[3 0 R]/Count 1>>endobj\n'
        + '3 0 obj<</Type/Page/Parent 2 0 R/MediaBox[0 0 200 200]>>endobj\ntrailer<</Root 1 0 R/Size 4>>\n%%EOF\n'),
};
