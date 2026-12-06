import { useCallback, useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Link } from 'react-router-dom';
import { errorMessage } from '../api';
import { formatMoment } from '../format';
import { fetchBin, restoreAttachment, restoreThing, type Bin as BinContent } from '../things';
import { BUTTON_SECONDARY, CARD, ERROR, PAGE } from '../ui';

// What was deleted stays 30 days and can come back; only what the person could see and change shows here
export default function Bin() {
    const { t } = useTranslation();
    const [bin, setBin] = useState<BinContent | null>(null);
    const [error, setError] = useState<string | null>(null);

    const load = useCallback(async () => {
        try {
            setBin(await fetchBin());
        } catch (e) {
            setError(errorMessage(e));
        }
    }, []);
    useEffect(() => {
        // eslint-disable-next-line react-hooks/set-state-in-effect -- loads on opening; setState comes after the answer
        void load();
    }, [load]);

    const restore = async (action: () => Promise<unknown>) => {
        setError(null);
        try {
            await action();
            await load();
        } catch (e) {
            setError(errorMessage(e));
        }
    };

    return (
        <div className={`${PAGE} space-y-4`}>
            <h1 className="text-xl font-semibold">{t('bin.title')}</h1>
            <p className="text-sm text-muted">{t('bin.hint')}</p>
            {error && <p className={ERROR} role="alert">{error}</p>}
            {!bin && !error && <p className="text-muted">{t('common.loading')}</p>}
            {bin && !bin.things.length && !bin.attachments.length && <p className="text-muted">{t('bin.empty')}</p>}
            {bin && bin.things.length > 0 && (
                <section className="space-y-2">
                    <h2 className="font-semibold">{t('bin.things')}</h2>
                    <ul className="space-y-2">
                        {bin.things.map((thing) => (
                            <li key={thing.id} className={`${CARD} flex flex-wrap items-center gap-3 !p-3`}>
                                <span className="min-w-0 flex-1">
                                    <span className="block truncate font-medium">{thing.name}</span>
                                    <span className="block text-sm text-muted">{t('bin.purgeOn', { date: formatMoment(thing.purge_on) })}</span>
                                </span>
                                <button
                                    type="button"
                                    onClick={() => void restore(() => restoreThing(thing.id))}
                                    aria-label={t('bin.restoreName', { name: thing.name })}
                                    className={BUTTON_SECONDARY}
                                >
                                    {t('bin.restore')}
                                </button>
                            </li>
                        ))}
                    </ul>
                </section>
            )}
            {bin && bin.attachments.length > 0 && (
                <section className="space-y-2">
                    <h2 className="font-semibold">{t('bin.files')}</h2>
                    <ul className="space-y-2">
                        {bin.attachments.map((file) => (
                            <li key={file.id} className={`${CARD} flex flex-wrap items-center gap-3 !p-3`}>
                                <span className="min-w-0 flex-1">
                                    <span className="block truncate font-medium">{file.filename}</span>
                                    <span className="block text-sm text-muted">
                                        <Link to={`/sachen/${file.thing_id}`} className="text-accent hover:underline">{file.thing_name}</Link>
                                        {' · '}
                                        {t(`kinds.${file.kind}`)}
                                        {' · '}
                                        {t('bin.purgeOn', { date: formatMoment(file.purge_on) })}
                                    </span>
                                </span>
                                <button
                                    type="button"
                                    onClick={() => void restore(() => restoreAttachment(file.id))}
                                    aria-label={t('bin.restoreName', { name: file.filename })}
                                    className={BUTTON_SECONDARY}
                                >
                                    {t('bin.restore')}
                                </button>
                            </li>
                        ))}
                    </ul>
                </section>
            )}
        </div>
    );
}
