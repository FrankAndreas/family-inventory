import type { Schemas } from './apiTypes';
import { defaultWarranty, parsePrice, type Visibility } from './thingForm';
import type { DisposedFilter } from './things';
import type { User } from './types';

export type BudgetPreview = Schemas['BudgetPreview'];
export type BudgetItem = Schemas['BudgetPreviewItem'];
export type BudgetThingsIn = Schemas['BudgetThingsIn'];

// What the page edits for one new thing; the price stays text in francs, as in the thing form
export interface ThingDraft {
    name: string;
    owner_id: number | null;
    visibility: Visibility;
    price: string;
    purchase_date: string;
    shop: string;
    warranty_until: string;
    budget_item_id: string | null;
}

// Discounts and deposits (negative lines) are no things
export const pickableLines = (preview: BudgetPreview): BudgetItem[] => preview.items.filter((i) => i.pickable);

const francs = (cents: number | null) => (cents == null ? '' : (cents / 100).toFixed(2));

// A draft from one line, or (item null) from the whole booking. A child's things are their own; for a parent the
// budget's suggestion, else the household. Visible to everyone only for the household (the default lives here: the
// backend keeps ThingIn's)
export function draftFor(preview: BudgetPreview, item: BudgetItem | null, me: User): ThingDraft {
    const suggested = item ? item.suggested_owner_id : preview.suggested_owner_id;
    const owner = me.role === 'CHILD' ? me.id : suggested;
    const date = preview.date ?? '';
    return {
        name: item ? item.name : preview.text,
        owner_id: owner,
        visibility: owner === null ? 'ALL' : 'PARENTS',
        price: francs(item ? item.amount_cents : preview.amount_cents),
        purchase_date: date,
        // The booking's text is the shop; for a whole booking it is already the name
        shop: item ? preview.text : '',
        warranty_until: defaultWarranty(date),
        budget_item_id: item ? item.id : null,
    };
}

// Disposed things count as things of a booking (the budget's count includes them), so its list shows them too
export const defaultDisposed = (budgetFilter: boolean): DisposedFilter => (budgetFilter ? 'all' : 'false');

// The list of what a booking became: both ids when the preview knows both (one purchase is found under either)
export function listPath(preview: BudgetPreview): string {
    const query = new URLSearchParams();
    if (preview.transaction_id) query.set('budget_transaction', preview.transaction_id);
    if (preview.asset_id) query.set('budget_asset', preview.asset_id);
    // Without either (not expected), the id is of the source itself
    if (!query.size) query.set(preview.source === 'asset' ? 'budget_asset' : 'budget_transaction', preview.id);
    return `/sachen?${query}`;
}

export function toImportBody(preview: BudgetPreview, drafts: ThingDraft[]): BudgetThingsIn {
    return {
        source: preview.source,
        id: preview.id,
        things: drafts.map((d) => {
            const price = parsePrice(d.price);
            return {
                name: d.name.trim(),
                owner_id: d.owner_id,
                visibility: d.visibility,
                ...(d.shop.trim() && { shop: d.shop.trim() }),
                ...(d.purchase_date && { purchase_date: d.purchase_date }),
                ...(d.warranty_until && { warranty_until: d.warranty_until }),
                ...(price != null && { price_cents: price }),
                price_public: false,
                fields: [],
                budget_item_id: d.budget_item_id,
            };
        }),
    };
}
