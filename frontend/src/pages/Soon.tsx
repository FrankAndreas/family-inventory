import { useTranslation } from 'react-i18next';
import { CARD, PAGE } from '../ui';

// The page behind "+" until the form exists
export default function Soon() {
    const { t } = useTranslation();
    return (
        <div className={PAGE}>
            <div className={`${CARD} space-y-2`}>
                <h1 className="text-xl font-semibold">{t('soon.title')}</h1>
                <p className="text-muted">{t('soon.text')}</p>
            </div>
        </div>
    );
}
