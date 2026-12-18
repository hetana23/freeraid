<script lang="ts">
	// A VM's screen on a page of its own, for a separate window or tab:
	// /console?vm=<name>. Logged-out visitors go to the login page and back.
	import { api } from '#lib/api.ts';
	import VMConsole from '#lib/components/VMConsole.svelte';

	const name = typeof location === 'undefined' ? '' : (new URLSearchParams(location.search).get('vm') ?? '');
	let ready = $state(false);
	let windows = $state(false);
	let error = $state('');

	$effect(() => {
		api.authStatus().then(
			(s) => {
				if (s.enabled && !s.loggedIn && (!s.trusted || s.setupRequired)) {
					location.assign(`/login?next=${encodeURIComponent(location.pathname + location.search)}`);
					return;
				}
				api.vms().then(
					(l) => {
						const v = l.find((x) => x.name === name);
						if (!v) error = `가상 머신 "${name}" 이(가) 없습니다`;
						else ((windows = v.os === 'windows'), (ready = true));
					},
					(e) => (error = e instanceof Error ? e.message : String(e))
				);
			},
			() => (error = 'NAS 에 연결하지 못했습니다')
		);
	});
</script>

{#if ready}
	<VMConsole {name} {windows} standalone />
{:else}
	<main class="wait">
		<p class:muted={!error} role="status">{error || '불러오는 중…'}</p>
		{#if error}<a href="/vms">VM 목록으로</a>{/if}
	</main>
{/if}

<style>
	.wait {
		display: grid;
		place-content: center;
		gap: var(--sp-2);
		height: 100vh;
		text-align: center;
	}
</style>
