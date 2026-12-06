import { useState, type FormEvent } from 'react';
import { useTranslation } from 'react-i18next';
import { errorMessage } from '../api';
import { todayString } from '../format';
import { disposeThing } from '../things';
import type { Thing } from '../types';
import { BUTTON, BUTTON_SECONDARY, ERROR, INPUT } from '../ui';
import Modal from './Modal';

// "Gone from the household": a day (today), and optionally the manuals and photos go to the bin (receipts stay)
export default function DisposeDialog({ thing, onDone, onClose }: { thing: Thing; onDone: (thing: Thing) => void; onClose: () => void }) {
    const { t } = useTranslation();
    const [day, setDay] = useState(todayString());
    const [remove, setRemove] = useState(false);
    const [busy, setBusy] = useState(false);
    const [error, setError] = useState<string | null>(null);

    const submit = async (e: FormEvent) => {
        e.preventDefault();
        setBusy(true);
        setError(null);
        try {
            onDone(await disposeThing(thing.id, day, remove));
        } catch (err) {
            setError(errorMessage(err));
            setBusy(false);
        }
    };

    return (
        <Modal
            label={t('dispose.title')}
            onClose={onClose}
            onSubmit={submit}
            overlayClassName="fixed inset-0 z-30 flex items-center justify-center bg-page/80 backdrop-blur-sm p-4"
            className="glass-card w-full max-w-md space-y-4 p-5"
        >
            <h2 className="text-lg font-semibold">{t('dispose.title')}</h2>
            <label className="block text-sm">
                <span className="text-muted">{t('thing.disposedOn')}</span>
                <input type="date" required value={day} onChange={(e) => setDay(e.target.value)} className={INPUT} data-autofocus />
            </label>
            <label className="flex items-center gap-2 text-sm">
                <input type="checkbox" checked={remove} onChange={(e) => setRemove(e.target.checked)} />
                {t('dispose.removeFiles')}
            </label>
            <p className="text-sm text-muted">{t('dispose.hint')}</p>
            {error && <p className={ERROR} role="alert">{error}</p>}
            <div className="flex justify-end gap-2">
                <button type="button" onClick={onClose} className={BUTTON_SECONDARY}>{t('common.cancel')}</button>
                <button type="submit" disabled={busy || !day} className={BUTTON}>{t('dispose.confirm')}</button>
            </div>
        </Modal>
    );
}
