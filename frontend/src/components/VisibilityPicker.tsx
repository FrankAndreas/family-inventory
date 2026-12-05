import { useTranslation } from 'react-i18next';
import { visibilityChoices, type Visibility } from '../thingForm';
import { FIELD } from '../ui';

// Who sees the thing; a Household thing can't be "owner only" (nobody would be left), so that choice isn't offered
export default function VisibilityPicker({
    owner,
    value,
    onChange,
}: {
    owner: number | null;
    value: Visibility;
    onChange: (value: Visibility) => void;
}) {
    const { t } = useTranslation();
    return (
        <label className="block text-sm">
            <span className="text-muted">{t('thing.visibility')}</span>
            <select value={value} onChange={(e) => onChange(e.target.value as Visibility)} className={`${FIELD} w-full`}>
                {visibilityChoices(owner).map((v) => (
                    <option key={v} value={v}>{t(`visibility.${v}`)}</option>
                ))}
            </select>
        </label>
    );
}
