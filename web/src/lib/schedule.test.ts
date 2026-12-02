import { describe as group, expect, it } from 'vitest';
import { describe, parseCron, toCron } from './schedule.ts';

group('easy schedule', () => {
	it('round-trips what the picker can express', () => {
		for (const spec of ['0 3 * * *', '0 5 * * 0', '30 4 * * 1', '15 2 10 * *', 'off']) {
			expect(toCron(parseCron(spec))).toBe(spec);
		}
		expect(describe(parseCron('0 5 * * 0'))).toBe('매주 일요일 05:00');
		expect(describe(parseCron('15 2 10 * *'))).toBe('매월 10일 02:15');
		expect(parseCron('0 4 * * 7').weekday).toBe(0);
	});

	it('keeps hand-written cron as custom', () => {
		for (const spec of ['0 3 */2 * *', '0 3 * * 1-5', '0 3 31 * *', '@daily', '0 3 * 6 *']) {
			const s = parseCron(spec);
			expect(s.mode).toBe('custom');
			expect(toCron(s)).toBe(spec);
		}
	});
});
