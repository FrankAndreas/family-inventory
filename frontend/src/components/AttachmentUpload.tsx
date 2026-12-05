import { useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { errorMessage } from '../api';
import type { AttachmentKind } from '../types';
import { BUTTON_SECONDARY, ERROR, FIELD } from '../ui';

// image/*: on a phone the browser offers the camera as well as the gallery (capture is not forced)
const ACCEPT = 'image/*,application/pdf';

const isPdf = (file: File) => file.type === 'application/pdf' || /\.pdf$/i.test(file.name);

// Choose a kind and a file; onAdd takes it (uploads it, or keeps it until the new thing is saved). `kinds` leaves out
// receipts and warranty cards from outside
export default function AttachmentUpload({
    kinds,
    onAdd,
}: {
    kinds: AttachmentKind[];
    onAdd: (file: File, kind: AttachmentKind) => Promise<void> | void;
}) {
    const { t } = useTranslation();
    const [kind, setKind] = useState<AttachmentKind>('PHOTO');
    const [busy, setBusy] = useState(false);
    const [error, setError] = useState<string | null>(null);
    const input = useRef<HTMLInputElement>(null);

    const pick = async (files: FileList | null) => {
        if (!files?.length) return;
        setBusy(true);
        setError(null);
        try {
            // A PDF is never a photo (the backend refuses it): left on "Photos", it goes in as a manual
            for (const file of Array.from(files)) {
                const fileKind = kind === 'PHOTO' && isPdf(file) && kinds.includes('MANUAL') ? 'MANUAL' : kind;
                await onAdd(file, fileKind);
            }
        } catch (e) {
            setError(errorMessage(e));
        } finally {
            setBusy(false);
            if (input.current) input.current.value = '';
        }
    };

    return (
        <div className="space-y-2">
            <div className="flex flex-wrap items-end gap-3">
                <label className="block text-sm">
                    <span className="text-muted">{t('attach.kind')}</span>
                    <select value={kind} onChange={(e) => setKind(e.target.value as AttachmentKind)} className={`${FIELD} block`}>
                        {kinds.map((k) => (
                            <option key={k} value={k}>{t(`kinds.${k}`)}</option>
                        ))}
                    </select>
                </label>
                <button type="button" disabled={busy} onClick={() => input.current?.click()} className={BUTTON_SECONDARY}>
                    {busy ? t('attach.uploading') : t('attach.add')}
                </button>
                <input
                    ref={input}
                    type="file"
                    accept={ACCEPT}
                    multiple
                    hidden
                    aria-label={t('attach.file')}
                    onChange={(e) => void pick(e.target.files)}
                />
            </div>
            {error && <p className={ERROR} role="alert">{error}</p>}
        </div>
    );
}
