<script lang="ts">
	// §3.2 Usage bar. Fill color follows the value: ok < warnAt ≤ warn < dangerAt ≤ danger.
	import { USAGE_DANGER, USAGE_WARN, usageStatus } from '#lib/status.ts';

	let {
		value,
		label = '',
		detail = '',
		warnAt = USAGE_WARN,
		dangerAt = USAGE_DANGER,
		thin = false
	}: {
		value: number; // percent 0–100
		label?: string; // shown on the left; omit for a bare bar (e.g. inside a table)
		detail?: string; // replaces the percentage on the right, e.g. "19.5 / 32 GB"
		warnAt?: number;
		dangerAt?: number;
		thin?: boolean;
	} = $props();

	let pct = $derived(Math.max(0, Math.min(100, value)));
	let status = $derived(usageStatus(pct, warnAt, dangerAt));
</script>

<div class="usage">
	{#if label}
		<div class="label">
			<span class="muted">{label}</span>
			<span class="value">{detail || `${Math.round(pct)}%`}</span>
		</div>
	{/if}
	<div
		class="track"
		class:thin
		role="progressbar"
		aria-label={label || undefined}
		aria-valuenow={Math.round(pct)}
		aria-valuemin={0}
		aria-valuemax={100}
	>
		<div class="fill {status}" style:width="{pct}%"></div>
	</div>
</div>

<style>
	.usage {
		display: flex;
		flex-direction: column;
		gap: var(--sp-1);
		min-width: 0;
	}

	.label {
		display: flex;
		justify-content: space-between;
		gap: var(--sp-2);
	}

	.value {
		color: var(--text);
		font-weight: var(--fw-semibold);
		font-variant-numeric: tabular-nums;
	}

	.track {
		height: var(--bar-h);
		border-radius: var(--r-pill);
		background: var(--surface-2);
		overflow: hidden;
	}

	.track.thin {
		height: var(--bar-h-thin);
	}

	.fill {
		height: 100%;
		border-radius: var(--r-pill);
		background: var(--ok);
	}

	.fill.warn {
		background: var(--warn);
	}

	.fill.danger {
		background: var(--danger);
	}
</style>
