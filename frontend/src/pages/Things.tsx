import { useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Link, useSearchParams } from 'react-router-dom';
import { errorMessage } from '../api';
import ThingRow from '../components/ThingRow';
import { defaultDisposed } from '../budgetImport';
import { fetchThings, type DisposedFilter, type ThingFilter } from '../things';
import type { Person, ThingSummary } from '../types';
import { ERROR, FIELD, INPUT, PAGE } from '../ui';
import { fetchUsers } from '../users';

const DISPOSED: DisposedFilter[] = ['false', 'true', 'all'];

// The list with its filters; they live in the address (?q=&owner=&warranty=running&disposed=), so a search can be
// shared and the back button keeps it
export default function Things() {
    const { t } = useTranslation();
    const [params, setParams] = useSearchParams();
    const disposed = params.get('disposed');
    const ofBooking = Boolean(params.get('budget_transaction') || params.get('budget_asset'));
    // A booking's list shows disposed things too: the budget's count includes them
    const fallback = defaultDisposed(ofBooking);
    const filter: ThingFilter = {
        q: params.get('q') ?? '',
        owner: params.get('owner') ?? '',
        warranty: params.get('warranty') === 'running' ? 'running' : '',
        disposed: DISPOSED.find((d) => d === disposed) ?? fallback,
        budgetTransaction: params.get('budget_transaction') ?? '',
        budgetAsset: params.get('budget_asset') ?? '',
    };
    const [things, setThings] = useState<ThingSummary[] | null>(null);
    const [people, setPeople] = useState<Person[]>([]);
    const [error, setError] = useState<string | null>(null);

    useEffect(() => {
        fetchUsers().then(setPeople).catch(() => {});
    }, []);

    const { q, owner, warranty } = filter;
    const disposedFilter = filter.disposed;
    const { budgetTransaction, budgetAsset } = filter;
    useEffect(() => {
        let current = true;
        fetchThings({ q, owner, warranty, disposed: disposedFilter, budgetTransaction, budgetAsset })
            .then((found) => {
                if (!current) return;
                setThings(found);
                setError(null);
            })
            .catch((e) => current && setError(errorMessage(e)));
        return () => {
            current = false;
        };
    }, [q, owner, warranty, disposedFilter, budgetTransaction, budgetAsset]);

    // Default values stay out of the address
    const change = (key: string, value: string) => {
        const next = new URLSearchParams(params);
        if (value && !(key === 'disposed' && value === fallback)) next.set(key, value);
        else next.delete(key);
        setParams(next, { replace: true });
    };

    return (
        <div className={`${PAGE} space-y-4`}>
            <h1 className="text-xl font-semibold">{t('things.title')}</h1>
            {(budgetTransaction || budgetAsset) && (
                <div className="flex flex-wrap items-center gap-3">
                    <h2 className="font-medium">{t('budget.fromBooking')}</h2>
                    <Link to="/sachen" className="text-accent hover:underline">{t('budget.clearFilter')}</Link>
                </div>
            )}
            <div role="group" aria-label={t('things.filters')} className="grid gap-3 sm:grid-cols-2">
                <label className="block text-sm sm:col-span-2">
                    <span className="text-muted">{t('things.search')}</span>
                    <input type="search" value={filter.q} onChange={(e) => change('q', e.target.value)} className={INPUT} />
                </label>
                <label className="block text-sm">
                    <span className="text-muted">{t('things.owner')}</span>
                    <select value={filter.owner} onChange={(e) => change('owner', e.target.value)} className={`${FIELD} w-full`}>
                        <option value="">{t('things.anyOwner')}</option>
                        <option value="household">{t('common.household')}</option>
                        {people.map((p) => (
                            <option key={p.id} value={String(p.id)}>{p.name}</option>
                        ))}
                    </select>
                </label>
                <label className="block text-sm">
                    <span className="text-muted">{t('things.disposed')}</span>
                    <select value={filter.disposed} onChange={(e) => change('disposed', e.target.value)} className={`${FIELD} w-full`}>
                        <option value="false">{t('things.disposedFalse')}</option>
                        <option value="true">{t('things.disposedTrue')}</option>
                        <option value="all">{t('things.disposedAll')}</option>
                    </select>
                </label>
                <label className="flex items-center gap-2 text-sm sm:col-span-2">
                    <input
                        type="checkbox"
                        checked={filter.warranty === 'running'}
                        onChange={(e) => change('warranty', e.target.checked ? 'running' : '')}
                    />
                    {t('things.warrantyRunning')}
                </label>
            </div>
            {error && <p className={ERROR} role="alert">{error}</p>}
            {!things && !error && <p className="text-muted">{t('common.loading')}</p>}
            {things && (
                <>
                    <p className="text-sm text-muted" role="status">{t('things.count', { count: things.length })}</p>
                    {things.length ? (
                        <ul className="space-y-2">{things.map((x) => <ThingRow key={x.id} thing={x} />)}</ul>
                    ) : (
                        <p className="text-muted">{t('things.empty')}</p>
                    )}
                </>
            )}
        </div>
    );
}
