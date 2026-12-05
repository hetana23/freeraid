<script lang="ts">
	// Who signed in, and who tried to.
	import { api, type Login } from '#lib/api.ts';
	import Card from '#lib/ui/Card.svelte';
	import DataTable from '#lib/ui/DataTable.svelte';
	import StatusBadge from '#lib/ui/StatusBadge.svelte';

	let list = $state<Login[]>([]);
	let all = $state(false);
	$effect(() => {
		const load = () => api.logins().then((l) => (list = l), () => {});
		load();
		const t = setInterval(load, 30000);
		return () => clearInterval(t);
	});
	const via = { web: '관리 화면', recovery: '복구 키', ssh: 'SSH' };
	const when = (t: string) => new Date(t).toLocaleString('ko-KR', { month: 'long', day: 'numeric', hour: '2-digit', minute: '2-digit' });
</script>

<div class="wide"><Card title="로그인 기록">
	{#if list.length}
		<DataTable caption="로그인 기록" columns={[{ label: '결과' }, { label: '시간' }, { label: '방법' }, { label: '접속한 주소' }]} rows={all ? list : list.slice(0, 8)} key={(l) => l.time + l.address + l.via}>
			{#snippet row(l)}
				<td><StatusBadge status={l.ok ? 'ok' : 'warn'} label={l.ok ? '성공' : l.count > 1 ? `실패 ${l.count}번` : '실패'} /></td>
				<td>{when(l.time)}</td>
				<td>{via[l.via]}</td>
				<td class="mono">{l.address}</td>
			{/snippet}
		</DataTable>
		{#if list.length > 8}<button class="more" onclick={() => (all = !all)}>{all ? '접기' : `모두 보기 (${list.length})`}</button>{/if}
	{:else}
		<p class="muted">아직 기록이 없습니다.</p>
	{/if}
</Card></div>

<style>
	.wide {
		grid-column: 1 / -1;
		min-width: 0;
	}

	.mono {
		font-family: Consolas, 'Cascadia Mono', Menlo, ui-monospace, monospace; /* Korean Windows fonts draw \ as ₩ */
		font-size: var(--fs-caption);
	}

	.more {
		margin-top: var(--sp-2);
		padding: 0;
		border: 0;
		background: none;
		color: var(--text-muted);
		font: inherit;
		font-size: var(--fs-caption);
		cursor: pointer;
	}

	p {
		margin: 0;
	}
</style>
