<script lang="ts">
	import ComingSoon from '#lib/components/ComingSoon.svelte';
	import AdminPasswordCard from '#lib/components/AdminPasswordCard.svelte';
</script>

<div class="grid">
	<AdminPasswordCard />
</div>

<ComingSoon title="시스템" items={['네트워크', '시간대·호스트 이름', '알림 (이메일, Discord, Telegram, ntfy)', 'A/B 업데이트', '웹 터미널, 로그']} />

<style>
	.grid {
		display: grid;
		grid-template-columns: repeat(auto-fit, minmax(min(100%, 24rem), 1fr));
		gap: var(--sp-4);
		margin-bottom: var(--sp-4);
	}
</style>
