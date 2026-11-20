<script lang="ts">
	// §3.6 Toggle switch: label left, switch right, role="switch".
	let {
		checked = $bindable(false),
		label,
		disabled = false
	}: { checked?: boolean; label: string; disabled?: boolean } = $props();

	const id = $props.id();
</script>

<div class="toggle" class:disabled>
	<label for={id} id="{id}-label">{label}</label>
	<button
		{id}
		type="button"
		role="switch"
		aria-labelledby="{id}-label"
		aria-checked={checked}
		{disabled}
		class="switch"
		class:on={checked}
		onclick={() => (checked = !checked)}
	>
		<span class="knob" aria-hidden="true"></span>
	</button>
</div>

<style>
	.toggle {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: var(--sp-3);
		min-height: var(--control-h);
	}

	.disabled {
		opacity: var(--disabled-opacity);
	}

	.switch {
		position: relative;
		width: var(--toggle-w);
		height: var(--toggle-h);
		padding: 0;
		border: 1px solid var(--border);
		border-radius: var(--r-pill);
		background-color: var(--surface-2);
		cursor: pointer;
		flex: none;
		transition:
			background-color var(--duration) ease-out,
			border-color var(--duration) ease-out;
	}

	.switch:disabled {
		cursor: not-allowed;
	}

	.switch:hover:not(:disabled) {
		border-color: var(--text-muted);
	}

	.switch.on {
		background-color: var(--accent);
		border-color: var(--accent);
	}

	.knob {
		position: absolute;
		top: 50%;
		/* centered vertically and horizontally inside the 1px border */
		left: calc((var(--toggle-h) - var(--toggle-knob)) / 2 - 1px);
		width: var(--toggle-knob);
		height: var(--toggle-knob);
		border-radius: var(--r-pill);
		background-color: var(--text);
		translate: 0 -50%;
	}

	.on .knob {
		left: calc(var(--toggle-w) - var(--toggle-knob) - (var(--toggle-h) - var(--toggle-knob)) / 2 - 1px);
		background-color: var(--on-accent);
	}
</style>
