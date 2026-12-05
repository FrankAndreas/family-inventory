export type WarrantyStatus = 'none' | 'running' | 'soon' | 'ended';

// "Ends soon": within this many days
export const SOON_DAYS = 60;

const DAY_MS = 24 * 60 * 60 * 1000;

// A date as its day number, whole days: daylight saving and the time of day can't shift it
const dayOfDate = (year: number, month: number, day: number) => Math.round(Date.UTC(year, month, day) / DAY_MS);

// Whole days from today (local time) to the end of the warranty ('YYYY-MM-DD'); 0 on the last day, negative once ended
export function daysLeft(until: string, today: Date): number {
    const [year, month, day] = until.split('-').map(Number);
    return dayOfDate(year, month - 1, day) - dayOfDate(today.getFullYear(), today.getMonth(), today.getDate());
}

export function status(until: string | null, today: Date): WarrantyStatus {
    if (!until) return 'none';
    const left = daysLeft(until, today);
    if (left < 0) return 'ended';
    return left <= SOON_DAYS ? 'soon' : 'running';
}
