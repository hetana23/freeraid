<script lang="ts">
	// Import existing disks as a SnapRAID array without formatting
	// (design-snapraid-backend.md §7.1). Shown while no array is configured.
	import type { Disk, Job } from '#lib/api.ts';
	import { bytes } from '#lib/format.ts';
	import Card from '#lib/ui/Card.svelte';
	import DataTable from '#lib/ui/DataTable.svelte';
	import Button from '#lib/ui/Button.svelte';
	import StatusBadge from '#lib/ui/StatusBadge.svelte';
	import PlanDialog from '#lib/ui/PlanDialog.svelte';

	let { disks, writable }: { disks: Disk[]; writable: boolean } = $props();

	type Role = 'none' | 'parity' | 'data';
	let roles = $state<Record<string, Role>>({});
	let planOp = $state<string | null>(null);
	let applied = $state(false);

	const supported = ['xfs', 'ext4', 'btrfs'];
	const part1 = (d: Disk) => (d.partitions ?? []).find((p) => p.name.endsWith('1'));

	// Why a disk cannot be imported, or '' if it can.
	function blocker(d: Disk): string {
		if (d.system) return '부팅 디스크';
		const p = part1(d);
		if (!p) return '파티션 없음';
		if (!supported.includes(p.fstype)) return p.fstype ? `${p.fstype} 미지원` : '파일시스템 없음';
		if ((p.mountpoints ?? []).length > 0) return `마운트됨: ${p.mountpoints!.join(', ')}`;
		return '';
	}

	let parity = $derived(disks.filter((d) => roles[d.id] === 'parity').map((d) => d.id));
	let data = $derived(disks.filter((d) => roles[d.id] === 'data').map((d) => d.id));
	let ready = $derived(parity.length > 0 && data.length > 0);

	function onApplied(_job: Job) {
		applied = true;
	}
</script>

<PlanDialog bind:op={planOp} params={{ parity, data }} onapplied={onApplied} />

<Card title="Import existing disks">
	<p class="muted intro">
		이미 파일이 든 디스크를 <strong>포맷하지 않고</strong> 어레이로 등록합니다. 패리티 디스크 1개 이상(가장 큰 데이터 디스크 이상)과 데이터 디스크를 고르세요.
		데이터 디스크는 아래 목록 순서대로 disk1, disk2…가 됩니다.
	</p>

	{#if applied}
		<p class="notice" role="status">
			설정을 저장했습니다. freeraidd가 SnapRAID 백엔드로 재시작합니다 — 잠시 후 대시보드에서 첫 동기화를 실행하세요.
		</p>
	{/if}

	<DataTable
		caption="가져올 디스크 선택"
		columns={[
			{ label: '이름' },
			{ label: '용량', numeric: true },
			{ label: '모델' },
			{ label: '파일시스템' },
			{ label: '상태' },
			{ label: '역할' }
		]}
		rows={disks}
		key={(d) => d.id}
	>
		{#snippet row(d)}
			{@const why = blocker(d)}
			{@const p = part1(d)}
			<td><strong>{d.name}</strong></td>
			<td class="num">{bytes(p?.sizeBytes ?? d.sizeBytes)}</td>
			<td>{d.model}</td>
			<td>{p?.fstype || '—'}{#if p?.label}<span class="muted">{` · ${p.label}`}</span>{/if}</td>
			<td>
				{#if why}<StatusBadge status="unknown" label={why} />{:else}<StatusBadge status="ok" label="가져오기 가능" />{/if}
			</td>
			<td>
				<select
					bind:value={() => roles[d.id] ?? 'none', (v) => (roles[d.id] = v)}
					disabled={!!why || !writable}
					aria-label="{d.name} 역할"
				>
					<option value="none">사용 안 함</option>
					<option value="parity">패리티</option>
					<option value="data">데이터</option>
				</select>
			</td>
		{/snippet}
	</DataTable>

	<div class="actions">
		<span class="muted caption">패리티 {parity.length}개 · 데이터 {data.length}개 선택</span>
		<Button
			variant="primary"
			disabled={!ready || !writable}
			title={!writable ? '이 기기에서는 변경할 수 없습니다 (로그인 기능 전까지 서버 자신만 가능)' : undefined}
			onclick={() => (planOp = 'import')}
		>
			가져오기 미리보기…
		</Button>
	</div>
</Card>

<style>
	.intro {
		margin-bottom: var(--sp-3);
	}

	.notice {
		margin-bottom: var(--sp-3);
		padding: var(--sp-3);
		border: 1px solid var(--ok);
		border-radius: var(--r-control);
	}

	select {
		height: var(--control-h);
		padding: 0 var(--sp-2);
		border: 1px solid var(--border);
		border-radius: var(--r-control);
		background: var(--surface-2);
		color: var(--text);
		font: inherit;
	}

	select:disabled {
		opacity: var(--disabled-opacity);
	}

	.actions {
		display: flex;
		align-items: center;
		justify-content: flex-end;
		gap: var(--sp-3);
		margin-top: var(--sp-3);
	}

	.caption {
		font-size: var(--fs-caption);
	}
</style>
