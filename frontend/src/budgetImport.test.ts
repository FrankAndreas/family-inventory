import { describe, expect, it } from 'vitest';
import { defaultDisposed, draftFor, listPath, pickableLines, toImportBody } from './budgetImport';
import type { Schemas } from './apiTypes';
import type { User } from './types';

type Preview = Schemas['BudgetPreview'];

const parent: User = { id: 1, name: 'Mara', role: 'PARENT', language: 'de', theme: 'aurora', outside: false };
const child: User = { id: 2, name: 'Lena', role: 'CHILD', language: 'de', theme: 'aurora', outside: false };

const preview = (over: Partial<Preview> = {}): Preview => ({
    source: 'transaction',
    id: 't1',
    transaction_id: 't1',
    asset_id: null,
    date: '2026-09-14',
    text: 'Velohaus Muster',
    amount_cents: 84900,
    suggested_owner_id: null,
    items: [
        { id: 'i1', name: 'Velo', amount_cents: 89900, suggested_owner_id: 2, pickable: true },
        { id: 'i2', name: 'Rabatt', amount_cents: -5000, suggested_owner_id: null, pickable: false },
    ],
    receipts: [],
    links: { visible: [], hidden: 0 },
    ...over,
});

describe('pickableLines', () => {
    it('leaves out the negative lines (discounts, deposits)', () => {
        expect(pickableLines(preview()).map((i) => i.id)).toEqual(['i1']);
    });
});

describe('draftFor', () => {
    it('makes one draft from a booking without pickable lines', () => {
        const bare = preview({ items: [], suggested_owner_id: 2 });
        expect(pickableLines(bare)).toEqual([]);
        const draft = draftFor(bare, null, parent);
        expect(draft).toMatchObject({
            name: 'Velohaus Muster',
            price: '849.00',
            purchase_date: '2026-09-14',
            shop: '',
            owner_id: 2,
            visibility: 'PARENTS',
            budget_item_id: null,
        });
    });

    it('takes name, price, owner and shop from a line', () => {
        const p = preview();
        expect(draftFor(p, p.items[0], parent)).toMatchObject({
            name: 'Velo',
            price: '899.00',
            shop: 'Velohaus Muster',
            owner_id: 2,
            budget_item_id: 'i1',
        });
    });

    it('gives a parent the household when nobody is suggested', () => {
        const p = preview();
        expect(draftFor(p, { ...p.items[0], suggested_owner_id: null }, parent)).toMatchObject({ owner_id: null });
    });

    it("always owns a child's draft by the child", () => {
        const p = preview({ suggested_owner_id: 1 });
        expect(draftFor(p, null, child).owner_id).toBe(2);
        expect(draftFor(p, { ...p.items[0], suggested_owner_id: 1 }, child).owner_id).toBe(2);
        expect(draftFor(p, { ...p.items[0], suggested_owner_id: null }, child).owner_id).toBe(2);
    });

    it('is visible to everyone only for the household', () => {
        const p = preview();
        const household = draftFor(p, { ...p.items[0], suggested_owner_id: null }, parent);
        expect([household.owner_id, household.visibility]).toEqual([null, 'ALL']);
        expect(draftFor(p, p.items[0], parent).visibility).toBe('PARENTS');
        expect(draftFor(p, p.items[0], child).visibility).toBe('PARENTS');
    });

    it('sets the warranty to the date + 24 months, clamped', () => {
        expect(draftFor(preview(), null, parent).warranty_until).toBe('2028-09-14');
        expect(draftFor(preview({ date: '2024-02-29' }), null, parent).warranty_until).toBe('2026-02-28');
        const undated = draftFor(preview({ date: null }), null, parent);
        expect([undated.purchase_date, undated.warranty_until]).toEqual(['', '']);
    });

    it('has no price for an investment without an amount', () => {
        expect(draftFor(preview({ amount_cents: null, items: [] }), null, parent).price).toBe('');
    });
});

describe('toImportBody', () => {
    it('sends the budget item per line and the price in cents', () => {
        const p = preview();
        const body = toImportBody(p, [draftFor(p, p.items[0], parent), draftFor(p, null, parent)]);
        expect(body.source).toBe('transaction');
        expect(body.id).toBe('t1');
        expect(body.things.map((t) => t.budget_item_id)).toEqual(['i1', null]);
        expect(body.things[0]).toMatchObject({
            name: 'Velo',
            price_cents: 89900,
            owner_id: 2,
            visibility: 'PARENTS',
            purchase_date: '2026-09-14',
            warranty_until: '2028-09-14',
            shop: 'Velohaus Muster',
        });
        expect(body.things[1].shop).toBeUndefined();
    });

    it('sends no price when the booking has none', () => {
        const p = preview({ amount_cents: null, items: [] });
        const body = toImportBody(p, [draftFor(p, null, parent)]);
        expect(body.things[0].price_cents).toBeUndefined();
    });
});

describe('listPath', () => {
    it('carries both ids when the preview knows both', () => {
        expect(listPath(preview({ transaction_id: 't1', asset_id: 'a1' }))).toBe('/sachen?budget_transaction=t1&budget_asset=a1');
    });
    it('carries the one it has', () => {
        expect(listPath(preview({ asset_id: null }))).toBe('/sachen?budget_transaction=t1');
        expect(listPath(preview({ source: 'asset', id: 'a1', transaction_id: null, asset_id: 'a1' }))).toBe('/sachen?budget_asset=a1');
    });
    it('encodes ids', () => {
        expect(listPath(preview({ transaction_id: 'a b&c', asset_id: null }))).toBe('/sachen?budget_transaction=a+b%26c');
    });
});

describe('defaultDisposed', () => {
    it('hides disposed things in the plain list', () => {
        expect(defaultDisposed(false)).toBe('false');
    });
    it('shows them in the list of a booking, which counted them', () => {
        expect(defaultDisposed(true)).toBe('all');
    });
});
