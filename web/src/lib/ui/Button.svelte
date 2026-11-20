<script lang="ts">
	// §3.5 Button. Primary is allowed once per screen (R3) — callers are responsible.
	import type { Snippet } from 'svelte';
	import type { HTMLButtonAttributes } from 'svelte/elements';

	let {
		variant = 'secondary',
		children,
		...rest
	}: {
		variant?: 'primary' | 'secondary' | 'danger' | 'icon';
		children: Snippet;
	} & HTMLButtonAttributes = $props();
</script>

<button type="button" class="btn {variant}" {...rest}>{@render children()}</button>

<style>
	.btn {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		gap: var(--sp-2);
		height: var(--control-h);
		padding: 0 var(--sp-3);
		border: 1px solid var(--border);
		border-radius: var(--r-control);
		background: transparent;
		color: var(--text);
		font-size: var(--fs-body);
		font-weight: var(--fw-semibold);
		white-space: nowrap;
		cursor: pointer;
		transition:
			background-color var(--duration) ease-out,
			color var(--duration) ease-out,
			border-color var(--duration) ease-out;
	}

	.btn:hover:not(:disabled) {
		background-color: var(--surface-2);
	}

	.btn:disabled {
		cursor: not-allowed;
		opacity: var(--disabled-opacity);
	}

	.primary {
		border-color: transparent;
		background: var(--accent-gradient);
		color: var(--on-accent);
	}

	.primary:hover:not(:disabled) {
		/* Keep the gradient; signal hover with the border instead of a new color. */
		background: var(--accent-gradient);
		border-color: var(--text);
	}

	.danger {
		border-color: var(--danger);
		color: var(--danger);
	}

	.danger:hover:not(:disabled) {
		background-color: color-mix(in srgb, var(--danger) var(--status-tint), transparent);
	}

	.icon {
		width: var(--icon-btn);
		height: var(--icon-btn);
		padding: 0;
		border-color: transparent;
		color: var(--text-muted);
	}

	.icon:hover:not(:disabled) {
		color: var(--text);
	}
</style>
