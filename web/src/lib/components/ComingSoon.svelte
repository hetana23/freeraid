<script lang="ts">
	import Card from '#lib/ui/Card.svelte';

	let { title, items }: { title: string; items: string[] } = $props();
</script>

<h1 class="page-title">{title}</h1>
<Card title="준비 중">
	<p class="muted">이 화면은 아직 구현되지 않았습니다. 예정된 기능:</p>
	<ul>
		{#each items as item}<li>{item}</li>{/each}
	</ul>
</Card>

<style>
	.page-title {
		font-size: var(--fs-page-title);
		font-weight: var(--fw-semibold);
		margin-bottom: var(--sp-4);
	}

	ul {
		margin: var(--sp-2) 0 0;
		padding-left: var(--sp-4);
	}
</style>
