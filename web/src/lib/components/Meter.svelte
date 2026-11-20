<script lang="ts">
	// Horizontal usage bar with a gradient fill. Turns amber/red as it fills up.
	let {
		pct,
		warnAt = 80,
		dangerAt = 92,
		size = 'md'
	}: { pct: number; warnAt?: number; dangerAt?: number; size?: 'sm' | 'md' | 'lg' } = $props();

	let clamped = $derived(Math.max(0, Math.min(100, pct)));
	let level = $derived(clamped >= dangerAt ? 'lvl-danger' : clamped >= warnAt ? 'lvl-warn' : 'lvl-ok');
</script>

<div
	class="meter {level} {size}"
	role="meter"
	aria-valuenow={Math.round(clamped)}
	aria-valuemin={0}
	aria-valuemax={100}
>
	<span style:width="{clamped}%"></span>
</div>

<style>
	.meter {
		height: 6px;
		border-radius: 999px;
		background: var(--track);
		overflow: hidden;
		min-width: 40px;
	}

	.sm {
		height: 4px;
	}

	.lg {
		height: 10px;
	}

	span {
		display: block;
		height: 100%;
		border-radius: 999px;
		background: linear-gradient(90deg, var(--accent), var(--accent-2));
		transition: width 0.6s cubic-bezier(0.2, 0.8, 0.2, 1);
	}

	.lg span {
		box-shadow: 0 0 16px -2px color-mix(in srgb, var(--accent) 60%, transparent);
	}

	.lvl-warn span {
		background: linear-gradient(90deg, #f59e0b, var(--warn));
	}

	.lvl-danger span {
		background: linear-gradient(90deg, #ef4444, var(--danger));
	}
</style>
