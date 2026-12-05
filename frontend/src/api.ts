import axios from 'axios';
import i18n from './i18n';
import { loginAddress, renewNow, type HubLinks } from './hubAddress';

// Same origin: Vite (dev, browser tests) or nginx (Docker) forwards /api to the backend, and the login is the family
// hub's cookie, which the browser sends by itself. The backend takes changes made with the cookie only with this header
// (another site can make a browser send the cookie, but not the header)
const api = axios.create({ withCredentials: true, headers: { 'X-Requested-With': 'inventory' } });

// A backend path for <img src> and links, which don't go through axios (photos are served without login)
export const apiUrl = (path: string) => path;

// A file only logged-in people may see (an image, a mail): <img src> and links can't send the login's header
export const fetchBlob = async (path: string) => (await api.get<Blob>(path, { responseType: 'blob' })).data;

// The login ended (logged out in the hub, a new PIN): log in at the hub, which sends the browser back here
api.interceptors.response.use(
    (response) => response,
    (error) => {
        if (axios.isAxiosError(error) && error.response?.status === 401 && !error.config?.url?.endsWith('/api/config')) {
            void goToHub();
        }
        return Promise.reject(error);
    },
);

// Where the family hub is (HUB_PUBLIC_URL, from /api/config), and where "Log out" goes (at home the hub, outside Cloudflare Access)
export async function hubLinks(): Promise<HubLinks> {
    const { hub_public_url, logout_url } = (await api.get<{ hub_public_url: string; logout_url: string }>('/api/config')).data;
    return { login_url: hub_public_url, logout_url };
}

// To the hub's login; with next=, the hub sends the browser back here afterwards. Outside the page stays and shows
// the error
export async function goToHub(next: string | null = window.location.href): Promise<void> {
    const address = loginAddress(await hubLinks(), next);
    if (address) window.location.href = address;
}

// The browser's storage, if it may be used (blocked site data, private windows: null)
function storage(): Storage | null {
    try {
        return window.localStorage;
    } catch {
        return null;
    }
}

// The hub login is in its last week: through the hub once (hubAddress.renewNow), which sends the browser back here
export function renewsAtHub(headers: Record<string, unknown>): boolean {
    if (!renewNow(headers, storage())) return false;
    void goToHub();
    return true;
}

// "Log out": the hub ends the login, for the inventory and every other family app, then shows its login (back here after)
export async function goToHubLogout(): Promise<void> {
    const { logout_url } = await hubLinks();
    // Outside, Cloudflare's logout (an address on this site) ends the e-mail-code login; at home the hub's page does,
    // and leads back here after the next login
    window.location.href = logout_url.startsWith('/')
        ? logout_url
        : `${logout_url}?next=${encodeURIComponent(window.location.origin)}`;
}

// The answer's HTTP status, if the backend answered at all
export const errorStatus = (error: unknown): number | undefined =>
    axios.isAxiosError(error) ? error.response?.status : undefined;

// The code of an error the app acts on (no_access, hub_unavailable)
export function errorCode(error: unknown): string | undefined {
    const detail = axios.isAxiosError(error) ? error.response?.data?.detail : undefined;
    return typeof detail === 'string' ? detail : undefined;
}

// The backend sends a code (errors.<code> in the locales), alone or with the values the text needs
export function errorMessage(error: unknown): string {
    if (axios.isAxiosError(error)) {
        let detail = error.response?.data?.detail;
        // Validation errors (422) come as a list; a check of ours names its code in the message ("Value error, x")
        if (Array.isArray(detail)) detail = /Value error, (\w+)/.exec(detail.map((d) => d.msg).join(' '))?.[1];
        const { code, ...params } = typeof detail === 'string' ? { code: detail } : (detail ?? {});
        if (typeof code === 'string' && i18n.exists(`errors.${code}`)) return i18n.t(`errors.${code}`, params);
        if (!error.response) return i18n.t('errors.network');
    }
    return i18n.t('errors.generic');
}

export default api;
