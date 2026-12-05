<script lang="ts">
	// SSD cache pool (docs/ko/design-cache-pool.md): make one from one SSD or
	// a mirror of two, show its state and how worn the SSDs are, remove it.
	import type { CacheStatus, Disk, Job } from '#lib/api.ts';
	import { bytes, percent, wearLevel, wearPerDay, wearYearsLeft } from '#lib/format.ts';
	import Card from '#lib/ui/Card.svelte';
	import DataTable from '#lib/ui/DataTable.svelte';
	import Button from '#lib/ui/Button.svelte';
	import PlanDialog from '#lib/ui/PlanDialog.svelte';
	import StatusBadge from '#lib/ui/StatusBadge.svelte';
	import UsageBar from '#lib/ui/UsageBar.svelte';

	let { disks, cache, writable }: { disks: Disk[]; cache: CacheStatus | null; writable: boolean } = $props();

	const inUse = (d: Disk) => (d.partitions ?? []).some((p) => (p.mountpoints ?? []).length > 0);
	const kind = (d: Disk) => (d.transport === 'nvme' ? 'NVMe' : d.rotational ? 'HDD' : 'SSD');
	// SSDs first: an HDD works but gives none of the speed.
	let candidates = $derived(
		disks.filter((d) => d.role === 'unassigned' && !d.system && !inUse(d)).sort((a, b) => Number(a.rotational) - Number(b.rotational))
	);
	let members = $derived(disks.filter((d) => d.role === 'cache'));

	let picked = $state<string[]>([]);
	let fs = $state('xfs');
	let planOp = $state<string | null>(null);
	let params = $state<unknown>(undefined);
	let applied = $state<'create' | 'remove' | null>(null);
	let lastOp: 'create' | 'remove' = 'create';

	function toggle(id: string, on: boolean) {
		picked = on ? [...picked, id].slice(-2) : picked.filter((p) => p !== id);
	}

	function create() {
		params = { devices: picked, filesystem: picked.length === 2 ? 'btrfs-raid1' : fs };
		lastOp = 'create';
		planOp = 'cache-create';
	}

	function remove() {
		params = {};
		lastOp = 'remove';
		planOp = 'cache-remove';
	}

	const fsLabel: Record<string, string> = {
		xfs: 'XFS',
		ext4: 'ext4',
		btrfs: 'Btrfs',
		'btrfs-raid1': 'Btrfs 미러 (SSD 2개)'
	};
	const disabledTitle = '변경하려면 로그인하세요';
	const years = (y: number) => (y <= 0 ? '—' : y >= 20 ? '20년 이상' : `약 ${y.toFixed(y < 2 ? 1 : 0)}년`);
</script>

<PlanDialog bind:op={planOp} {params} onapplied={(_j: Job) => ((applied = lastOp), (picked = []))} />

