import { useTranslation } from 'react-i18next';
import { daysLeft, status, type WarrantyStatus } from '../warranty';

const LOOK: Record<WarrantyStatus, string> = {
    none: 'text-muted',
    running: 'bg-success/20 text-ink',
    soon: 'bg-warning/20 text-ink',
    ended: 'bg-danger/20 text-ink',
};

// The state of a warranty in words, and for a running one the days left
export default function WarrantyBadge({ until, withDays = false }: { until: string | null; withDays?: boolean }) {
    const { t } = useTranslation();
    const today = new Date();
    const state = status(until, today);
    const left = until ? daysLeft(until, today) : 0;
    const days = withDays && state !== 'none' && state !== 'ended' ? (left === 0 ? t('warranty.lastDay') : t('warranty.daysLeft', { count: left })) : null;
    return (
        <span className={`inline-block rounded-full px-2 py-0.5 text-xs ${LOOK[state]}`}>
            {t(`warranty.${state}`)}
            {days ? ` · ${days}` : ''}
        </span>
    );
}
