import api, { fetchBlob } from './api';
import type { Home, Thing, ThingSummary } from './types';

export type DisposedFilter = 'false' | 'true' | 'all';

export interface ThingFilter {
    q: string;
    owner: string;
    warranty: '' | 'running';
    disposed: DisposedFilter;
}

export const fetchHome = async () => (await api.get<Home>('/api/home')).data;

// Empty filters are left out of the request
export const fetchThings = async (filter: ThingFilter) => {
    const params: Record<string, string> = { disposed: filter.disposed };
    if (filter.q.trim()) params.q = filter.q.trim();
    if (filter.owner) params.owner = filter.owner;
    if (filter.warranty) params.warranty = filter.warranty;
    return (await api.get<ThingSummary[]>('/api/things', { params })).data;
};

export const fetchThing = async (id: string) => (await api.get<Thing>(`/api/things/${id}`)).data;

// A file or its thumbnail, fetched with the login (AuthImage, links)
export const attachmentPath = (id: string) => `/api/attachments/${id}`;
export const thumbnailPath = (id: string) => `/api/attachments/${id}/thumbnail`;

// A file is saved, not opened in the page: the browser can't send the login with a plain link, and a file of someone
// else is never shown as part of this page
export async function downloadAttachment(id: string, filename: string): Promise<void> {
    const url = URL.createObjectURL(await fetchBlob(attachmentPath(id)));
    const link = document.createElement('a');
    link.href = url;
    link.download = filename;
    link.click();
    URL.revokeObjectURL(url);
}
