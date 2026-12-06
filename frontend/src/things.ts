import api, { fetchBlob } from './api';
import type { Schemas } from './apiTypes';
import type { ThingNew, ThingPatch } from './thingForm';
import type { Attachment, AttachmentKind, Home, Thing, ThingSummary } from './types';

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
    // The browser starts the download after the click; revoked at once it could lose the file
    setTimeout(() => URL.revokeObjectURL(url), 60_000);
}

export const createThing = async (thing: ThingNew) => (await api.post<Thing>('/api/things', thing)).data;
export const updateThing = async (id: string, patch: ThingPatch) => (await api.patch<Thing>(`/api/things/${id}`, patch)).data;
export const disposeThing = async (id: string, disposedOn: string, removeManualsAndPhotos: boolean) =>
    (await api.post<Thing>(`/api/things/${id}/dispose`, { disposed_on: disposedOn, remove_manuals_and_photos: removeManualsAndPhotos })).data;
export const deleteThing = async (id: string) => void (await api.delete(`/api/things/${id}`));

export async function uploadAttachment(thingId: string, file: File, kind: AttachmentKind) {
    const body = new FormData();
    body.append('file', file);
    body.append('kind', kind);
    return (await api.post<Attachment>(`/api/things/${thingId}/attachments`, body)).data;
}
export const changeAttachmentKind = async (id: string, kind: AttachmentKind) =>
    (await api.patch<Attachment>(`/api/attachments/${id}`, { kind })).data;
export const deleteAttachment = async (id: string) => void (await api.delete(`/api/attachments/${id}`));

export type Bin = Schemas['BinOut'];
export const fetchBin = async () => (await api.get<Bin>('/api/bin')).data;
export const restoreThing = async (id: string) => (await api.post<Thing>(`/api/bin/things/${id}/restore`)).data;
export const restoreAttachment = async (id: string) => (await api.post<Attachment>(`/api/bin/attachments/${id}/restore`)).data;
