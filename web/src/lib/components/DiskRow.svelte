<script lang="ts">
	import type { Disk } from '#lib/api.ts';
	import { bytes, percent } from '#lib/format.ts';
	import Meter from './Meter.svelte';
	import ShieldCheck from '@lucide/svelte/icons/shield-check';
	import Moon from '@lucide/svelte/icons/moon';
	import TriangleAlert from '@lucide/svelte/icons/triangle-alert';

	let { disk }: { disk: Disk } = $props();

	let pct = $derived(percent(disk.usedBytes, disk.sizeBytes));
	let hot = $derived((disk.tempC ?? 0) >= 45);
	let problem = $derived(!disk.smartOk || disk.state === 'failed' || disk.state === 'missing');
	let dot = $derived(
		disk.state === 'failed' || disk.state === 'missing'
			? 'danger'
			: !disk.smartOk
				? 'warn'
				: disk.state === 'standby'
					? 'off'
					: 'ok'
	);
	let badge = $derived(
		disk.role === 'parity' ? 'P' : disk.role === 'cache' ? 'C' : disk.name.replace('disk', '')
	);
</script>

<div class="row" class:problem title={(disk.warnings ?? []).join('\n')}>
	<span class="dot {dot}"></span>
	<span class="slot {disk.role}">{badge}</span>
	<span class="ident">
		<span class="model">{disk.model}</span>
		<span class="faint dev">{disk.device} · {disk.serial}</span>
	</span>
	<span class="size">{bytes(disk.sizeBytes)}</span>
	<span class="temp" class:hot class:standby={disk.state === 'standby'}>
		{#if disk.state === 'standby'}
			<Moon size={11} /> 대기
		{:else}
			{disk.tempC ?? '—'}°C
		{/if}
	</span>
	<span class="usage">
		{#if disk.role === 'parity'}
			<span class="parity-note"><ShieldCheck size={13} /> 패리티 보호 중</span>
		{:else}
			<Meter {pct} />
			<span class="pct">{pct}%</span>
		{/if}
	</span>
	<span class="free muted">
		{disk.role === 'parity' ? '' : `${bytes(disk.sizeBytes - disk.usedBytes)} 여유`}
	</span>
	<span class="flag">
		{#if !disk.smartOk}<span class="tag sm warn"><TriangleAlert size={11} /> SMART</span>{/if}
	</span>
</div>

<style>
	.row {
		display: grid;
		grid-template-columns: 8px 26px minmax(0, 1.4fr) 56px 62px minmax(80px, 1.6fr) 84px 64px;
		align-items: center;
		gap: 10px;
		height: 44px;
		padding: 0 10px;
		border-radius: var(--radius);
		transition: background 0.15s ease;
	}

	.row:hover {
		background: var(--surface-hover);
	}

	.row.problem {
		background: color-mix(in srgb, var(--warn) 7%, transparent);
		box-shadow: inset 2px 0 0 var(--warn);
	}

	.slot {
		display: grid;
		place-items: center;
		width: 26px;
		height: 26px;
		border-radius: 8px;
		font-weight: 700;
		font-size: 12px;
		--c: var(--role-data);
		color: var(--c);
		background: color-mix(in srgb, var(--c) 14%, transparent);
	}

	.slot.parity {
		--c: var(--role-parity);
	}

	.slot.cache {
		--c: var(--role-cache);
	}

	.ident {
		display: flex;
		flex-direction: column;
		min-width: 0;
		line-height: 1.25;
	}

	.model {
		font-weight: 550;
	}

	.model,
	.dev {
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	.dev {
		font-size: 11.5px;
	}

	.size {
		text-align: right;
		font-weight: 550;
	}

	.temp {
		justify-self: end;
		display: inline-flex;
		align-items: center;
		gap: 3px;
		height: 22px;
		padding: 0 8px;
		border-radius: 999px;
		font-size: 12px;
		background: var(--track);
		color: var(--muted);
		white-space: nowrap;
	}

	.temp.hot {
		color: var(--warn);
		background: color-mix(in srgb, var(--warn) 15%, transparent);
	}

	.temp.standby {
		color: var(--faint);
		font-size: 11px;
	}

	.usage {
		display: flex;
		align-items: center;
		gap: 10px;
	}

	.usage :global(.meter) {
		flex: 1;
	}

	.parity-note {
		display: inline-flex;
		align-items: center;
		gap: 5px;
		font-size: 12px;
		color: var(--role-parity);
	}

	.pct {
		width: 34px;
		text-align: right;
		font-weight: 600;
	}

	.free {
		font-size: 12px;
		text-align: right;
		white-space: nowrap;
	}

	.flag {
		text-align: right;
	}

	@media (max-width: 760px) {
		.row {
			grid-template-columns: 8px 26px minmax(0, 1fr) 54px minmax(70px, 1fr);
			gap: 8px;
		}

		.size,
		.free,
		.flag {
			display: none;
		}
	}
</style>
