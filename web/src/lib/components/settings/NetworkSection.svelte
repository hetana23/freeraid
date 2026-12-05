<script lang="ts">
	// Network section: one card per interface (read-only card when the
	// network settings are not available, e.g. in development).
	import { api, type NetworkStatus } from '#lib/api.ts';
	import NetworkCard from './NetworkCard.svelte';
	import NetworkInfoCard from './NetworkInfoCard.svelte';

	let { writable }: { writable: boolean } = $props();
	let st = $state<NetworkStatus | null>(null);
	let unavailable = $state(false);
	let gen = $state(0); // remount the cards after a change (fresh form values)
	function load() {
		api.networkStatus().then((s) => ((st = s), gen++), () => (unavailable = true));
	}
	$effect(load);
</script>

{#if unavailable}
	<div class="grid"><NetworkInfoCard /></div>
{:else if st}
	{#if st.pending && !st.links.some((l) => l.mac.toLowerCase() === st?.change?.mac?.toLowerCase())}
		<p class="caption warn">확인을 기다리는 네트워크 변경이 있습니다 ({new Date(st.pending).toLocaleTimeString('ko-KR')} 까지). 확인하지 않으면 원래대로 돌아갑니다.</p>
	{/if}
	{#each st.warnings ?? [] as w}<p class="caption warn">{w}</p>{/each}
	{#key gen}
		<div class="grid">
			{#each st.links as l, i (l.mac)}<NetworkCard link={l} links={st.links} index={i} dns={st.dns} {writable} waiting={st.change?.mac?.toLowerCase() === l.mac.toLowerCase() ? st.change : null} onchange={() => setTimeout(load, 4000)} />{/each}
		</div>
	{/key}
	<p class="caption muted note">IP 를 잘못 바꿔 이 화면에 들어올 수 없게 되면, 서버에 모니터와 키보드를 연결하세요. 화면에 지금 주소와 "네트워크를 처음 상태로 되돌리기" 메뉴가 나옵니다.</p>
{/if}

<style>
	.grid {
		display: grid;
		grid-template-columns: repeat(auto-fill, minmax(min(100%, 28rem), 1fr));
		gap: var(--sp-4);
		align-items: start;
	}

	.caption {
		font-size: var(--fs-caption);
		margin: 0 0 var(--sp-3);
	}

	.note {
		margin-top: var(--sp-3);
	}

	.warn {
		color: var(--warn);
	}
</style>
