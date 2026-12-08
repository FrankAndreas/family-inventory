import { useEffect, useState, type FormEvent } from 'react';
import { useTranslation } from 'react-i18next';
import { Link, useLocation, useNavigate, useParams } from 'react-router-dom';
import { errorMessage } from '../api';
import { useAuth } from '../AuthContext';
import AttachmentUpload from '../components/AttachmentUpload';
import AuthImage from '../components/AuthImage';
import FieldsEditor from '../components/FieldsEditor';
import VisibilityPicker from '../components/VisibilityPicker';
import {
    changeAttachmentKind,
    createThing,
    deleteAttachment,
    fetchThing,
    thumbnailPath,
    updateThing,
    uploadAttachment,
} from '../things';
import { defaultWarranty, emptyForm, fromThing, parsePrice, toNew, toPatch, type ThingForm } from '../thingForm';
import type { AttachmentKind, Person, Thing, User } from '../types';
import { BUTTON, BUTTON_DANGER, BUTTON_SECONDARY, CARD, ERROR, FIELD, INPUT, PAGE } from '../ui';
import { fetchUsers } from '../users';

const ALL_KINDS: AttachmentKind[] = ['PHOTO', 'MANUAL', 'RECEIPT', 'WARRANTY', 'OTHER'];
const RECEIPT_KINDS: AttachmentKind[] = ['RECEIPT', 'WARRANTY'];

// A new key per thing: the form starts fresh when the address changes
export default function ThingEdit() {
    const { id } = useParams();
    return <ThingEditBody key={id ?? 'new'} id={id} />;
}

function ThingEditBody({ id }: { id: string | undefined }) {
    const { user } = useAuth();
    const { t } = useTranslation();
    const [original, setOriginal] = useState<Thing | null>(null);
    const [loadError, setLoadError] = useState<string | null>(null);

    useEffect(() => {
        if (!id) return;
        let current = true;
        fetchThing(id)
            .then((found) => current && setOriginal(found))
            .catch((e) => current && setLoadError(errorMessage(e)));
        return () => {
            current = false;
        };
    }, [id]);

    if (!user) return null;
    if (loadError) {
        return (
            <div className={`${PAGE} space-y-3`}>
                <p className={ERROR} role="alert">{loadError}</p>
                <Link to="/sachen" className="text-accent hover:underline">{t('common.backToList')}</Link>
            </div>
        );
    }
    if (id && !original) return <p className="text-muted">{t('common.loading')}</p>;
    return <ThingFormView me={user} original={original} onReload={setOriginal} />;
}

