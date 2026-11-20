<script lang="ts">
	// §3.1 Card: title + collapse button, flat surface, no shadow.
	// Decision (not in the guide): the collapsed state is remembered per card in
	// localStorage, since the dashboard stays open for long periods.
	import type { Snippet } from 'svelte';
	import ChevronDown from '@lucide/svelte/icons/chevron-down';

	let {
		title,
		storageKey = '',
		defaultCollapsed = false,
		actions,
		children
	}: {
		title: string;
		storageKey?: string; // set to persist the collapsed state
		defaultCollapsed?: boolean;
		actions?: Snippet; // extra header buttons, left of the collapse button
		children: Snippet;
	} = $props();

	const id = $props.id();
	const key = () => `freeraid.card.${storageKey}.collapsed`;

	function load(): boolean {
		if (!storageKey) return defaultCollapsed;
		try {
			const v = localStorage.getItem(key());
			return v === null ? defaultCollapsed : v === '1';
		} catch {
			return defaultCollapsed;
		}
	}

	let collapsed = $state(load());

	function toggle() {
		collapsed = !collapsed;
		if (!storageKey) return;
		try {
			localStorage.setItem(key(), collapsed ? '1' : '0');
		} catch {
			// storage unavailable (private mode etc.) — state just isn't remembered
		}
	}
</script>

<section class="card" aria-labelledby="{id}-title">
	<header class="card__header">
		<h2 class="card__title" id="{id}-title">
			<button type="button" class="title-btn" aria-expanded={!collapsed} aria-controls="{id}-body" onclick={toggle}>
				{title}
			</button>
		</h2>
		<div class="card__actions">
			{#if actions}{@render actions()}{/if}
			<button
				type="button"
				class="icon-btn"
				class:collapsed
				aria-label={collapsed ? `${title} 펼치기` : `${title} 접기`}
				aria-expanded={!collapsed}
				aria-controls="{id}-body"
				onclick={toggle}
			>
				<ChevronDown />
			</button>
		</div>
	</header>
	<div class="card__body" id="{id}-body" hidden={collapsed}>
		{@render children()}
	</div>
</section>

<style>
	.card {
		background: var(--surface);
		border: 1px solid var(--border);
		border-radius: var(--r-card);
		padding: var(--sp-4);
		min-width: 0;
	}

	.card__header {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: var(--sp-2);
		height: var(--card-header-h);
	}

	.card__title {
		font-size: var(--fs-card-title);
		font-weight: var(--fw-semibold);
		text-transform: uppercase;
		letter-spacing: 0.04em;
		color: var(--text-muted);
		min-width: 0;
	}

	.title-btn {
		padding: 0;
		border: 0;
		background: none;
		color: inherit;
		font: inherit;
		letter-spacing: inherit;
		text-transform: inherit;
		cursor: pointer;
		border-radius: var(--r-control);
		transition: color var(--duration) ease-out;
	}

	.title-btn:hover {
		color: var(--text);
	}

	.card__actions {
		display: flex;
		align-items: center;
		gap: var(--sp-1);
	}

	.icon-btn {
		display: grid;
		place-items: center;
		width: var(--icon-btn);
		height: var(--icon-btn);
		padding: 0;
		border: 0;
		border-radius: var(--r-control);
		background-color: transparent;
		color: var(--text-muted);
		cursor: pointer;
		transition:
			background-color var(--duration) ease-out,
			color var(--duration) ease-out;
	}

	.icon-btn:hover {
		background-color: var(--surface-2);
		color: var(--text);
	}

	/* Rotation is a transform, not a transition (§3 allows only color transitions). */
	.icon-btn.collapsed :global(svg) {
		rotate: -90deg;
	}

	.card__body {
		margin-top: var(--sp-3);
	}
</style>
