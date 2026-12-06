import { useEffect, useState, type FormEvent } from 'react';
import { useTranslation } from 'react-i18next';
import { Link, useNavigate } from 'react-router-dom';
import { errorMessage } from '../api';
import ThingRow from '../components/ThingRow';
import { fetchHome } from '../things';
import type { Home as HomeData } from '../types';
import { BUTTON, ERROR, INPUT, PAGE } from '../ui';

export default function Home() {
    const { t } = useTranslation();
    const navigate = useNavigate();
    const [home, setHome] = useState<HomeData | null>(null);
    const [error, setError] = useState<string | null>(null);
    const [q, setQ] = useState('');

    useEffect(() => {
        let current = true;
        fetchHome()
            .then((data) => current && setHome(data))
            .catch((e) => current && setError(errorMessage(e)));
        return () => {
            current = false;
        };
    }, []);

    const search = (e: FormEvent) => {
        e.preventDefault();
        navigate(q.trim() ? `/sachen?q=${encodeURIComponent(q.trim())}` : '/sachen');
    };

    return (
        <div className={`${PAGE} space-y-6`}>
            <div className="flex items-center gap-2">
                <form role="search" onSubmit={search} className="flex flex-1 gap-2">
                    <input
                        type="search"
                        value={q}
                        onChange={(e) => setQ(e.target.value)}
                        aria-label={t('home.searchLabel')}
                        placeholder={t('home.searchPlaceholder')}
                        className={INPUT}
                    />
                    <button type="submit" className={BUTTON}>{t('home.search')}</button>
                </form>
                <Link to="/neu" className={BUTTON} aria-label={t('home.add')} title={t('home.add')}>+</Link>
            </div>
            {error && <p className={ERROR} role="alert">{error}</p>}
            {!home && !error && <p className="text-muted">{t('common.loading')}</p>}
            {home && (
                <>
                    <section aria-labelledby="ending" className="space-y-2">
                        <h2 id="ending" className="text-lg font-semibold">{t('home.endingSoon', { count: home.ending_soon.length })}</h2>
                        {home.ending_soon.length ? (
                            <ul className="space-y-2">{home.ending_soon.map((x) => <ThingRow key={x.id} thing={x} />)}</ul>
                        ) : (
                            <p className="text-muted">{t('home.nothingEndingSoon')}</p>
                        )}
                    </section>
                    <section aria-labelledby="recent" className="space-y-2">
                        <h2 id="recent" className="text-lg font-semibold">{t('home.recent')}</h2>
                        {home.recent.length ? (
                            <ul className="space-y-2">{home.recent.map((x) => <ThingRow key={x.id} thing={x} />)}</ul>
                        ) : (
                            <p className="text-muted">{t('home.nothingYet')}</p>
                        )}
                        <Link to="/sachen" className="inline-block text-accent hover:underline">{t('home.all')}</Link>
                    </section>
                </>
            )}
        </div>
    );
}
