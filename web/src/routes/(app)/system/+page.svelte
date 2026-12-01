<script lang="ts">
	import ComingSoon from '#lib/components/ComingSoon.svelte';
	import AdminPasswordCard from '#lib/components/AdminPasswordCard.svelte';
	import SSHCard from '#lib/components/SSHCard.svelte';
	import NameTimeCard from '#lib/components/NameTimeCard.svelte';
	import TLSCard from '#lib/components/TLSCard.svelte';
	import NotifyCard from '#lib/components/NotifyCard.svelte';
	import UpdateCard from '#lib/components/UpdateCard.svelte';
	import { api } from '#lib/api.ts';

	let username = $state('');
	$effect(() => {
		api.authStatus().then((s) => (username = s.username), () => {});
	});
</script>

<div class="grid">
	<UpdateCard />
	<AdminPasswordCard {username} />
	<SSHCard />
	<NameTimeCard />
	<TLSCard />
	<NotifyCard />
</div>

<ComingSoon title="시스템" items={['네트워크', '웹 터미널, 로그']} />

<style>
	.grid {
		display: grid;
		grid-template-columns: repeat(auto-fit, minmax(min(100%, 24rem), 1fr));
		gap: var(--sp-4);
		margin-bottom: var(--sp-4);
	}
</style>
