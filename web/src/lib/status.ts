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
	missing: 'danger'
};

// Badge word for a disk: problems first, then spin state, then SMART result.
export function diskWord(d: {
	state: string;
	smartKnown: boolean;
	smartOk: boolean;
	tempC: number | null;
}): string {
	if (d.state === 'failed' || d.state === 'missing') return 'Error';
	if ((d.smartKnown && !d.smartOk) || (d.tempC ?? 0) >= TEMP_DANGER) return 'Warning';
	if (d.state === 'standby') return 'Standby';
	return d.smartKnown ? 'Healthy' : 'Unknown';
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

export function tempStatus(c: number | null | undefined): Status | 'normal' {
	if (c == null) return 'unknown';
	return c >= TEMP_DANGER ? 'danger' : c >= TEMP_WARN ? 'warn' : 'normal';
}
