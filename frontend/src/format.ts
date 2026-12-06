import i18n from './i18n';

// 'YYYY-MM-DD' as a date of the person's language, in local time (new Date('2026-12-05') would be UTC midnight)
export function formatDate(day: string): string {
    const [year, month, date] = day.split('-').map(Number);
    return new Date(year, month - 1, date).toLocaleDateString(i18n.language, { dateStyle: 'medium' });
}

export function formatPrice(cents: number): string {
    return new Intl.NumberFormat(i18n.language === 'en' ? 'en-CH' : 'de-CH', { style: 'currency', currency: 'CHF' }).format(cents / 100);
}

// A moment from the backend (ISO, UTC) as a date of the person's language
export const formatMoment = (iso: string): string => new Date(iso).toLocaleDateString(i18n.language, { dateStyle: 'medium' });

// Today as 'YYYY-MM-DD' in local time
export function todayString(now = new Date()): string {
    const pad = (n: number) => String(n).padStart(2, '0');
    return `${now.getFullYear()}-${pad(now.getMonth() + 1)}-${pad(now.getDate())}`;
}
