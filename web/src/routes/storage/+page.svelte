<script lang="ts">
	import { useDisks } from '#lib/live.svelte.ts';
	import { bytes, percent, roleLabel, stateLabel } from '#lib/format.ts';
	import Panel from '#lib/components/Panel.svelte';
	import Meter from '#lib/components/Meter.svelte';

	const disks = useDisks();
</script>

{#if disks.error}
	<div class="error-banner">디스크 목록을 불러올 수 없습니다: {disks.error}</div>
{/if}

<Panel title="디스크">
	{#snippet summary()}<span class="muted">{(disks.data ?? []).length}개</span>{/snippet}
	<div class="table-wrap">
		<table>
			<thead>
				<tr>
					<th></th><th>슬롯</th><th>역할</th><th>장치</th><th>모델</th><th>시리얼</th>
					<th class="r">용량</th><th>사용</th><th>상태</th><th class="r">온도</th><th>SMART</th>
				</tr>
			</thead>
			<tbody>
				{#each disks.data ?? [] as d (d.id)}
					{@const pct = percent(d.usedBytes, d.sizeBytes)}
					<tr class:problem={!d.smartOk}>
						<td><span class="dot {!d.smartOk ? 'warn' : d.state === 'standby' ? 'off' : 'ok'}"></span></td>
						<td><b>{d.name}</b></td>
						<td>{roleLabel[d.role]}</td>
						<td class="mono">{d.device}</td>
						<td>{d.model}</td>
						<td class="mono">{d.serial}</td>
						<td class="r">{bytes(d.sizeBytes)}</td>
						<td class="usage">
							{#if d.role !== 'parity'}<Meter {pct} /><span>{pct}%</span>{:else}<span class="faint">—</span>{/if}
						</td>
						<td>{stateLabel[d.state]}</td>
						<td class="r" class:warn={(d.tempC ?? 0) >= 45}>{d.tempC != null ? `${d.tempC}°C` : '—'}</td>
						<td>
							{#if d.smartOk}
								<span class="tag ok">정상</span>
							{:else}
								<span class="tag warn">경고</span>
								{#each d.warnings ?? [] as w}<span class="faint small">{w}</span>{/each}
							{/if}
						</td>
					</tr>
				{/each}
			</tbody>
		</table>
	</div>
</Panel>

<style>
	.table-wrap {
		overflow-x: auto;
	}

	table {
		width: 100%;
		border-collapse: collapse;
		white-space: nowrap;
	}

	th,
	td {
		text-align: left;
		height: 34px;
		padding: 0 10px;
		border-bottom: 1px solid var(--border);
	}

	tbody tr:last-child td {
		border-bottom: none;
	}

	tbody tr:hover {
		background: var(--row-hover);
	}

	tr.problem {
		background: color-mix(in srgb, var(--warn) 8%, transparent);
	}

	th {
		color: var(--muted);
		font-weight: 600;
		font-size: 11px;
	}

	.r {
		text-align: right;
	}

	.usage {
		min-width: 140px;
	}

	.usage :global(.meter) {
		display: inline-block;
		width: 90px;
		vertical-align: middle;
		margin-right: 8px;
	}

	.mono {
		font-family: ui-monospace, monospace;
		font-size: 12px;
	}

	.small {
		font-size: 11px;
		margin-left: 6px;
	}
</style>
