<script lang="ts">
	// Add an unused disk to the array as data or parity (formats it).
	// This is how an array started with one disk gets its parity later.
	import type { Disk, Job } from '#lib/api.ts';
	import { bytes } from '#lib/format.ts';
	import Card from '#lib/ui/Card.svelte';
	import DataTable from '#lib/ui/DataTable.svelte';
	import Button from '#lib/ui/Button.svelte';
	import PlanDialog from '#lib/ui/PlanDialog.svelte';

	let { disks, writable, protected: isProtected }: { disks: Disk[]; writable: boolean; protected: boolean } = $props();

	const inUse = (d: Disk) => (d.partitions ?? []).some((p) => (p.mountpoints ?? []).length > 0);
	let candidates = $derived(disks.filter((d) => d.role === 'unassigned' && !d.system && !inUse(d)));

	let planOp = $state<string | null>(null);
	let params = $state<{ id: string; role: 'data' | 'parity' }>({ id: '', role: 'data' });
	let applied = $state(false);

	function add(d: Disk, role: 'data' | 'parity') {
		params = { id: d.id, role };
		planOp = 'add-disk';
	}

	const disabledTitle = '이 기기에서는 변경할 수 없습니다 (로그인 기능 전까지 서버 자신만 가능)';
</script>

<PlanDialog bind:op={planOp} {params} onapplied={(_j: Job) => (applied = true)} />

<Card title="Add disk">
	{#if !isProtected}
		<p class="caption warn intro">이 어레이에는 패리티 디스크가 없습니다. 가장 큰 데이터 디스크 이상인 디스크를 패리티로 추가하면 보호가 시작됩니다.</p>
	{/if}
	{#if applied}
		<p class="notice" role="status">디스크를 포맷하고 새 구성을 저장했습니다. freeraidd가 재시작합니다 — 패리티를 추가했다면 이어서 동기화를 실행하세요.</p>
	{/if}
	{#if candidates.length === 0}
		<p class="muted">추가할 수 있는 디스크가 없습니다. 새 디스크를 연결하면 여기에 나타납니다.</p>
	{:else}
		<DataTable caption="추가할 수 있는 디스크" columns={[{ label: '이름' }, { label: '용량', numeric: true }, { label: '모델' }, { label: '추가', hideLabel: true }]} rows={candidates} key={(d) => d.id}>
			{#snippet row(d)}
				<td><strong>{d.name}</strong></td>
				<td class="num">{bytes(d.sizeBytes)}</td>
				<td>{d.model}</td>
				<td class="actions">
					<Button disabled={!writable} title={!writable ? disabledTitle : undefined} onclick={() => add(d, 'data')}>데이터로 추가…</Button>
					<Button disabled={!writable} title={!writable ? disabledTitle : undefined} onclick={() => add(d, 'parity')}>패리티로 추가…</Button>
				</td>
			{/snippet}
		</DataTable>
	{/if}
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

	.caption {
		font-size: var(--fs-caption);
	}

	.warn {
		color: var(--warn);
	}

	.actions {
		display: flex;
		justify-content: flex-end;
		gap: var(--sp-2);
	}
</style>
