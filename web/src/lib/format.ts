// Decimal units, matching how drives are labelled (8 TB = 8e12 bytes).
export function bytes(n: number): string {
	const units = ['B', 'KB', 'MB', 'GB', 'TB', 'PB'];
	let i = 0;
	while (n >= 1000 && i < units.length - 1) {
		n /= 1000;
		i++;
	}
	return `${n.toFixed(i === 0 ? 0 : 1)} ${units[i]}`;
}

export function percent(used: number, total: number): number {
	return total > 0 ? Math.round((used / total) * 100) : 0;
}

export function duration(seconds: number): string {
	const d = Math.floor(seconds / 86400);
	const h = Math.floor((seconds % 86400) / 3600);
	const m = Math.floor((seconds % 3600) / 60);
	if (d > 0) return `${d}일 ${h}시간`;
	if (h > 0) return `${h}시간 ${m}분`;
	return `${m}분`;
}

export const roleLabel: Record<string, string> = {
	parity: '패리티',
	data: '데이터',
	cache: '캐시',
	unassigned: '미할당'
};

export const stateLabel: Record<string, string> = {
	active: '동작 중',
	standby: '대기(스핀다운)',
	missing: '없음',
	failed: '실패',
	started: '정상',
	stopped: '중지됨',
	degraded: '성능 저하',
	syncing: '동기화 중'
};
