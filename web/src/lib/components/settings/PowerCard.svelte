<script lang="ts">
	// Wake-on-LAN. Restart and shut down are in the header menu.
	import { api } from '#lib/api.ts';
	import Card from '#lib/ui/Card.svelte';

	let { writable }: { writable: boolean } = $props();
	let error = $state('');

	// Wake-on-LAN (installed OS only).
	let wake = $state<{ enabled: boolean; macs: string[] } | null>(null);
	$effect(() => {
		api.wake().then((w) => (wake = w), () => {});
	});
	async function setWake(on: boolean) {
		error = '';
		try {
			wake = await api.setWake(on);
		} catch (e) {
			error = e instanceof Error ? e.message : String(e);
			wake = await api.wake().catch(() => null);
		}
	}
</script>

<Card title="전원">
	<div class="form">
		{#if wake}
			<label class="check"><input type="checkbox" checked={wake.enabled} disabled={!writable || !wake.macs.length} onchange={(e) => setWake(e.currentTarget.checked)} /> 네트워크로 켜기 (Wake-on-LAN)</label>
			<p class="caption muted">
				{#if wake.macs.length}꺼져 있을 때 휴대폰이나 PC 의 Wake-on-LAN 앱으로 켤 수 있습니다. 앱에 넣을 MAC 주소: <span class="mono">{wake.macs.join(', ')}</span>. BIOS 설정에서도 켜야 하는 PC 가 있습니다.{:else}이 PC 의 랜 포트는 지원하지 않습니다.{/if}
			</p>
		{/if}
		{#if error}<p class="caption error" role="alert">{error}</p>{/if}
		<p class="caption muted">다시 시작과 종료는 화면 오른쪽 위 메뉴에 있습니다.</p>
	</div>
</Card>

<style>
	.form {
		display: grid;
		gap: var(--sp-3);
	}

	.check {
		display: flex;
		gap: var(--sp-2);
		align-items: flex-start;
	}

	.caption {
		font-size: var(--fs-caption);
		margin: 0;
	}

	.mono {
		font-family: Consolas, 'Cascadia Mono', Menlo, ui-monospace, monospace; /* Korean Windows fonts draw \ as ₩ */
	}

	.error {
		color: var(--danger);
	}
</style>
