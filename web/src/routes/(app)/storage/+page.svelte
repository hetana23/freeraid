<script lang="ts">
	import { useDisks } from '#lib/live.svelte.ts';
	import { bytes, percent, roleLabel } from '#lib/format.ts';
	import { statusOf, tempStatus } from '#lib/status.ts';
	import Card from '#lib/ui/Card.svelte';
	import DataTable from '#lib/ui/DataTable.svelte';
	import StatusBadge from '#lib/ui/StatusBadge.svelte';
	import UsageBar from '#lib/ui/UsageBar.svelte';

	const disks = useDisks();

	const stateWord = { active: 'Active', standby: 'Standby', missing: 'Missing', failed: 'Failed' } as const;
</script>

<h1 class="page-title">디스크</h1>

{#if disks.error}
	<p class="error" role="alert">디스크 목록을 불러올 수 없습니다: {disks.error}</p>
{/if}

<Card title="All disks">
	<DataTable
		caption="전체 디스크"
		columns={[
			{ label: '상태' },
			{ label: '이름' },
			{ label: '온도', numeric: true },
			{ label: '용량', numeric: true },
			{ label: '사용량' },
			{ label: '역할' },
			{ label: '장치' },
			{ label: '모델' },
			{ label: '시리얼' },
			{ label: 'SMART' }
		]}
		rows={disks.data ?? []}
		key={(d) => d.id}
	>
		{#snippet row(d)}
			{@const used = percent(d.usedBytes, d.sizeBytes)}
			<td><StatusBadge status={statusOf(d.state)} label={stateWord[d.state]} /></td>
			<td><strong>{d.name}</strong></td>
			<td class="num temp {tempStatus(d.tempC)}">{d.tempC == null ? '—' : `${d.tempC}°C`}</td>
			<td class="num">{bytes(d.sizeBytes)}</td>
			<td class="usage-cell">
				{#if d.role === 'parity'}
					<span class="muted">—</span>
				{:else}
					<div class="usage-inline"><UsageBar value={used} /><span class="num">{used}%</span></div>
				{/if}
			</td>
			<td>{roleLabel[d.role]}</td>
			<td class="mono">{d.device}</td>
			<td>{d.model}</td>
			<td class="mono">{d.serial}</td>
			<td>
				{#if d.smartOk}
					<StatusBadge status="ok" label="Healthy" />
				{:else}
					<span title={(d.warnings ?? []).join('\n')}><StatusBadge status="warn" label="Warning" /></span>
				{/if}
			</td>
		{/snippet}
	</DataTable>
</Card>

<style>
	.page-title {
		font-size: var(--fs-page-title);
		font-weight: var(--fw-semibold);
		margin-bottom: var(--sp-4);
	}

	.error {
		color: var(--danger);
		margin-bottom: var(--sp-4);
	}

	.temp.warn {
		color: var(--warn);
	}

	.temp.danger {
		color: var(--danger);
	}

	.usage-cell {
		min-width: calc(var(--sidebar-min) / 2);
	}

	.usage-inline {
		display: grid;
		grid-template-columns: 1fr auto;
		align-items: center;
		gap: var(--sp-2);
	}

	.mono {
		font-family: ui-monospace, monospace;
		font-size: var(--fs-caption);
	}
</style>
