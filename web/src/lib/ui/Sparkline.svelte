<script lang="ts">
	// Small trend line for recent samples (guide §4 NETWORK, optional).
	// A data line, not decoration: no fill, no gradient (R7).
	let { values, label }: { values: number[]; label: string } = $props();

	const W = 100;
	const H = 24;

	let points = $derived.by(() => {
		if (values.length < 2) return '';
		// Scale to the observed range so small changes stay visible.
		const min = Math.min(...values);
		const span = Math.max(...values) - min || 1;
		const step = W / (values.length - 1);
		return values.map((v, i) => `${i * step},${H - ((v - min) / span) * (H - 2) - 1}`).join(' ');
	});
</script>

<svg viewBox="0 0 {W} {H}" preserveAspectRatio="none" role="img" aria-label={label}>
	{#if points}
		<polyline {points} vector-effect="non-scaling-stroke" />
	{/if}
</svg>

<style>
	svg {
		display: block;
		width: 100%;
		height: var(--sp-6);
	}

	polyline {
		fill: none;
		stroke: var(--text-muted);
		stroke-width: var(--icon-stroke);
		stroke-linejoin: round;
	}
</style>
