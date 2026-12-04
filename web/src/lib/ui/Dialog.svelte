<script lang="ts">
	// A modal window: title, content, buttons. Escape closes it.
	import type { Snippet } from 'svelte';

	let {
		title,
		wide = false,
		onclose,
		actions,
		children
	}: { title: string; wide?: boolean; onclose: () => void; actions?: Snippet; children: Snippet } = $props();
	let dialog: HTMLDialogElement;
	$effect(() => dialog.showModal());
</script>

<dialog bind:this={dialog} class:wide {onclose} aria-label={title}>
	<h2>{title}</h2>
	<div class="body">{@render children()}</div>
	{#if actions}<footer>{@render actions()}</footer>{/if}
</dialog>

<style>
	dialog {
		width: min(92vw, 30rem);
		max-height: 88vh;
		padding: var(--sp-4);
		border: 1px solid var(--border);
		border-radius: var(--r-card);
		background: var(--surface);
		color: var(--text);
		word-break: keep-all;
	}

	dialog[open] {
		display: flex;
		flex-direction: column;
		gap: var(--sp-3);
	}

	dialog::backdrop {
		background: rgb(0 0 0 / 0.6);
	}

	.wide {
		width: min(96vw, 64rem);
	}

	h2 {
		font-size: var(--fs-card-title);
		font-weight: var(--fw-semibold);
	}

	.body {
		display: grid;
		gap: var(--sp-3);
		min-height: 0;
		overflow: auto;
	}

	footer {
		display: flex;
		flex-wrap: wrap;
		justify-content: flex-end;
		gap: var(--sp-2);
	}
</style>
