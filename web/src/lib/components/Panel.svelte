<script lang="ts">
	import type { Snippet } from 'svelte';
	import type { LucideIcon } from '@lucide/svelte';
	import ChevronRight from '@lucide/svelte/icons/chevron-right';

	let {
		title,
		icon: Icon,
		href,
		summary,
		children
	}: {
		title: string;
		icon?: LucideIcon;
		href?: string;
		summary?: Snippet;
		children: Snippet;
	} = $props();
</script>

<section class="panel">
	<header>
		<svelte:element this={href ? 'a' : 'div'} class="title" {href}>
			{#if Icon}<span class="icon"><Icon size={15} strokeWidth={2.2} /></span>{/if}
			<span>{title}</span>
			{#if href}<ChevronRight size={14} class="chev" />{/if}
		</svelte:element>
		{#if summary}<div class="summary">{@render summary()}</div>{/if}
	</header>
	<div class="body">{@render children()}</div>
</section>

<style>
	.panel {
		background: var(--surface);
		border: 1px solid var(--border);
		border-radius: var(--radius-lg);
		box-shadow: var(--shadow);
		backdrop-filter: blur(12px);
		min-width: 0;
	}

	header {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 10px;
		padding: 14px 16px 8px;
	}

	.title {
		display: flex;
		align-items: center;
		gap: 9px;
		font-weight: 650;
		font-size: 14px;
		letter-spacing: -0.01em;
	}

	.icon {
		display: grid;
		place-items: center;
		width: 26px;
		height: 26px;
		border-radius: 8px;
		color: var(--accent);
		background: color-mix(in srgb, var(--accent) 14%, transparent);
	}

	.title :global(.chev) {
		color: var(--faint);
		transition: transform 0.15s ease;
	}

	a.title:hover :global(.chev) {
		color: var(--accent);
		transform: translateX(2px);
	}

	.summary {
		display: flex;
		align-items: center;
		gap: 6px;
		font-size: 12.5px;
		min-width: 0;
	}

	.body {
		padding: 0 8px 8px;
	}
</style>
