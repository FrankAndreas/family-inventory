import type { Schemas } from './apiTypes';
import type { Thing } from './types';

export type Visibility = Schemas['Visibility'];
export type FieldRow = Schemas['FieldIn'];

// What the form edits: texts stay texts (an empty one means "none"), the price is in francs as typed
export interface ThingForm {
    name: string;
    manufacturer: string;
    model: string;
    shop: string;
    location: string;
    notes: string;
    owner_id: number | null;
    visibility: Visibility;
    purchase_date: string;
    price: string;
    price_public: boolean;
    warranty_until: string;
    cover_id: string | null;
    fields: FieldRow[];
}

// What the backend takes of a change: only the keys sent change (the generated type makes some of them required
// because of their defaults)
export type ThingPatch = Partial<Schemas['ThingPatch']>;
export type ThingNew = Schemas['ThingIn'];

const TEXTS = ['manufacturer', 'model', 'shop', 'location', 'notes'] as const;
const DATES = ['purchase_date', 'warranty_until'] as const;

export const emptyForm = (owner: number | null): ThingForm => ({
    name: '',
    manufacturer: '',
    model: '',
    shop: '',
    location: '',
    notes: '',
    owner_id: owner,
    visibility: 'ALL',
    purchase_date: '',
    price: '',
    price_public: false,
    warranty_until: '',
    cover_id: null,
    fields: [],
});

export const fromThing = (thing: Thing): ThingForm => ({
    name: thing.name,
    manufacturer: thing.manufacturer ?? '',
    model: thing.model ?? '',
    shop: thing.shop ?? '',
    location: thing.location ?? '',
    notes: thing.notes ?? '',
    owner_id: thing.owner_id,
    visibility: thing.visibility,
    purchase_date: thing.purchase_date ?? '',
    price: thing.price_cents == null ? '' : (thing.price_cents / 100).toFixed(2),
    price_public: thing.price_public,
    warranty_until: thing.warranty_until ?? '',
    cover_id: thing.cover_id,
    fields: thing.fields.map((f) => ({ ...f })),
});

const orNull = (text: string) => text.trim() || null;

// Francs as typed ("12.5", "12,50") in cents; '' none (null); undefined when it isn't an amount
export function parsePrice(text: string): number | null | undefined {
    const clean = text.trim().replace(',', '.');
    if (!clean) return null;
    if (!/^\d+(\.\d{1,2})?$/.test(clean)) return undefined;
    return Math.round(Number(clean) * 100);
}

// Rows with a label; a half-empty row is not a field
const filled = (rows: FieldRow[]): FieldRow[] =>
    rows
        .map((r) => ({ label: r.label.trim(), value: r.value.trim() }))
        .filter((r) => r.label);

const sameFields = (a: FieldRow[], b: FieldRow[]) => JSON.stringify(a) === JSON.stringify(b);

// Only what changed, so a partial change can't overwrite what the person doesn't see. Who can't see the price
// (price_hidden: a child on a gift, anyone from outside) never sends price_cents or price_public (the backend refuses
// them, and they would otherwise overwrite what it kept)
export function toPatch(original: Thing, form: ThingForm): ThingPatch {
    const before = fromThing(original);
    const patch: ThingPatch = {};
    if (form.name.trim() !== before.name) patch.name = form.name.trim();
    for (const key of TEXTS) if (orNull(form[key]) !== orNull(before[key])) patch[key] = orNull(form[key]);
    for (const key of DATES) if (form[key] !== before[key]) patch[key] = form[key] || null;
    if (form.owner_id !== before.owner_id) patch.owner_id = form.owner_id;
    if (form.visibility !== before.visibility) patch.visibility = form.visibility;
    if (form.cover_id !== before.cover_id) patch.cover_id = form.cover_id;
    if (!sameFields(filled(form.fields), filled(before.fields))) patch.fields = filled(form.fields);
    if (!original.price_hidden) {
        const price = parsePrice(form.price);
        if (price !== undefined && price !== original.price_cents) patch.price_cents = price;
        if (form.price_public !== before.price_public) patch.price_public = form.price_public;
    }
    return patch;
}

// A new thing; without the right to a price (from outside) no price keys at all. The switch is the parents' and
// off by default: it is sent only by a parent turning it on (a child sending it at all was once refused)
export function toNew(form: ThingForm, withPrice: boolean, isParent: boolean): ThingNew {
    const made: Omit<ThingNew, 'price_public'> & { price_public?: boolean } = {
        name: form.name.trim(),
        owner_id: form.owner_id,
        visibility: form.visibility,
        fields: filled(form.fields),
    };
    for (const key of TEXTS) {
        const value = orNull(form[key]);
        if (value) made[key] = value;
    }
    for (const key of DATES) if (form[key]) made[key] = form[key];
    if (withPrice) {
        const price = parsePrice(form.price);
        if (price != null) made.price_cents = price;
        if (isParent && form.price_public) made.price_public = true;
    }
    return made as ThingNew;
}

// Purchase date + 24 months; a day that doesn't exist then (29 February) becomes the month's last day
export function defaultWarranty(purchaseDate: string): string {
    if (!purchaseDate) return '';
    const [year, month, day] = purchaseDate.split('-').map(Number);
    const last = new Date(Date.UTC(year + 2, month, 0)).getUTCDate();
    const pad = (n: number) => String(n).padStart(2, '0');
    return `${year + 2}-${pad(month)}-${pad(Math.min(day, last))}`;
}

// A Household thing can't be Only me: nobody would be left to see it
export const visibilityChoices = (owner: number | null): Visibility[] =>
    owner === null ? ['ALL', 'PARENTS'] : ['ALL', 'PARENTS', 'ONLY_ME'];