function ThingFormView({ me, original, onReload }: { me: User; original: Thing | null; onReload: (thing: Thing) => void }) {
    const { t } = useTranslation();
    const navigate = useNavigate();
    const location = useLocation();
    const isParent = me.role === 'PARENT';
    const [form, setForm] = useState<ThingForm>(() =>
        original ? fromThing(original) : emptyForm(isParent ? null : me.id),
    );
    const [people, setPeople] = useState<Person[]>([]);
    const [pending, setPending] = useState<{ file: File; kind: AttachmentKind }[]>([]);
    const [busy, setBusy] = useState(false);
    // Left by a save that created the thing but could not upload every file
    const [error, setError] = useState<string | null>((location.state as { error?: string } | null)?.error ?? null);

    useEffect(() => {
        fetchUsers().then(setPeople).catch(() => {});
    }, []);

    // Who can't see the price (outside, a child on a gift) neither sees nor sends it
    const showPrice = !me.outside && !original?.price_hidden;
    const kinds = me.outside ? ALL_KINDS.filter((k) => !RECEIPT_KINDS.includes(k)) : ALL_KINDS;
    const priceInvalid = showPrice && parsePrice(form.price) === undefined;
    const set = <K extends keyof ThingForm>(key: K, value: ThingForm[K]) => setForm((f) => ({ ...f, [key]: value }));

    const setOwner = (owner: number | null) =>
        setForm((f) => ({ ...f, owner_id: owner, visibility: owner === null && f.visibility === 'ONLY_ME' ? 'PARENTS' : f.visibility }));

    // The warranty follows the purchase date (+24 months) until it is set by hand
    const setPurchase = (day: string) =>
        setForm((f) => {
            const follows = !f.warranty_until || f.warranty_until === defaultWarranty(f.purchase_date);
            return { ...f, purchase_date: day, warranty_until: follows ? defaultWarranty(day) : f.warranty_until };
        });

    // "Owner only" on someone else's thing: after saving, its page is no longer the editor's to see
    const goesOutOfSight = form.visibility === 'ONLY_ME' && form.owner_id !== me.id;
    const save = async (e: FormEvent) => {
        e.preventDefault();
        if (priceInvalid) return;
        setBusy(true);
        setError(null);
        try {
            if (original) {
                const patch = toPatch(original, form);
                if (Object.keys(patch).length) await updateThing(original.id, patch);
                navigate(goesOutOfSight ? '/sachen' : `/sachen/${original.id}`);
                return;
            }
            // Files for someone else's owner-only thing: made visible to the parents first, so the files can still
            // be added, and only then made the owner's (issue #2)
            const hideAfter = goesOutOfSight && pending.length > 0;
            const first = hideAfter ? { ...form, visibility: 'PARENTS' as const } : form;
            const made = await createThing(toNew(first, showPrice, isParent));
            let failed = 0;
            let lastError = '';
            for (const { file, kind } of pending) {
                try {
                    await uploadAttachment(made.id, file, kind);
                } catch (err) {
                    failed += 1;
                    lastError = errorMessage(err);
                }
            }
            if (hideAfter && !failed) await updateThing(made.id, { visibility: 'ONLY_ME' });
            if (goesOutOfSight && !failed) {
                navigate('/sachen');
            } else if (failed) {
                // The thing exists now: go on to its edit page, where the files can be added again. Someone else's
                // owner-only thing stays visible to the parents until then
                const still = hideAfter ? ` ${t('attach.stillVisible')}` : '';
                navigate(`/sachen/${made.id}/bearbeiten`, {
                    replace: true,
                    state: { error: `${t('attach.someFailed', { count: failed })} ${lastError}${still}` },
                });
            } else {
                navigate(`/sachen/${made.id}`);
            }
        } catch (err) {
            setError(errorMessage(err));
            setBusy(false);
        }
    };

    // Files of an existing thing change at once (a deleted one waits in the bin); the thing is read again after
    const reload = async (afterChange?: (fresh: Thing) => void) => {
        if (!original) return;
        const fresh = await fetchThing(original.id);
        onReload(fresh);
        afterChange?.(fresh);
    };
    const addFile = async (file: File, kind: AttachmentKind) => {
        if (original) {
            await uploadAttachment(original.id, file, kind);
            await reload();
        } else {
            setPending((p) => [...p, { file, kind }]);
        }
    };
    const act = async (action: () => Promise<unknown>, afterChange?: (fresh: Thing) => void) => {
        setError(null);
        try {
            await action();
            await reload(afterChange);
        } catch (err) {
            setError(errorMessage(err));
        }
    };

    const text = (key: 'name' | 'manufacturer' | 'model' | 'shop' | 'location', label: string, extra?: { required?: boolean; max?: number }) => (
        <label className="block text-sm">
            <span className="text-muted">{label}</span>
            <input
                value={form[key]}
                onChange={(e) => set(key, e.target.value)}
                required={extra?.required}
                maxLength={extra?.max ?? 200}
                className={INPUT}
            />
        </label>
    );

    const ownerOptions = people.some((p) => p.id === form.owner_id) || form.owner_id === null ? null : form.owner_id;

    return (
        <form onSubmit={save} className={`${PAGE} space-y-4`}>
            <h1 className="text-xl font-semibold">{original ? t('form.titleEdit') : t('form.titleNew')}</h1>
            {error && <p className={ERROR} role="alert">{error}</p>}
            <div className={`${CARD} grid gap-3 sm:grid-cols-2`}>
                <div className="sm:col-span-2">{text('name', t('form.name'), { required: true, max: 200 })}</div>
                {text('manufacturer', t('thing.manufacturer'))}
                {text('model', t('thing.model'))}
                {text('location', t('thing.location'))}
                {text('shop', t('thing.shop'))}
                {isParent ? (
                    <label className="block text-sm">
                        <span className="text-muted">{t('thing.owner')}</span>
                        <select
                            value={form.owner_id === null ? '' : String(form.owner_id)}
                            onChange={(e) => setOwner(e.target.value ? Number(e.target.value) : null)}
                            className={`${FIELD} w-full`}
                        >
                            <option value="">{t('common.household')}</option>
                            {ownerOptions !== null && <option value={ownerOptions}>{t('common.removed')}</option>}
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
                <VisibilityPicker owner={form.owner_id} viewer={me.id} value={form.visibility} onChange={(v) => set('visibility', v)} />
                <label className="block text-sm">
                    <span className="text-muted">{t('thing.purchaseDate')}</span>
                    <input type="date" value={form.purchase_date} onChange={(e) => setPurchase(e.target.value)} className={INPUT} />
                </label>
                <label className="block text-sm">
                    <span className="text-muted">{t('thing.warranty')}</span>
                    <input type="date" value={form.warranty_until} onChange={(e) => set('warranty_until', e.target.value)} className={INPUT} />
                </label>
                {showPrice ? (
                    <>
                        <label className="block text-sm">
                            <span className="text-muted">{t('form.price')}</span>
                            <input
                                value={form.price}
                                onChange={(e) => set('price', e.target.value)}
                                inputMode="decimal"
                                aria-invalid={priceInvalid}
                                className={INPUT}
                            />
                            {priceInvalid && <span className="text-danger">{t('form.priceInvalid')}</span>}
                        </label>
                        {isParent && (
                            <label className="flex items-center gap-2 self-end pb-2 text-sm">
                                <input type="checkbox" checked={form.price_public} onChange={(e) => set('price_public', e.target.checked)} />
                                {t('form.pricePublic')}
                            </label>
                        )}
                    </>
                ) : (
                    <p className="text-sm text-muted sm:col-span-2">{t(me.outside ? 'form.homeOnly' : 'form.priceNotYours')}</p>
                )}
            </div>
            <section className={`${CARD} space-y-2`}>
                <h2 className="font-semibold">{t('thing.fields')}</h2>
                <FieldsEditor rows={form.fields} onChange={(rows) => set('fields', rows)} />
            </section>
            <label className={`${CARD} block text-sm`}>
                <span className="font-semibold">{t('thing.notes')}</span>
                <textarea
                    value={form.notes}
                    onChange={(e) => set('notes', e.target.value)}
                    rows={5}
                    maxLength={10_000}
                    className={`${INPUT} mt-1`}
                />
            </label>
            <section className={`${CARD} space-y-3`}>
                <h2 className="font-semibold">{t('thing.attachments')}</h2>
                {me.outside && <p className="text-sm text-muted">{t('form.homeOnlyFiles')}</p>}
                {original && original.attachments.length > 0 && (
                    <ul className="space-y-2">
                        {original.attachments.map((file) => (
                            <li key={file.id} className="flex flex-wrap items-center gap-3">
                                {file.has_thumbnail ? (
                                    <AuthImage src={thumbnailPath(file.id)} alt="" className="h-14 w-14 rounded-lg object-cover" />
                                ) : (
                                    <span className="flex h-14 w-14 items-center justify-center rounded-lg bg-hover text-xl" aria-hidden>📄</span>
                                )}
                                <span className="min-w-0 flex-1 truncate text-sm">{file.filename}</span>
                                <select
                                    value={file.kind}
                                    aria-label={t('attach.kind')}
                                    onChange={(e) =>
                                        void act(
                                            () => changeAttachmentKind(file.id, e.target.value as AttachmentKind),
                                            // A cover that is no longer a photo stops being the cover (backend)
                                            (fresh) => setForm((f) => (f.cover_id === file.id ? { ...f, cover_id: fresh.cover_id } : f)),
                                        )
                                    }
                                    className={FIELD}
                                >
                                    {kinds.concat(kinds.includes(file.kind) ? [] : [file.kind]).map((k) => (
                                        <option key={k} value={k}>{t(`kinds.${k}`)}</option>
                                    ))}
                                </select>
                                {file.kind === 'PHOTO' && (
                                    form.cover_id === file.id ? (
                                        <span className="text-sm text-accent">{t('attach.isCover')}</span>
                                    ) : (
                                        <button type="button" onClick={() => set('cover_id', file.id)} className={BUTTON_SECONDARY}>
                                            {t('attach.setCover')}
                                        </button>
                                    )
                                )}
                                <button
                                    type="button"
                                    onClick={() =>
                                        void act(
                                            () => deleteAttachment(file.id),
                                            (fresh) => setForm((f) => (f.cover_id === file.id ? { ...f, cover_id: fresh.cover_id } : f)),
                                        )
                                    }
                                    aria-label={t('attach.remove', { name: file.filename })}
                                    className={BUTTON_DANGER}
                                >
                                    {t('common.delete')}
                                </button>
                            </li>
                        ))}
                    </ul>
                )}
                {pending.length > 0 && (
                    <ul className="space-y-1 text-sm">
                        {pending.map((p, i) => (
                            <li key={i} className="flex items-center gap-2">
                                <span className="min-w-0 flex-1 truncate">{p.file.name} · {t(`kinds.${p.kind}`)}</span>
                                <button
                                    type="button"
                                    onClick={() => setPending((all) => all.filter((_, at) => at !== i))}
                                    aria-label={t('attach.dropPending', { name: p.file.name })}
                                    className={BUTTON_SECONDARY}
                                >
                                    ✕
                                </button>
                            </li>
                        ))}
                    </ul>
                )}
                <AttachmentUpload kinds={kinds} onAdd={addFile} />
                {!original && <p className="text-sm text-muted">{t('attach.afterSave')}</p>}
            </section>
            <div className="flex justify-end gap-2">
                <Link to={original ? `/sachen/${original.id}` : '/sachen'} className={BUTTON_SECONDARY}>{t('common.cancel')}</Link>
                <button type="submit" disabled={busy || priceInvalid} className={BUTTON}>{t('common.save')}</button>
            </div>
        </form>
    );
}
