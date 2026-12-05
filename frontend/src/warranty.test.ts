import { describe, expect, it } from 'vitest';
import { daysLeft, status } from './warranty';

// Local midnight, as the app gets "today" from new Date()
const today = new Date(2026, 11, 5, 15, 30);

describe('status', () => {
    it('is soon on the last day and up to 60 days', () => {
        expect(status('2026-12-05', today)).toBe('soon');
        expect(status('2027-02-03', today)).toBe('soon'); // 60 days
    });
    it('is running from 61 days', () => {
        expect(status('2027-02-04', today)).toBe('running');
    });
    it('is ended the day after', () => {
        expect(status('2026-12-04', today)).toBe('ended');
    });
    it('is none without a date', () => {
        expect(status(null, today)).toBe('none');
    });
});

describe('daysLeft', () => {
    it('counts whole days in local time, whatever the time of day', () => {
        expect(daysLeft('2026-12-05', today)).toBe(0);
        expect(daysLeft('2026-12-06', new Date(2026, 11, 5, 23, 59))).toBe(1);
        expect(daysLeft('2026-12-04', new Date(2026, 11, 5, 0, 1))).toBe(-1);
    });
    it('counts across a daylight saving change as whole days', () => {
        expect(daysLeft('2027-03-29', new Date(2027, 2, 27, 12))).toBe(2);
    });
});
