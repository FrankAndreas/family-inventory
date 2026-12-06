import { useEffect, useState, type FormEvent } from 'react';
import { useTranslation } from 'react-i18next';
import { Link, useNavigate, useSearchParams } from 'react-router-dom';
import { errorMessage } from '../api';
import { useAuth } from '../AuthContext';
import VisibilityPicker from '../components/VisibilityPicker';
import { draftFor, pickableLines, toImportBody, type BudgetPreview, type ThingDraft } from '../budgetImport';
import { formatPrice } from '../format';
import { createFromBudget, fetchBudgetPreview } from '../things';
import { defaultWarranty, parsePrice, visibilityChoices } from '../thingForm';
import type { Person, User } from '../types';
import { BUTTON, BUTTON_SECONDARY, CARD, ERROR, FIELD, INPUT, PAGE } from '../ui';
import { fetchUsers } from '../users';

// /neu?budget_transaction=<id> or ?budget_asset=<id>: new things from a booking or an investment of the budget. At
// home only: from outside the page doesn't ask the budget at all
export default function NewFromBudget() {
    const { user } = useAuth();
    const { t } = useTranslation();
    const [params] = useSearchParams();
    const asset = params.get('budget_asset');
    const key = asset ?? params.get('budget_transaction') ?? '';
    const source = asset ? 'asset' : 'transaction';
    if (!user) return null;
    if (user.outside) {
        return (
            <div className={`${PAGE} space-y-3`}>
                <h1 className="text-xl font-semibold">{t('budget.title')}</h1>
                <p className="text-muted" role="status">{t('budget.homeOnly')}</p>
            </div>
        );
    }
    // A new key per booking: the page starts fresh when the address changes
    return <FromBooking key={`${source}:${key}`} me={user} source={source} id={key} />;
}

const BOOKING = 'booking';

