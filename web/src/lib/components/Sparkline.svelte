<script lang="ts">
	// Tiny area chart for recent samples (0–100). Purely decorative trend view;
	// exact values are shown next to it.
	let { values, max = 100 }: { values: number[]; max?: number } = $props();

	const W = 200;
	const H = 40;
	const uid = $props.id();

	let points = $derived.by(() => {
		if (values.length < 2) return '';
		const step = W / (values.length - 1);
		return values
			.map((v, i) => `${(i * step).toFixed(1)},${(H - (Math.min(v, max) / max) * (H - 4) - 2).toFixed(1)}`)
			.join(' ');
	});
</script>

<svg viewBox="0 0 {W} {H}" preserveAspectRatio="none" aria-hidden="true">
	<defs>
		<linearGradient id="a-{uid}" x1="0" y1="0" x2="0" y2="1">
			<stop offset="0%" stop-color="var(--accent)" stop-opacity="0.35" />
			<stop offset="100%" stop-color="var(--accent)" stop-opacity="0" />
		</linearGradient>
	</defs>
	{#if points}
		<polygon points="0,{H} {points} {W},{H}" fill="url(#a-{uid})" />
		<polyline {points} fill="none" stroke="var(--accent)" stroke-width="1.6" vector-effect="non-scaling-stroke" stroke-linejoin="round" />
	{/if}
</svg>

<style>
	svg {
		display: block;
		width: 100%;
		height: 40px;
	}
</style>