<Card title="SSD 풀">
	{#if applied === 'create'}
		<p class="notice" role="status">SSD를 포맷하고 SSD 풀을 저장했습니다. freeraidd가 재시작하면 /mnt/cache에 연결됩니다.</p>
	{:else if applied === 'remove'}
		<p class="notice" role="status">SSD 풀을 해제했습니다. SSD의 파일은 지우지 않았습니다.</p>
	{/if}

	{#if cache}
		<div class="summary">
			<StatusBadge status={cache.mounted ? 'ok' : 'danger'} label={cache.mounted ? '연결됨' : '연결 안 됨'} />
			<span>{fsLabel[cache.filesystem] ?? cache.filesystem}</span>
			<span class="mono">{cache.mount}</span>
			{#if cache.mounted}
				<div class="usage"><UsageBar value={percent(cache.usedBytes, cache.sizeBytes)} /><span class="num">{bytes(cache.usedBytes)} / {bytes(cache.sizeBytes)}</span></div>
			{/if}
		</div>
		<DataTable
			caption="SSD 풀 수명"
			columns={[{ label: '이름' }, { label: '모델' }, { label: '남은 수명', numeric: true }, { label: '하루 평균 쓰기', numeric: true }, { label: '예상 남은 기간', numeric: true }]}
			rows={members}
			key={(d) => d.id}
		>
			{#snippet row(d)}
				{@const w = d.wear}
				<td><strong>{d.name}</strong>{#if d.state === 'missing'}<span class="danger">{' · 없음'}</span>{/if}</td>
				<td>{d.model}</td>
				<td class="num">
					{#if w && w.usedPercent >= 0}
						<StatusBadge status={wearLevel(w.usedPercent)} label={`${Math.max(0, 100 - w.usedPercent)}%`} />
					{:else}
						<span class="muted">알 수 없음</span>
					{/if}
				</td>
				<td class="num">{w && wearPerDay(w) ? bytes(wearPerDay(w)) : '—'}</td>
				<td class="num">{w ? years(wearYearsLeft(w)) : '—'}</td>
			{/snippet}
		</DataTable>
		<p class="caption muted">
			SSD 풀은 패리티로 보호되지 않습니다{cache.filesystem === 'btrfs-raid1' ? ' — 대신 두 SSD가 서로를 복제합니다' : ' — SSD가 고장 나면 SSD 풀의 파일을 잃습니다'}. 남은 수명이 20% 아래로 내려가면 알림을 보냅니다. 앱·VM 데이터 백업은 Docker/VM 기능과 함께 추가됩니다.
		</p>
		<div class="actions">
			<Button disabled={!writable} title={!writable ? disabledTitle : 'SSD 풀에 있는 공유를 먼저 지우거나 옮겨야 합니다'} onclick={remove}>SSD 풀 해제…</Button>
		</div>
	{:else}
		<p class="caption intro">
			SSD 풀을 만들면 앱(Docker)·VM 데이터와 자주 바뀌는 시스템 파일이 SSD에 놓여 빠르고, HDD가 잠들어 있을 수 있습니다. 공유도 "SSD 풀"에 둘 수 있습니다. 어레이 디스크에는 영향이 없습니다.
		</p>
		{#if candidates.length === 0}
			<p class="muted">쓸 수 있는 디스크가 없습니다. SSD를 연결하면 여기에 나타납니다.</p>
		{:else}
			<DataTable caption="SSD 풀로 쓸 수 있는 디스크" columns={[{ label: '선택', hideLabel: true }, { label: '이름' }, { label: '종류' }, { label: '용량', numeric: true }, { label: '모델' }, { label: '들어 있는 것' }]} rows={candidates} key={(d) => d.id}>
				{#snippet row(d)}
					<td><input type="checkbox" aria-label={`${d.name} 선택`} checked={picked.includes(d.id)} disabled={!writable} onchange={(e) => toggle(d.id, e.currentTarget.checked)} /></td>
					<td><strong>{d.name}</strong></td>
					<td>{kind(d)}{#if d.rotational}<span class="warn">{' · 느림'}</span>{/if}</td>
					<td class="num">{bytes(d.sizeBytes)}</td>
					<td>{d.model}</td>
					<td>{d.contents || '비어 있음'}</td>
				{/snippet}
			</DataTable>
			<div class="create">
				{#if picked.length === 2}
					<p class="caption">SSD 2개: Btrfs 미러로 만듭니다. 하나가 고장 나도 파일이 남습니다 (용량은 작은 SSD 하나만큼).</p>
				{:else if picked.length === 1}
					<label class="caption">
						파일 시스템
						<select bind:value={fs} disabled={!writable}>
							<option value="xfs">XFS (권장)</option>
							<option value="ext4">ext4</option>
							<option value="btrfs">Btrfs (압축)</option>
						</select>
					</label>
				{:else}
					<p class="caption muted">SSD를 1개 또는 2개(미러) 고르세요. 고른 디스크는 포맷됩니다.</p>
				{/if}
				<Button disabled={!writable || picked.length === 0} title={!writable ? disabledTitle : undefined} onclick={create}>SSD 풀 만들기…</Button>
			</div>
		{/if}
	{/if}
</Card>

<style>
	.intro,
	.notice {
		margin-bottom: var(--sp-3);
	}

	.notice {
		padding: var(--sp-3);
		border: 1px solid var(--ok);
		border-radius: var(--r-control);
	}

	.caption {
		font-size: var(--fs-caption);
	}

	.warn {
		color: var(--warn);
	}

	.danger {
		color: var(--danger);
	}

	.summary {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: var(--sp-3);
		margin-bottom: var(--sp-3);
	}

	.usage {
		display: flex;
		align-items: center;
		gap: var(--sp-2);
		min-width: 12rem;
		flex: 1;
	}

	.create,
	.actions {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		justify-content: flex-end;
		gap: var(--sp-3);
		margin-top: var(--sp-3);
	}

	.create p,
	.create label {
		margin-right: auto;
	}

	.caption.muted {
		margin-top: var(--sp-3);
	}
</style>
