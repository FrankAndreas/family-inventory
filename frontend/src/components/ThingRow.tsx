import { useTranslation } from 'react-i18next';
import { Link } from 'react-router-dom';
import { thumbnailPath } from '../things';
import type { ThingSummary } from '../types';
import { CARD } from '../ui';
import AuthImage from './AuthImage';
import WarrantyBadge from './WarrantyBadge';

// A line in a list: cover, name, what and whose, the warranty
export default function ThingRow({ thing }: { thing: ThingSummary }) {
    const { t } = useTranslation();
    const what = [thing.manufacturer, thing.model].filter(Boolean).join(' ');
    return (
        <li>
            <Link to={`/sachen/${thing.id}`} className={`${CARD} flex items-center gap-3 !p-3 hover:bg-hover`}>
                {thing.cover_id ? (
                    <AuthImage src={thumbnailPath(thing.cover_id)} alt="" className="h-14 w-14 shrink-0 rounded-lg object-cover" />
                ) : (
                    <div className="h-14 w-14 shrink-0 rounded-lg bg-hover" aria-hidden />
                )}
                <span className="min-w-0 flex-1">
                    <span className="block truncate font-medium">{thing.name}</span>
                    <span className="block truncate text-sm text-muted">
                        {[what, thing.owner_name ?? t('common.household')].filter(Boolean).join(' · ')}
                    </span>
                </span>
                {thing.disposed_on ? (
                    <span className="text-xs text-muted">{t('things.disposedBadge')}</span>
                ) : (
                    <WarrantyBadge until={thing.warranty_until} />
                )}
            </Link>
        </li>
    );
}
