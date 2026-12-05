<script lang="ts">
	// System logs since the last boot (they live in RAM).
	import { api } from '#lib/api.ts';
	import Card from '#lib/ui/Card.svelte';
	import Button from '#lib/ui/Button.svelte';

	const sources = [
		['errors', '경고와 오류'],
		['saved', '보관된 경고와 오류'],
		['freeraid', 'freeRaid'],
		['shares', '공유 폴더'],
		['apps', '앱 (Docker)'],
		['vms', '가상 머신'],
		['network', '네트워크'],
		['kernel', '하드웨어·커널'],
		['all', '전체']
	] as const;
	let source = $state<string>('errors');
	let find = $state('');
	let log = $state('');
	let error = $state('');
	let box: HTMLPreElement | undefined = $state();
	async function load(src: string) {
		error = '';
		try {
			const t = (await api.logs(src)).log;
			if (src !== source) return; // another one was chosen meanwhile
			log = t;
			requestAnimationFrame(() => box?.scrollTo(0, box.scrollHeight)); // newest at the bottom
		} catch (e) {
			error = e instanceof Error ? e.message : String(e);
		}
	}
	$effect(() => {
		load(source);
	});
	let shown = $derived(find.trim() ? log.split('\n').filter((l) => l.toLowerCase().includes(find.trim().toLowerCase())).join('\n') : log);
	function download() {
		const a = document.createElement('a');
		a.href = URL.createObjectURL(new Blob([log], { type: 'text/plain' }));
		a.download = `freeraid-log-${source}.txt`;
		a.click();
		URL.revokeObjectURL(a.href);
	}
</script>

<Card title="시스템 로그">
	<div class="bar">
		<select bind:value={source} aria-label="로그 종류">{#each sources as [id, label] (id)}<option value={id}>{label}</option>{/each}</select>
		<input type="search" bind:value={find} placeholder="찾기" aria-label="로그에서 찾기" />
		<Button onclick={() => load(source)}>새로 고침</Button>
		<Button disabled={!log} onclick={download}>파일로 저장</Button>
	</div>
	{#if error}<p class="error" role="alert">{error}</p>{/if}
	<pre bind:this={box}>{shown || '기록이 없습니다'}</pre>
	<p class="caption muted">{source === 'saved' ? '다시 시작해도 남는 기록입니다 (최근 500줄). 갑자기 꺼진 원인을 찾을 때 보세요.' : '마지막으로 켜진 뒤의 최근 500줄입니다. 경고와 오류는 어레이에 따로 보관합니다.'}</p>
</Card>

<style>
	.bar {
		display: flex;
		flex-wrap: wrap;
		gap: var(--sp-2);
		margin-bottom: var(--sp-3);
	}

	input {
		flex: 1;
		min-width: 8rem;
	}

	pre {
		max-height: 60vh;
		overflow: auto;
		margin: 0 0 var(--sp-2);
		padding: var(--sp-2);
		font-size: var(--fs-caption);
		white-space: pre-wrap;
		overflow-wrap: anywhere;
		background: var(--bg);
		border-radius: var(--r-control);
	}

	.caption {
		font-size: var(--fs-caption);
		margin: 0;
	}

	.error {
		color: var(--danger);
	}
</style>
