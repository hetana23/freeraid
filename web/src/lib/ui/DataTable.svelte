<script lang="ts" generics="T">
	// §3.4 Data table: 36px rows, tinted header, hover row, no stripes.
	// Numeric columns are right-aligned with tabular numbers.
	import type { Snippet } from 'svelte';
	import type { Column } from './types.ts';

	let {
		columns,
		rows,
		key,
		row,
		caption
	}: {
		columns: Column[];
		rows: T[];
		key: (item: T) => string;
		row: Snippet<[T]>; // renders the <td> cells for one item
		caption: string; // accessible name of the table
	} = $props();
</script>

<div class="wrap">
	<table>
		<caption class="visually-hidden">{caption}</caption>
		<thead>
			<tr>
				{#each columns as col (col.label)}
					<th scope="col" class:num={col.numeric}>
						<span class:visually-hidden={col.hideLabel}>{col.label}</span>
					</th>
				{/each}
			</tr>
		</thead>
		<tbody>
			{#each rows as item (key(item))}
				<tr>{@render row(item)}</tr>
			{/each}
		</tbody>
	</table>
</div>

<style>
	/* Tables may scroll horizontally inside themselves; the page never does (§2). */
	.wrap {
		overflow-x: auto;
		border: 1px solid var(--border);
		border-radius: var(--r-control);
	}

	table {
		width: 100%;
		border-collapse: collapse;
		font-size: var(--fs-body);
		white-space: nowrap;
	}

	th {
		height: var(--row-h);
		padding: 0 var(--sp-3);
		background: var(--surface-2);
		color: var(--text-muted);
		font-size: var(--fs-caption);
		font-weight: var(--fw-semibold);
		text-transform: uppercase;
		letter-spacing: 0.04em;
		text-align: left;
	}

	th.num {
		text-align: right;
	}

	tbody tr {
		transition: background-color var(--duration) ease-out;
	}

	tbody tr:hover {
		background-color: var(--surface-2);
	}

	tbody :global(td) {
		height: var(--row-h);
		padding: 0 var(--sp-3);
		border-top: 1px solid var(--border);
	}

	tbody :global(td.num) {
		text-align: right;
		font-variant-numeric: tabular-nums;
	}
</style>
