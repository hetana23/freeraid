<script lang="ts">
	// The Docker pages' own tabs, with the page's buttons on the right.
	import { page } from '$app/state';
	import type { Snippet } from 'svelte';

	let { children }: { children?: Snippet } = $props();
	const tabs = [
		['/apps', '내 앱'],
		['/apps/store', '앱 스토어'],
		['/apps/settings', 'Docker 설정']
	];
</script>

<div class="top">
	<nav aria-label="Docker">
		{#each tabs as [href, label] (href)}
			<a {href} aria-current={page.url.pathname === href ? 'page' : undefined}>{label}</a>
		{/each}
	</nav>
	{#if children}<div class="buttons">{@render children()}</div>{/if}
</div>

<style>
	.top,
	nav,
	.buttons {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: var(--sp-2);
	}

	.top {
		justify-content: space-between;
		margin-bottom: var(--sp-4);
	}

	nav {
		gap: var(--sp-1);
	}

	a {
		padding: var(--sp-2) var(--sp-3);
		border-radius: var(--r-control);
		color: var(--text-muted);
		font-size: var(--fs-card-title);
		font-weight: var(--fw-semibold);
		line-height: 1.2;
	}

	a:hover {
		color: var(--text);
	}

	a[aria-current] {
		background: var(--surface-2);
		color: var(--text);
	}
</style>
