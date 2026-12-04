// Shared status vocabulary (DESIGN_GUIDE.md §3.3, §3.4).

export type Status = 'ok' | 'warn' | 'danger' | 'unknown';

// §3.3 mapping from domain words to a status color.
const statusWords: Record<string, Status> = {
	running: 'ok',
	healthy: 'ok',
	active: 'ok',
	started: 'ok',
	paused: 'warn',
	partial: 'warn',
	starting: 'warn',
	warning: 'warn',
	standby: 'unknown',
	syncing: 'warn',
	degraded: 'warn',
	stopped: 'danger',
	error: 'danger',
	failed: 'danger',
	missing: 'danger',
	// Korean badge words (the UI is Korean)
	정상: 'ok',
	'실행 중': 'ok',
	경고: 'warn',
	'일시 정지': 'warn',
	'동기화 중': 'warn',
	'성능 저하': 'warn',
	대기: 'unknown',
	'알 수 없음': 'unknown',
	정지: 'danger',
	오류: 'danger'
};

// Badge word for a disk: problems first, then spin state, then SMART result.
export function diskWord(d: {
	state: string;
	smartKnown: boolean;
	smartOk: boolean;
	tempC: number | null;
}): string {
	if (d.state === 'failed' || d.state === 'missing') return '오류';
	if ((d.smartKnown && !d.smartOk) || (d.tempC ?? 0) >= TEMP_DANGER) return '경고';
	if (d.state === 'standby') return '대기';
	return d.smartKnown ? '정상' : '알 수 없음';
}

export function statusOf(word: string): Status {
	return statusWords[word.toLowerCase()] ?? 'unknown';
}

// §3.2 usage bar thresholds (percent).
export const USAGE_WARN = 70;
export const USAGE_DANGER = 90;

export function usageStatus(pct: number, warnAt = USAGE_WARN, dangerAt = USAGE_DANGER): Status {
	return pct >= dangerAt ? 'danger' : pct >= warnAt ? 'warn' : 'ok';
}

// §3.4 disk temperature thresholds (°C). Below 45 is shown in the normal text color.
export const TEMP_WARN = 45;
export const TEMP_DANGER = 55;

// CPUs run much hotter than disks.
export const CPU_TEMP_WARN = 80;
export const CPU_TEMP_DANGER = 90;

export function tempStatus(c: number | null | undefined, warnAt = TEMP_WARN, dangerAt = TEMP_DANGER): Status | 'normal' {
	if (c == null) return 'unknown';
	return c >= dangerAt ? 'danger' : c >= warnAt ? 'warn' : 'normal';
}
