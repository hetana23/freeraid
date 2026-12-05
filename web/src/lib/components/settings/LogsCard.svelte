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
	let box: HTMLDivElement | undefined = $state();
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
	// "<time> <오류|경고|정보> <program>: <message>"
	const levels: Record<string, string> = { 오류: 'bad', 경고: 'warn', 정보: '' };
	const day = new Intl.DateTimeFormat('ko-KR', { month: 'long', day: 'numeric' });
	const clock = new Intl.DateTimeFormat('ko-KR', { hour: '2-digit', minute: '2-digit', second: '2-digit', hourCycle: 'h23' });
	let lines = $derived(
		log.split('\n').filter(Boolean).map((l) => {
			const m = /^(\S+) (오류|경고|정보) (.+?): (.*)$/.exec(l);
			const t = m && new Date(m[1]);
			return m && t ? { level: m[2], time: `${day.format(t)} ${clock.format(t)}`, from: m[3], text: m[4], on: m[3] === 'freeraid' } : { level: '정보', time: '', from: '', text: l, on: false };
		})
	);
	let shown = $derived.by(() => {
		const f = find.trim().toLowerCase();
		return f ? lines.filter((l) => `${l.time} ${l.level} ${l.from} ${l.text}`.toLowerCase().includes(f)) : lines;
	});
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
	<div class="log" bind:this={box}>
		{#each shown as l, i (i)}
			<p class={levels[l.level]} class:on={l.on}><span class="time">{l.time}</span><span class="level">{l.on ? '' : l.level}</span><span class="from">{l.on ? '' : l.from}</span><span>{l.text}</span></p>
		{:else}
			<p class="none">기록이 없습니다</p>
		{/each}
	</div>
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

	.log {
		max-height: 60vh;
		overflow: auto;
		margin: 0 0 var(--sp-2);
		font-size: var(--fs-caption);
		background: var(--bg);
		border-radius: var(--r-control);
	}

	.log p {
		display: grid;
		grid-template-columns: 8.5rem 2.5rem 7rem minmax(0, 1fr);
		gap: var(--sp-2);
		margin: 0;
		padding: 3px var(--sp-3);
		overflow-wrap: anywhere;
		font-variant-numeric: tabular-nums;
	}

	.log .none {
		display: block;
		padding: var(--sp-3);
	}

	.time,
	.from,
	.level {
		color: var(--text-muted);
	}

	.level {
		font-weight: var(--fw-semibold);
	}

	.bad {
		background: color-mix(in srgb, var(--danger) 12%, transparent);
	}

	.bad .level {
		color: var(--danger);
	}

	.warn .level {
		color: var(--warn);
	}

	.log .on {
		border-top: 1px solid var(--border);
		color: var(--ok);
	}

	@media (max-width: 40rem) {
		.log p {
			grid-template-columns: auto auto minmax(0, 1fr);
		}

		.log p span:last-child {
			grid-column: 1 / -1;
		}
	}

	.caption {
		font-size: var(--fs-caption);
		margin: 0;
	}

	.error {
		color: var(--danger);
	}
</style>
