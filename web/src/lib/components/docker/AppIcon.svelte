<script lang="ts">
	// An app's icon; its first letter when there is none (or no internet).
	import { iconOf } from '#lib/store.ts';

	let { image, name, size = 40 }: { image: string; name: string; size?: number } = $props();
	let url = $derived(iconOf(image));
	let failed = $state('');
</script>

{#if url && failed !== url}
	<img src={url} alt="" loading="lazy" referrerpolicy="no-referrer" style:--size="{size}px" onerror={() => (failed = url)} />
{:else}
	<span aria-hidden="true" style:--size="{size}px">{(name[0] ?? '?').toUpperCase()}</span>
{/if}

<style>
	img,
	span {
		width: var(--size);
		height: var(--size);
		flex: none;
		border-radius: var(--r-card);
	}

	img {
		object-fit: contain;
	}

	span {
		display: grid;
		place-items: center;
		background: var(--surface-2);
		font-size: calc(var(--size) * 0.45);
		font-weight: var(--fw-semibold);
	}
</style>
