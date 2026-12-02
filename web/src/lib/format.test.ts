import { describe, expect, it } from 'vitest';
import { ago, bytes, duration, eta, percent, wearLevel, wearPerDay, wearYearsLeft } from './format.ts';

describe('format', () => {
	it('uses decimal units like drive labels', () => {
		expect(bytes(0)).toBe('0 B');
		expect(bytes(999)).toBe('999 B');
		expect(bytes(8e12)).toBe('8.0 TB');
		expect(bytes(1_500_000)).toBe('1.5 MB');
	});
	it('formats remaining time', () => {
		expect(eta(0)).toBe('0:00');
		expect(eta(65e9)).toBe('1:05');
		expect(eta(3930e9)).toBe('1:05:30');
		expect(eta(-5e9)).toBe('0:00');
	});
	it('rounds percentages and survives an empty total', () => {
		expect(percent(1, 3)).toBe(33);
		expect(percent(5, 0)).toBe(0);
	});
	it('formats durations in Korean', () => {
		expect(duration(59)).toBe('0분');
		expect(duration(3 * 3600 + 120)).toBe('3시간 2분');
		expect(duration(2 * 86400 + 3600)).toBe('2일 1시간');
	});
	it('says how long ago', () => {
		const now = Date.parse('2026-12-01T12:00:00Z');
		expect(ago('2026-12-01T11:59:30Z', now)).toMatch(/방금|초/);
		expect(ago('2026-11-30T12:00:00Z', now)).toMatch(/1일|하루/);
	});
});

describe('SSD wear', () => {
	it('matches the Go estimate', () => {
		// 2 % used after 100 days, 50 GB/day.
		const w = { usedPercent: 2, powerOnHours: 2400, writtenBytes: 5e12 };
		expect(wearPerDay(w)).toBe(5e10);
		expect(wearYearsLeft(w)).toBeCloseTo((98 / 0.02) / 365, 5);
		expect(wearYearsLeft({ usedPercent: 0, powerOnHours: 9999 })).toBe(0);
		expect(wearPerDay({ writtenBytes: 1, powerOnHours: 5 })).toBe(0);
		expect(wearLevel(-1)).toBe('unknown');
		expect(wearLevel(85)).toBe('warn');
		expect(wearLevel(90)).toBe('danger');
	});
});
