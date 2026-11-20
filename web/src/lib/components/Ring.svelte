<script lang="ts">
	// Circular gauge with the value in the middle.
	let {
		pct,
		label,
		sub = '',
		warnAt = 80,
		dangerAt = 92
	}: { pct: number; label: string; sub?: string; warnAt?: number; dangerAt?: number } = $props();

	const r = 30;
	const c = 2 * Math.PI * r;
	const uid = $props.id();

	let clamped = $derived(Math.max(0, Math.min(100, pct)));
	let level = $derived(clamped >= dangerAt ? 'lvl-danger' : clamped >= warnAt ? 'lvl-warn' : 'lvl-ok');
</script>

<div class="ring {level}">
	<svg viewBox="0 0 76 76" aria-hidden="true">
		<defs>
			<linearGradient id="g-{uid}" x1="0" y1="0" x2="1" y2="1">
				<stop offset="0%" class="s1" />
				<stop offset="100%" class="s2" />
			</linearGradient>
		</defs>
		<circle cx="38" cy="38" {r} class="track" />
		<circle
			cx="38"
			cy="38"
			{r}
			class="value"
			stroke="url(#g-{uid})"
			stroke-dasharray={c}
			stroke-dashoffset={c * (1 - clamped / 100)}
		/>
	</svg>
	<div class="center">
		<b>{Math.round(clamped)}<small>%</small></b>
	</div>
	<div class="caption">
		<span>{label}</span>
		{#if sub}<span class="faint">{sub}</span>{/if}
	</div>
</div>

<style>
	.ring {
		position: relative;
		display: flex;
		flex-direction: column;
		align-items: center;
		gap: 6px;
	}

	svg {
		width: 76px;
		height: 76px;
		transform: rotate(-90deg);
	}

	circle {
		fill: none;
		stroke-width: 7;
	}

	.track {
		stroke: var(--track);
	}

	.value {
		stroke-linecap: round;
		transition: stroke-dashoffset 0.6s cubic-bezier(0.2, 0.8, 0.2, 1);
	}

	.s1 {
		stop-color: var(--accent);
	}

	.s2 {
		stop-color: var(--accent-2);
	}

	.lvl-warn .s1,
	.lvl-warn .s2 {
		stop-color: var(--warn);
	}

	.lvl-danger .s1,
	.lvl-danger .s2 {
		stop-color: var(--danger);
	}

	.center {
		position: absolute;
		top: 0;
		height: 76px;
		display: grid;
		place-items: center;
	}

	.center b {
		font-size: 18px;
		font-weight: 700;
		letter-spacing: -0.02em;
	}

	.center small {
		font-size: 11px;
		font-weight: 600;
		color: var(--muted);
		margin-left: 1px;
	}

	.caption {
		display: flex;
		flex-direction: column;
		align-items: center;
		font-size: 12px;
		line-height: 1.3;
	}

	.caption span:first-child {
		font-weight: 600;
	}

	.caption .faint {
		font-size: 11px;
	}
</style>
