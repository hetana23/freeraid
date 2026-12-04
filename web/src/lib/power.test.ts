import { expect, test } from 'vitest';
import { dayTime, nextTime } from './power.ts';

const now = new Date('2026-12-04T18:00:00'); // a Friday
const at = (clock: string, days: string) => {
	const t = nextTime(now, clock, days);
	return t && dayTime(now, t);
};

test('next time of a power schedule', () => {
	expect(at('23:30', '')).toBe('오늘 23:30');
	expect(at('07:00', '')).toBe('내일 07:00');
	expect(at('07:00', '12345')).toBe('월요일 07:00');
	expect(at('07:00', '5')).toBe('다음 주 금요일 07:00');
});
