// The next time of a power schedule: a clock time (07:00) on some weekdays
// ('12345', 0 is Sunday; '' is every day).
export function nextTime(now: Date, clock: string, days: string): Date | null {
	const [h, m] = clock.split(':').map(Number);
	for (let i = 0; i <= 7; i++) {
		const t = new Date(now.getFullYear(), now.getMonth(), now.getDate() + i, h, m);
		if (t > now && (!days || days.includes(String(t.getDay())))) return t;
	}
	return null;
}

export const weekdays = '일월화수목금토';

export function dayTime(now: Date, t: Date): string {
	const pad = (n: number) => String(n).padStart(2, '0');
	const midnight = (d: Date) => new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime();
	const ahead = Math.round((midnight(t) - midnight(now)) / 86400e3);
	const day = ahead === 0 ? '오늘' : ahead === 1 ? '내일' : ahead === 7 ? `다음 주 ${weekdays[t.getDay()]}요일` : `${weekdays[t.getDay()]}요일`;
	return `${day} ${pad(t.getHours())}:${pad(t.getMinutes())}`;
}
