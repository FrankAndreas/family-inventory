import { describe, expect, it } from 'vitest';
import { defaultWarranty, fromThing, toNew, toPatch, visibilityChoices } from './thingForm';
import type { Thing } from './types';

const thing: Thing = {
    id: 'a1',
    name: 'Kaffeemaschine',
    manufacturer: 'Beispiel AG',
    model: 'K-100',
    shop: null,
    location: 'Küche',
    notes: null,
    owner_id: null,
    owner_name: null,
    owner_removed: false,
    visibility: 'ALL',
    purchase_date: '2026-01-31',
    price_cents: 12950,
    price_entered_by: 1,
    price_public: false,
    price_hidden: false,
    warranty_until: '2028-01-31',
    disposed_on: null,
    cover_id: null,
    created_by: 1,
    created_at: '2026-01-31T10:00:00Z',
    updated_at: '2026-01-31T10:00:00Z',
    fields: [{ label: 'Seriennummer', value: 'SN-0042' }],
    attachments: [],
    receipts_hidden: 0,
    budget_linked: false,
};

describe('toPatch', () => {
    it('sends nothing when nothing changed', () => {
        expect(toPatch(thing, fromThing(thing))).toEqual({});
    });
    it('sends only notes when only notes changed', () => {
        expect(toPatch(thing, { ...fromThing(thing), notes: 'Entkalken alle 3 Monate' })).toEqual({ notes: 'Entkalken alle 3 Monate' });
    });
    it('sends an emptied text as null', () => {
        expect(toPatch(thing, { ...fromThing(thing), location: ' ' })).toEqual({ location: null });
    });
    it('sends the price in cents, and null when emptied', () => {
        expect(toPatch(thing, { ...fromThing(thing), price: '130.5' })).toEqual({ price_cents: 13050 });
        expect(toPatch(thing, { ...fromThing(thing), price: '' })).toEqual({ price_cents: null });
    });
    it('sends the whole field list when a field changed', () => {
        const form = fromThing(thing);
        form.fields = [...form.fields, { label: 'Farbe', value: 'Rot' }, { label: '', value: '' }];
        expect(toPatch(thing, form)).toEqual({
            fields: [
                { label: 'Seriennummer', value: 'SN-0042' },
                { label: 'Farbe', value: 'Rot' },
            ],
        });
    });
    it('omits price and price_public when the price is hidden', () => {
        const hidden: Thing = { ...thing, price_cents: null, price_entered_by: null, price_public: false, price_hidden: true };
        const patch = toPatch(hidden, { ...fromThing(hidden), price: '5', price_public: true, notes: 'x' });
        expect(patch).toEqual({ notes: 'x' });
        expect(patch).not.toHaveProperty('price_cents');
        expect(patch).not.toHaveProperty('price_public');
    });
});

describe('toNew', () => {
    it('leaves the price out when the person may not enter one', () => {
        const form = { ...fromThing(thing), price: '10', price_public: true };
        const made = toNew(form, false, true);
        expect(made).not.toHaveProperty('price_cents');
        expect(made).not.toHaveProperty('price_public');
        expect(toNew(form, true, true).price_cents).toBe(1000);
    });
    it('sends a child\'s price but never the switch', () => {
        const form = { ...fromThing(thing), owner_id: 7, price: '25', price_public: false };
        const made = toNew(form, true, false);
        expect(made.price_cents).toBe(2500);
        expect(made).not.toHaveProperty('price_public');
        expect(toNew({ ...form, price_public: true }, true, false)).not.toHaveProperty('price_public');
    });
    it('sends the switch only when a parent turns it on', () => {
        const form = { ...fromThing(thing), price: '25' };
        expect(toNew({ ...form, price_public: false }, true, true)).not.toHaveProperty('price_public');
        expect(toNew({ ...form, price_public: true }, true, true).price_public).toBe(true);
    });
});

describe('defaultWarranty', () => {
    it('adds 24 months', () => {
        expect(defaultWarranty('2026-01-31')).toBe('2028-01-31');
    });
    it('keeps a leap day inside the month', () => {
        expect(defaultWarranty('2024-02-29')).toBe('2026-02-28');
        expect(defaultWarranty('2022-02-28')).toBe('2024-02-28');
    });
    it('is empty for no date', () => {
        expect(defaultWarranty('')).toBe('');
    });
});

describe('visibilityChoices', () => {
    it('has no only-me for the household', () => {
        expect(visibilityChoices(null)).toEqual(['ALL', 'PARENTS']);
    });
    it('has all three for a person', () => {
        expect(visibilityChoices(3)).toEqual(['ALL', 'PARENTS', 'ONLY_ME']);
    });
});
