import { useTranslation } from 'react-i18next';
import type { FieldRow } from '../thingForm';
import { BUTTON_SECONDARY, INPUT } from '../ui';

// The thing's own details ("Seriennummer": "SN-0042"): rows of label and value
export default function FieldsEditor({ rows, onChange }: { rows: FieldRow[]; onChange: (rows: FieldRow[]) => void }) {
    const { t } = useTranslation();
    const set = (i: number, key: keyof FieldRow, value: string) =>
        onChange(rows.map((row, at) => (at === i ? { ...row, [key]: value } : row)));
    return (
        <div className="space-y-2">
            {rows.map((row, i) => (
                <div key={i} className="flex gap-2">
                    <input
                        value={row.label}
                        onChange={(e) => set(i, 'label', e.target.value)}
                        aria-label={t('form.fieldLabel')}
                        placeholder={t('form.fieldLabel')}
                        maxLength={100}
                        className={INPUT}
                    />
                    <input
                        value={row.value}
                        onChange={(e) => set(i, 'value', e.target.value)}
                        aria-label={t('form.fieldValue')}
                        placeholder={t('form.fieldValue')}
                        maxLength={500}
                        className={INPUT}
                    />
                    <button
                        type="button"
                        onClick={() => onChange(rows.filter((_, at) => at !== i))}
                        aria-label={t('form.removeField')}
                        title={t('form.removeField')}
                        className={BUTTON_SECONDARY}
                    >
                        ✕
                    </button>
                </div>
            ))}
            <button type="button" onClick={() => onChange([...rows, { label: '', value: '' }])} className={BUTTON_SECONDARY}>
                {t('form.addField')}
            </button>
        </div>
    );
}
