<script lang="ts">
	import Panel from './Panel.svelte';

	let { title, items }: { title: string; items: string[] } = $props();
</script>

<Panel {title}>
	{#snippet summary()}<span class="tag">준비 중</span>{/snippet}
	<div class="body">
		<p class="muted">이 화면은 아직 구현되지 않았습니다. 예정된 기능:</p>
		<ul>
			{#each items as item}<li>{item}</li>{/each}
		</ul>
	</div>
</Panel>

<style>
	.body {
		padding: 4px 16px 8px;
	}

	ul {
		margin: 0;
		padding-left: 18px;
		line-height: 1.8;
	}
</style>
