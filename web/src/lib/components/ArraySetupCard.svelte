<script lang="ts">
	// Set up the array while none is configured: either import disks that
	// already hold data (no formatting, design §7.1) or create a new array
	// (partition + format, after an explicit erase acknowledgement).
	import type { Disk, Job } from '#lib/api.ts';
	import { bytes } from '#lib/format.ts';
	import Card from '#lib/ui/Card.svelte';
	import DataTable from '#lib/ui/DataTable.svelte';
	import Button from '#lib/ui/Button.svelte';
	import StatusBadge from '#lib/ui/StatusBadge.svelte';
	import PlanDialog from '#lib/ui/PlanDialog.svelte';

	let { disks, writable }: { disks: Disk[]; writable: boolean } = $props();

	type Role = 'none' | 'parity' | 'data';
	type Mode = 'import' | 'create';
	let mode = $state<Mode>('import');
	let fs = $state<'xfs' | 'ext4' | 'btrfs'>('xfs');
	let roles = $state<Record<string, Role>>({});
	let planOp = $state<string | null>(null);
	let applied = $state(false);

	const supported = ['xfs', 'ext4', 'btrfs'];
	const part1 = (d: Disk) => (d.partitions ?? []).find((p) => p.name.endsWith('1'));

	const mounted = (d: Disk) => (d.partitions ?? []).flatMap((p) => p.mountpoints ?? []);

	// Why a disk cannot be used in the current mode, or '' if it can.
	function blocker(d: Disk, m: Mode): string {
		if (d.system) return '부팅 디스크';
		if (mounted(d).length > 0) return `사용 중: ${mounted(d).join(', ')}`;
		if (m === 'create') return '';
		const p = part1(d);
		if (!p) return '파티션 없음';
		if (!supported.includes(p.fstype)) return p.fstype ? `${p.fstype} 미지원` : '파일시스템 없음';
		return '';
	}

	let usable = $derived(disks.filter((d) => !blocker(d, mode)).map((d) => d.id));
	let parity = $derived(disks.filter((d) => roles[d.id] === 'parity' && usable.includes(d.id)).map((d) => d.id));
	let data = $derived(disks.filter((d) => roles[d.id] === 'data' && usable.includes(d.id)).map((d) => d.id));
	let params = $derived(mode === 'import' ? { parity, data } : { parity, data, filesystem: fs });
	// Parity is optional: one data disk is enough to start; parity can be added later.
	let ready = $derived(data.length > 0);

	function onApplied(_job: Job) {
		applied = true;
	}
</script>

<PlanDialog bind:op={planOp} {params} onapplied={onApplied} />

<Card title="Set up array">
	<div class="modes" role="radiogroup" aria-label="설정 방식">
		<label class:active={mode === 'import'}>
			<input type="radio" bind:group={mode} value="import" />
			<span><strong>기존 디스크 가져오기</strong><span class="muted caption">포맷하지 않음 — 파일이 그대로 남음</span></span>
		</label>
		<label class:active={mode === 'create'}>
			<input type="radio" bind:group={mode} value="create" />
			<span><strong>새로 만들기</strong><span class="muted caption">선택한 디스크를 모두 지우고 포맷</span></span>
		</label>
	</div>
	<p class="muted intro">
		데이터 디스크를 1개 이상 고르세요. 패리티 디스크(가장 큰 데이터 디스크 이상)를 함께 고르면 디스크가 고장 나도 복구할 수 있습니다 — 디스크 1개로 먼저 시작하고 패리티는 나중에 추가해도 됩니다.
		데이터 디스크는 아래 목록 순서대로 disk1, disk2…가 됩니다.
	</p>

	{#if applied}
		<p class="notice" role="status">
			{mode === 'create' ? '디스크 포맷을 시작했습니다. 끝나면' : '설정을 저장했습니다.'} freeraidd가 SnapRAID 백엔드로 재시작합니다 — 잠시 후 대시보드에서 첫 동기화를 실행하세요.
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
			{@const why = blocker(d, mode)}
			{@const p = part1(d)}
			<td><strong>{d.name}</strong></td>
			<td class="num">{bytes(p?.sizeBytes ?? d.sizeBytes)}</td>
			<td>{d.model}</td>
			<td>{p?.fstype || '—'}{#if p?.label}<span class="muted">{` · ${p.label}`}</span>{/if}</td>
			<td>
				{#if why}<StatusBadge status="unknown" label={why} />{:else if mode === 'create'}<StatusBadge status="warn" label="포맷 가능" />{:else}<StatusBadge status="ok" label="가져오기 가능" />{/if}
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
		{#if mode === 'create'}
			<label class="fs">
				<span class="muted caption">데이터 디스크 파일시스템</span>
				<select bind:value={fs} disabled={!writable}>
					<option value="xfs">XFS (권장)</option>
					<option value="ext4">ext4</option>
					<option value="btrfs">btrfs</option>
				</select>
			</label>
		{/if}
		<span class="muted caption">패리티 {parity.length}개 · 데이터 {data.length}개 선택</span>
		{#if ready && parity.length === 0}
			<span class="caption warn">패리티 없음 — 보호되지 않습니다</span>
		{/if}
		{#if mode === 'import'}
			<Button
				variant="primary"
				disabled={!ready || !writable}
				title={!writable ? '이 기기에서는 변경할 수 없습니다 (로그인 기능 전까지 서버 자신만 가능)' : undefined}
				onclick={() => (planOp = 'import')}
			>
				가져오기 미리보기…
			</Button>
		{:else}
			<Button
				variant="danger"
				disabled={!ready || !writable}
				title={!writable ? '이 기기에서는 변경할 수 없습니다 (로그인 기능 전까지 서버 자신만 가능)' : undefined}
				onclick={() => (planOp = 'create')}
			>
				포맷하고 새로 만들기…
			</Button>
		{/if}
	</div>
</Card>

<style>
	.intro {
		margin-bottom: var(--sp-3);
	}

	.modes {
		display: grid;
		grid-template-columns: repeat(auto-fit, minmax(var(--sidebar-min), 1fr));
		gap: var(--sp-2);
		margin-bottom: var(--sp-3);
	}

	.modes label {
		display: flex;
		align-items: flex-start;
		gap: var(--sp-2);
		padding: var(--sp-3);
		border: 1px solid var(--border);
		border-radius: var(--r-control);
		cursor: pointer;
		transition: border-color var(--duration) ease-out;
	}

	.modes label.active {
		border-color: var(--text-muted);
		background: var(--surface-2);
	}

	.modes label > span {
		display: flex;
		flex-direction: column;
	}

	.fs {
		display: flex;
		align-items: center;
		gap: var(--sp-2);
		margin-right: auto;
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

	.warn {
		color: var(--warn);
	}
</style>
