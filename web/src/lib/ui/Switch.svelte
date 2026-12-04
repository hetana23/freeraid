<script lang="ts">
	// A bare switch for tables and forms (Toggle.svelte has a label).
	import type { HTMLButtonAttributes } from 'svelte/elements';

	let { checked, label, ...rest }: { checked: boolean; label: string } & HTMLButtonAttributes = $props();
</script>

<button type="button" role="switch" aria-checked={checked} aria-label={label} {...rest}></button>

<style>
	button {
		position: relative;
		flex: none;
		width: var(--toggle-w);
		height: var(--toggle-h);
		padding: 0;
		border: 0;
		border-radius: var(--r-pill);
		background: var(--border);
		vertical-align: middle;
		cursor: pointer;
	}

	button::after {
		content: '';
		position: absolute;
		top: 2px;
		left: 2px;
		width: var(--toggle-knob);
		height: var(--toggle-knob);
		border-radius: var(--r-pill);
		background: #fff;
	}

	button[aria-checked='true'] {
		background: var(--ok);
	}

	button[aria-checked='true']::after {
		left: calc(100% - var(--toggle-knob) - 2px);
	}

	button:disabled {
		opacity: var(--disabled-opacity);
		cursor: not-allowed;
	}
</style>
