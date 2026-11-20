// Overall server health — the "3-second answer" of DESIGN_GUIDE.md §0.
import type { ArrayStatus, Disk } from './api.ts';
import { percent } from './format.ts';
import { TEMP_DANGER, TEMP_WARN, USAGE_DANGER, type Status } from './status.ts';

export interface Health {
	status: Status;
	label: string; // short word for the badge
	issues: string[]; // human-readable problems, worst first
}

export function health(array: ArrayStatus | null, disks: Disk[] | null): Health {
	if (!array || !disks) return { status: 'unknown', label: 'Unknown', issues: [] };

	const danger: string[] = [];
	const warn: string[] = [];

	if (array.state === 'stopped') danger.push('어레이 중지됨');
	if (array.state === 'degraded') danger.push('어레이 성능 저하');
	if (!array.protected && array.state !== 'stopped') warn.push('패리티 보호 없음');
	if (array.parityCheck?.errors) danger.push(`패리티 오류 ${array.parityCheck.errors}건`);

	for (const d of disks) {
		if (d.state === 'failed' || d.state === 'missing') danger.push(`${d.name} 사용 불가`);
		if (d.tempC != null && d.tempC >= TEMP_DANGER) danger.push(`${d.name} ${d.tempC}°C`);
		else if (d.tempC != null && d.tempC >= TEMP_WARN) warn.push(`${d.name} ${d.tempC}°C`);
		if (!d.smartOk) warn.push(`${d.name} SMART 경고`);
		if (d.role !== 'parity' && percent(d.usedBytes, d.sizeBytes) >= USAGE_DANGER)
			warn.push(`${d.name} 공간 부족`);
	}

	if (danger.length) return { status: 'danger', label: 'Error', issues: [...danger, ...warn] };
	if (warn.length) return { status: 'warn', label: 'Warning', issues: warn };
	return { status: 'ok', label: 'Healthy', issues: [] };
}