function FromBooking({ me, source, id }: { me: User; source: BudgetPreview['source']; id: string }) {
    const { t } = useTranslation();
    const navigate = useNavigate();
    const [preview, setPreview] = useState<BudgetPreview | null>(null);
    const [people, setPeople] = useState<Person[]>([]);
    const [loadError, setLoadError] = useState<string | null>(null);
    const [error, setError] = useState<string | null>(null);
    const [busy, setBusy] = useState(false);
    // The things to make, by line id (BOOKING: the whole booking); only ticked lines have one
    const [drafts, setDrafts] = useState<Record<string, ThingDraft>>({});
    const [shared, setShared] = useState({ date: '', shop: '' });

    useEffect(() => {
        let current = true;
        fetchBudgetPreview(source, id)
            .then((found) => {
                if (!current) return;
                setPreview(found);
                setShared({ date: found.date ?? '', shop: pickableLines(found).length ? found.text : '' });
                // Without lines to pick the booking itself is the one thing
                if (!pickableLines(found).length) setDrafts({ [BOOKING]: draftFor(found, null, me) });
            })
            .catch((e) => current && setLoadError(errorMessage(e)));
        return () => {
            current = false;
        };
    }, [source, id, me]);

    useEffect(() => {
        fetchUsers().then(setPeople).catch(() => {});
    }, []);

    if (loadError) {
        return (
            <div className={`${PAGE} space-y-3`}>
                <p className={ERROR} role="alert">{loadError}</p>
                <Link to="/sachen" className="text-accent hover:underline">{t('common.backToList')}</Link>
            </div>
        );
    }
    if (!preview) return <p className="text-muted">{t('budget.loading')}</p>;

    const lines = pickableLines(preview);
    const keys = lines.length ? lines.filter((l) => drafts[l.id]).map((l) => l.id) : [BOOKING];
    const change = (draftKey: string, patch: Partial<ThingDraft>) =>
        setDrafts((all) => ({ ...all, [draftKey]: { ...all[draftKey], ...patch } }));

    const pick = (lineId: string, on: boolean) =>
        setDrafts((all) => {
            const next = { ...all };
            if (!on) {
                delete next[lineId];
                return next;
            }
            const line = lines.find((l) => l.id === lineId);
            if (line) {
                next[lineId] = {
                    ...draftFor(preview, line, me),
                    purchase_date: shared.date,
                    warranty_until: defaultWarranty(shared.date),
                    shop: shared.shop,
                };
            }
            return next;
        });

    // The warranty follows the date (+24 months) until it was set by hand
    const setDate = (date: string) => {
        setShared((s) => ({ ...s, date }));
        setDrafts((all) =>
            Object.fromEntries(
                Object.entries(all).map(([k, d]) => [
                    k,
                    {
                        ...d,
                        purchase_date: date,
                        warranty_until:
                            !d.warranty_until || d.warranty_until === defaultWarranty(d.purchase_date) ? defaultWarranty(date) : d.warranty_until,
                    },
                ]),
            ),
        );
    };
    const setShop = (shop: string) => {
        setShared((s) => ({ ...s, shop }));
        setDrafts((all) => Object.fromEntries(Object.entries(all).map(([k, d]) => [k, { ...d, shop }])));
    };

    const chosen = keys.map((k) => drafts[k]).filter(Boolean);
    const priceInvalid = chosen.some((d) => parsePrice(d.price) === undefined);
    const ready = chosen.length > 0 && !priceInvalid && chosen.every((d) => d.name.trim());

    const save = async (e: FormEvent) => {
        e.preventDefault();
        if (!ready) return;
        setBusy(true);
        setError(null);
        try {
            const made = await createFromBudget(toImportBody(preview, chosen));
            if (made.length === 1) {
                navigate(`/sachen/${made[0].id}`);
            } else {
                const filter = preview.transaction_id
                    ? `budget_transaction=${encodeURIComponent(preview.transaction_id)}`
                    : `budget_asset=${encodeURIComponent(preview.asset_id ?? preview.id)}`;
                navigate(`/sachen?${filter}`);
            }
        } catch (err) {
            setError(errorMessage(err));
            setBusy(false);
        }
    };

    const money = (cents: number | null) => (cents == null ? '' : formatPrice(cents));
    const { visible, hidden } = preview.links;

    return (
        <form onSubmit={save} className={`${PAGE} space-y-4`}>
            <h1 className="text-xl font-semibold">{t('budget.title')}</h1>
            <p className="text-muted">
                {[preview.date, preview.text, money(preview.amount_cents)].filter(Boolean).join(' · ')}
            </p>
            {error && <p className={ERROR} role="alert">{error}</p>}
            {(visible.length > 0 || hidden > 0) && (
                <section className={`${CARD} space-y-1`}>
                    <h2 className="font-semibold">{t('budget.alreadyIn')}</h2>
                    <ul className="flex flex-wrap gap-x-4 gap-y-1">
                        {visible.map((thing) => (
                            <li key={thing.id}>
                                <Link to={`/sachen/${thing.id}`} className="text-accent hover:underline">{thing.name}</Link>
                            </li>
                        ))}
                        {hidden > 0 && <li className="text-muted">{t('budget.hiddenLinks', { count: hidden })}</li>}
                    </ul>
                </section>
            )}
            {lines.length > 0 && (
                <fieldset className={`${CARD} space-y-2`}>
                    <legend className="px-1 font-semibold">{t('budget.pickLines')}</legend>
                    {lines.map((line) => (
                        <label key={line.id} className="flex items-center gap-2 text-sm">
                            <input type="checkbox" checked={Boolean(drafts[line.id])} onChange={(e) => pick(line.id, e.target.checked)} />
                            {t('budget.pickLine', { name: line.name, price: money(line.amount_cents) })}
                        </label>
                    ))}
                    {chosen.length === 0 && <p className="text-sm text-muted">{t('budget.nothingPicked')}</p>}
                </fieldset>
            )}
            {chosen.length > 0 && (
                <section className={`${CARD} grid gap-3 sm:grid-cols-2`}>
                    <h2 className="font-semibold sm:col-span-2">{t('budget.shared')}</h2>
                    <label className="block text-sm">
                        <span className="text-muted">{t('budget.date')}</span>
                        <input type="date" value={shared.date} onChange={(e) => setDate(e.target.value)} className={INPUT} />
                    </label>
                    <label className="block text-sm">
                        <span className="text-muted">{t('budget.shop')}</span>
                        <input value={shared.shop} onChange={(e) => setShop(e.target.value)} maxLength={200} className={INPUT} />
                    </label>
                </section>
            )}
            {keys.map((k) => {
                const draft = drafts[k];
                if (!draft) return null;
                return (
                    <fieldset key={k} className={`${CARD} grid gap-3 sm:grid-cols-2`}>
                        <legend className="px-1 font-semibold">{t('budget.thingOf', { name: draft.name || preview.text })}</legend>
                        <label className="block text-sm sm:col-span-2">
                            <span className="text-muted">{t('form.name')}</span>
                            <input value={draft.name} onChange={(e) => change(k, { name: e.target.value })} required maxLength={200} className={INPUT} />
                        </label>
                        {me.role === 'PARENT' ? (
                            <label className="block text-sm">
                                <span className="text-muted">{t('thing.owner')}</span>
                                <select
                                    value={draft.owner_id === null ? '' : String(draft.owner_id)}
                                    onChange={(e) => {
                                        const owner = e.target.value ? Number(e.target.value) : null;
                                        const only = draft.visibility === 'ONLY_ME' && owner === null;
                                        change(k, { owner_id: owner, visibility: only ? 'PARENTS' : draft.visibility });
                                    }}
                                    className={`${FIELD} w-full`}
                                >
                                    <option value="">{t('common.household')}</option>
                                    {people.map((p) => (
                                        <option key={p.id} value={String(p.id)}>{p.name}</option>
                                    ))}
                                </select>
                            </label>
                        ) : (
                            // A child's things are their own: nothing to pick
                            <div className="text-sm">
                                <span className="text-muted">{t('thing.owner')}</span>
                                <p className="p-2">{me.name}</p>
                            </div>
                        )}
                        <VisibilityPicker
                            owner={draft.owner_id}
                            viewer={me.id}
                            value={visibilityChoices(draft.owner_id).includes(draft.visibility) ? draft.visibility : 'PARENTS'}
                            onChange={(visibility) => change(k, { visibility })}
                        />
                        <label className="block text-sm">
                            <span className="text-muted">{t('form.price')}</span>
                            <input
                                value={draft.price}
                                onChange={(e) => change(k, { price: e.target.value })}
                                inputMode="decimal"
                                aria-invalid={parsePrice(draft.price) === undefined}
                                className={INPUT}
                            />
                            {parsePrice(draft.price) === undefined && <span className="text-danger">{t('form.priceInvalid')}</span>}
                        </label>
                        <label className="block text-sm">
                            <span className="text-muted">{t('thing.warranty')}</span>
                            <input type="date" value={draft.warranty_until} onChange={(e) => change(k, { warranty_until: e.target.value })} className={INPUT} />
                        </label>
                    </fieldset>
                );
            })}
            {preview.receipts.length > 0 && (
                <section className={`${CARD} space-y-1`}>
                    <h2 className="font-semibold">{t('budget.receipts')}</h2>
                    <p className="text-sm text-muted">{t('budget.receiptsHint')}</p>
                    <ul className="text-sm">
                        {preview.receipts.map((r) => (
                            <li key={r.id}>
                                {r.filename}
                                {!r.copied && <span className="text-muted"> ({t('budget.notCopied')})</span>}
                            </li>
                        ))}
                    </ul>
                </section>
            )}
            <div className="flex justify-end gap-2">
                <Link to="/sachen" className={BUTTON_SECONDARY}>{t('common.cancel')}</Link>
                <button type="submit" disabled={busy || !ready} className={BUTTON}>{t('budget.create')}</button>
            </div>
        </form>
    );
}
