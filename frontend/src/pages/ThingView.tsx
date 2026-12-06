import { useEffect, useState, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { Link, useNavigate, useParams } from 'react-router-dom';
import { errorMessage } from '../api';
import { useAuth } from '../AuthContext';
import AuthImage from '../components/AuthImage';
import DisposeDialog from '../components/DisposeDialog';
import Notes from '../components/Notes';
import WarrantyBadge from '../components/WarrantyBadge';
import { formatDate, formatPrice } from '../format';
import { attachmentPath, deleteThing, downloadAttachment, fetchBudgetLink, fetchThing, thumbnailPath, updateThing } from '../things';
import type { Attachment, AttachmentKind, Thing } from '../types';
import { BUTTON, BUTTON_DANGER, BUTTON_SECONDARY, CARD, ERROR, PAGE } from '../ui';

const KINDS: AttachmentKind[] = ['PHOTO', 'MANUAL', 'RECEIPT', 'WARRANTY', 'OTHER'];

function Fact({ label, children }: { label: string; children: ReactNode }) {
    return (
        <div className="flex gap-3 py-1">
            <dt className="w-32 shrink-0 text-muted">{label}</dt>
            <dd className="min-w-0 break-words">{children}</dd>
        </div>
    );
}

const sizeInKb = (file: Attachment) => Math.max(1, Math.round(file.size / 1024));

function Files({ kind, files }: { kind: AttachmentKind; files: Attachment[] }) {
    const { t } = useTranslation();
    const [error, setError] = useState<string | null>(null);
    if (!files.length) return null;
    return (
        <section className="space-y-2">
            <h3 className="font-medium">{t(`kinds.${kind}`)}</h3>
            {error && <p className={ERROR} role="alert">{error}</p>}
            <ul className="flex flex-wrap gap-3">
                {files.map((file) => (
                    <li key={file.id}>
                        <button
                            type="button"
                            onClick={() => downloadAttachment(file.id, file.filename).catch((e) => setError(errorMessage(e)))}
                            // The visible text (name and size) is part of the accessible name (WCAG 2.5.3)
                            aria-label={t('thing.download', { name: `${file.filename} ${t('thing.size', { kb: sizeInKb(file) })}` })}
                            className="flex w-28 flex-col items-center gap-1 rounded-lg p-1 text-center text-xs hover:bg-hover"
                        >
                            {file.has_thumbnail ? (
                                <AuthImage src={thumbnailPath(file.id)} alt="" className="h-20 w-20 rounded-lg object-cover" />
                            ) : (
                                <span className="flex h-20 w-20 items-center justify-center rounded-lg bg-hover text-2xl" aria-hidden>📄</span>
                            )}
                            <span className="w-full truncate">{file.filename}</span>
                            {' '}
                            <span className="text-muted">{t('thing.size', { kb: sizeInKb(file) })}</span>
                        </button>
                    </li>
                ))}
            </ul>
        </section>
    );
}

// A new key per thing: the page starts empty when the address changes to another thing
export default function ThingView() {
    const { id } = useParams();
    return <ThingBody key={id} id={id ?? ''} />;
}

function ThingBody({ id }: { id: string }) {
    const { t } = useTranslation();
    const [thing, setThing] = useState<Thing | null>(null);
    const [error, setError] = useState<string | null>(null);
    const [actionError, setActionError] = useState<string | null>(null);
    const [disposing, setDisposing] = useState(false);
    const { user } = useAuth();
    const navigate = useNavigate();
    const [budgetUrl, setBudgetUrl] = useState<string | null>(null);

    useEffect(() => {
        let current = true;
        fetchThing(id)
            .then((found) => current && setThing(found))
            .catch((e) => current && setError(errorMessage(e)));
        return () => {
            current = false;
        };
    }, [id]);

    // The budget confirms the link with the parent's own login; on any failure no link is shown
    const wantsBudgetLink = thing?.budget_linked && user?.role === 'PARENT' && !user.outside;
    useEffect(() => {
        if (!wantsBudgetLink) return;
        let current = true;
        fetchBudgetLink(id)
            .then((url) => current && setBudgetUrl(url))
            .catch(() => {});
        return () => {
            current = false;
        };
    }, [id, wantsBudgetLink]);

    const back = <Link to="/sachen" className="text-accent hover:underline">{t('common.backToList')}</Link>;
    if (error) {
        return (
            <div className={`${PAGE} space-y-3`}>
                <p className={ERROR} role="alert">{error}</p>
                {back}
            </div>
        );
    }
    if (!thing) return <p className="text-muted">{t('common.loading')}</p>;

    const owner = thing.owner_removed ? t('common.removed') : (thing.owner_name ?? t('common.household'));
    const what = [thing.manufacturer, thing.model].filter(Boolean).join(' ');
    // Parents change everything they see; a child their own things (the backend decides again)
    const canChange = user?.role === 'PARENT' || (user != null && thing.owner_id === user.id);
    const remove = async () => {
        if (!confirm(t('thing.confirmDelete'))) return;
        setActionError(null);
        try {
            await deleteThing(thing.id);
            navigate('/sachen');
        } catch (e) {
            setActionError(errorMessage(e));
        }
    };
    // Back in the household; files deleted at disposal stay in the bin (said under the button)
    const bringBack = async () => {
        setActionError(null);
        try {
            setThing(await updateThing(thing.id, { disposed_on: null }));
        } catch (e) {
            setActionError(errorMessage(e));
        }
    };
    const byKind = (kind: AttachmentKind) => thing.attachments.filter((a) => a.kind === kind);

    return (
        <article className={`${PAGE} space-y-4`}>
            {back}
            {thing.cover_id && (
                <AuthImage
                    src={attachmentPath(thing.cover_id)}
                    alt={t('thing.cover', { name: thing.name })}
                    className="max-h-80 w-full rounded-xl object-contain"
                />
            )}
            <header className="space-y-1">
                <h1 className="text-2xl font-semibold">{thing.name}</h1>
                {what && <p className="text-muted">{what}</p>}
                {thing.disposed_on ? (
                    <p className="text-sm text-muted">{t('thing.disposedOn')} {formatDate(thing.disposed_on)}</p>
                ) : (
                    <WarrantyBadge until={thing.warranty_until} withDays />
                )}
            </header>
            {canChange && (
                <div className="flex flex-wrap gap-2">
                    <Link to={`/sachen/${thing.id}/bearbeiten`} className={BUTTON}>{t('common.edit')}</Link>
                    {thing.disposed_on ? (
                        <button type="button" onClick={() => void bringBack()} className={BUTTON_SECONDARY}>{t('dispose.undo')}</button>
                    ) : (
                        <button type="button" onClick={() => setDisposing(true)} className={BUTTON_SECONDARY}>{t('dispose.button')}</button>
                    )}
                    <button type="button" onClick={() => void remove()} className={BUTTON_DANGER}>{t('common.delete')}</button>
                </div>
            )}
            {budgetUrl && wantsBudgetLink && (
                <p>
                    <a href={budgetUrl} target="_blank" rel="noopener noreferrer" className="text-accent hover:underline">
                        {t('budget.openInBudget')}
                    </a>
                </p>
            )}
            {canChange && thing.disposed_on && <p className="text-sm text-muted">{t('dispose.undoHint')}</p>}
            {actionError && <p className={ERROR} role="alert">{actionError}</p>}
            {disposing && (
                <DisposeDialog
                    thing={thing}
                    onClose={() => setDisposing(false)}
                    onDone={() => {
                        setDisposing(false);
                        // Photos and manuals may have gone to the bin: read the thing again
                        fetchThing(id).then(setThing).catch((e) => setActionError(errorMessage(e)));
                    }}
                />
            )}
            <div className={CARD}>
                <dl>
                    <Fact label={t('thing.owner')}>{owner}</Fact>
                    <Fact label={t('thing.visibility')}>{t(`visibility.${thing.visibility}`)}</Fact>
                    {thing.location && <Fact label={t('thing.location')}>{thing.location}</Fact>}
                    {thing.shop && <Fact label={t('thing.shop')}>{thing.shop}</Fact>}
                    {thing.purchase_date && <Fact label={t('thing.purchaseDate')}>{formatDate(thing.purchase_date)}</Fact>}
                    {thing.price_cents != null && <Fact label={t('thing.price')}>{formatPrice(thing.price_cents)}</Fact>}
                    {thing.warranty_until && <Fact label={t('thing.warranty')}>{formatDate(thing.warranty_until)}</Fact>}
                </dl>
            </div>
            {thing.fields.length > 0 && (
                <section className={`${CARD} space-y-1`}>
                    <h2 className="font-semibold">{t('thing.fields')}</h2>
                    <dl>
                        {thing.fields.map((f, i) => (
                            <Fact key={i} label={f.label}>{f.value}</Fact>
                        ))}
                    </dl>
                </section>
            )}
            {thing.notes && (
                <section className={`${CARD} space-y-1`}>
                    <h2 className="font-semibold">{t('thing.notes')}</h2>
                    <Notes text={thing.notes} />
                </section>
            )}
            {(thing.attachments.length > 0 || thing.receipts_hidden > 0) && (
                <section className={`${CARD} space-y-3`}>
                    <h2 className="font-semibold">{t('thing.attachments')}</h2>
                    {KINDS.map((kind) => (
                        <Files key={kind} kind={kind} files={byKind(kind)} />
                    ))}
                    {thing.receipts_hidden > 0 && (
                        <p className="text-sm text-muted">{t('thing.receiptsHidden', { count: thing.receipts_hidden })}</p>
                    )}
                </section>
            )}
        </article>
    );
}
