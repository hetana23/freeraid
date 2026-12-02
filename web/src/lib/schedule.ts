// Easy schedule ↔ cron (docs/ko/design-settings.md §3): the settings page
// never shows cron. Anything the picker cannot express (written by hand in
// the config) is kept as "custom" and saved back unchanged.

export type ScheduleMode = 'daily' | 'weekly' | 'monthly' | 'off' | 'custom';

export interface EasySchedule {
	mode: ScheduleMode;
	time: string; // HH:MM
	weekday: number; // 0 = Sunday
	day: number; // 1–28
	custom: string; // the original cron when mode is custom
}

export const weekdays = ['일요일', '월요일', '화요일', '수요일', '목요일', '금요일', '토요일'];

const num = (s: string, lo: number, hi: number) => (/^\d+$/.test(s) && +s >= lo && +s <= hi ? +s : null);
const pad = (n: number) => String(n).padStart(2, '0');

export function parseCron(spec: string): EasySchedule {
	const base: EasySchedule = { mode: 'custom', time: '03:00', weekday: 0, day: 1, custom: spec };
	if (spec === 'off') return { ...base, mode: 'off', custom: '' };
	const f = spec.trim().split(/\s+/);
	if (f.length !== 5) return base;
	const [mi, h, dom, mon, dow] = f;
	const minute = num(mi, 0, 59);
	const hour = num(h, 0, 23);
	if (minute === null || hour === null || mon !== '*') return base;
	const time = `${pad(hour)}:${pad(minute)}`;
	if (dom === '*' && dow === '*') return { ...base, mode: 'daily', time, custom: '' };
	if (dom === '*' && num(dow, 0, 7) !== null) return { ...base, mode: 'weekly', time, weekday: +dow % 7, custom: '' };
	if (dow === '*' && num(dom, 1, 28) !== null) return { ...base, mode: 'monthly', time, day: +dom, custom: '' };
	return base;
}

export function toCron(s: EasySchedule): string {
	if (s.mode === 'off') return 'off';
	if (s.mode === 'custom') return s.custom;
	const [h, m] = s.time.split(':').map((x) => parseInt(x, 10) || 0);
	if (s.mode === 'daily') return `${m} ${h} * * *`;
	if (s.mode === 'weekly') return `${m} ${h} * * ${s.weekday}`;
	return `${m} ${h} ${s.day} * *`;
}

// describe: a sentence for the summary line ("매주 일요일 05:00").
export function describe(s: EasySchedule): string {
	switch (s.mode) {
		case 'off':
			return '꺼짐';
		case 'daily':
			return `매일 ${s.time}`;
		case 'weekly':
			return `매주 ${weekdays[s.weekday]} ${s.time}`;
		case 'monthly':
			return `매월 ${s.day}일 ${s.time}`;
		default:
			return `사용자 지정 (${s.custom})`;
	}
}
