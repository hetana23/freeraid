<script lang="ts">
	// §3.3 Status badge: dot + text, color and words together (R4).
	import type { Status } from '#lib/status.ts';

	let { status, label }: { status: Status; label: string } = $props();
</script>

<span class="badge {status}">
	<span class="dot" aria-hidden="true"></span>{label}
</span>

<style>
	.badge {
		--c: var(--text-muted);
		display: inline-flex;
		align-items: center;
		gap: var(--sp-1);
		padding: var(--badge-pad-y) var(--sp-2);
		border-radius: var(--r-pill);
		font-size: var(--fs-caption);
		font-weight: var(--fw-semibold);
		line-height: 1.5;
		white-space: nowrap;
		color: var(--c);
		background: color-mix(in srgb, var(--c) var(--status-tint), transparent);
	}

	.ok {
		--c: var(--ok);
	}

	.warn {
		--c: var(--warn);
	}

	.danger {
		--c: var(--danger);
	}

	.dot {
		width: var(--dot);
		height: var(--dot);
		border-radius: var(--r-pill);
		background: currentColor;
	}
</style>
