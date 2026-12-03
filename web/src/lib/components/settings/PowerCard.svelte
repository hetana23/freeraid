<script lang="ts">
	// Restart and shut down. Both stop the array in order first (apps →
	// shares → disks) on the server side.
	import { api } from '#lib/api.ts';
	import { useJobs } from '#lib/live.svelte.ts';
	import Card from '#lib/ui/Card.svelte';
	import Button from '#lib/ui/Button.svelte';

	let { writable }: { writable: boolean } = $props();
	const jobs = useJobs();
	let running = $derived((jobs.data ?? []).find((j) => j.state === 'running') ?? null);
	let confirming = $state<'reboot' | 'shutdown' | null>(null);
	let understood = $state(false);
	let error = $state('');
	let notice = $state('');

	// Wake-on-LAN (installed OS only).
	let wake = $state<{ enabled: boolean; macs: string[] } | null>(null);
	$effect(() => {
		api.wake().then((w) => (wake = w), () => {});
	});
	let wakesAt = $state(''); // scheduled power: on again by itself
	async function setWake(on: boolean) {
		error = notice = '';
		try {
			wake = await api.setWake(on);
		} catch (e) {
			error = e instanceof Error ? e.message : String(e);
			wake = await api.wake().catch(() => null);
		}
	}

	async function go() {
		error = '';
		try {
			if (confirming === 'reboot') {
				await api.reboot();
				notice = '다시 시작하는 중입니다. 1~2분 뒤 이 페이지를 새로 고치세요.';
			} else {
				await api.shutdown();
				notice = '종료하는 중입니다. 다시 켜려면 서버의 전원 버튼을 누르세요.';
			}
			confirming = null;
		} catch (e) {
			error = e instanceof Error ? e.message : String(e);
		}
	}
	function ask(what: 'reboot' | 'shutdown') {
		confirming = what;
		understood = false;
		error = notice = '';
		wakesAt = '';
		if (what === 'shutdown') api.powerSchedule().then((p) => (wakesAt = p.off ? p.on : ''), () => {});
	}
</script>

<Card title="전원">
	<div class="form">
		<div class="row">
			<Button disabled={!writable || !!running} onclick={() => ask('reboot')}>다시 시작…</Button>
			<Button variant="danger" disabled={!writable || !!running} onclick={() => ask('shutdown')}>종료…</Button>
		</div>
		{#if running}<p class="caption warn">작업이 실행 중입니다 — 끝난 뒤에 다시 시작·종료할 수 있습니다.</p>{/if}
		<p class="caption muted">앱 → 공유 → 디스크 순서로 안전하게 멈춘 뒤 다시 시작하거나 끕니다.</p>
		{#if wake}
			<label class="check"><input type="checkbox" checked={wake.enabled} disabled={!writable || !wake.macs.length} onchange={(e) => setWake(e.currentTarget.checked)} /> 네트워크로 켜기 (Wake-on-LAN)</label>
			<p class="caption muted">
				{#if wake.macs.length}꺼져 있을 때 휴대폰이나 PC 의 Wake-on-LAN 앱으로 켤 수 있습니다. 앱에 넣을 MAC 주소: <span class="mono">{wake.macs.join(', ')}</span>. BIOS 설정에서도 켜야 하는 PC 가 있습니다.{:else}이 PC 의 랜 포트는 지원하지 않습니다.{/if}
			</p>
		{/if}
		{#if confirming}
			<div class="panel" role="dialog" aria-label={confirming === 'reboot' ? '다시 시작 확인' : '종료 확인'}>
				<p>{confirming === 'reboot' ? '서버를 다시 시작할까요? 1~2분 동안 공유 폴더·앱·이 화면을 쓸 수 없습니다.' : '서버를 끌까요? 공유 폴더·앱·이 화면을 쓸 수 없게 됩니다.'}</p>
				{#if confirming === 'shutdown'}
					<label class="check caption"><input type="checkbox" bind:checked={understood} /> {wakesAt ? `예약 전원에 따라 다음 ${wakesAt}에 저절로 켜진다는 것을 압니다. 그 전에 켜려면 전원 버튼을 눌러야 합니다` : '다시 켜려면 서버 앞에서 전원 버튼을 눌러야 한다는 것을 압니다'}</label>
					{#if wakesAt}<p class="caption warn">PC 를 열어 부품을 만지려면 전원 케이블을 뽑으세요.</p>{/if}
				{/if}
				<div class="row end">
					<Button onclick={() => (confirming = null)}>취소</Button>
					<Button variant={confirming === 'shutdown' ? 'danger' : 'primary'} disabled={confirming === 'shutdown' && !understood} onclick={go}>{confirming === 'reboot' ? '다시 시작' : '종료'}</Button>
				</div>
			</div>
		{/if}
		{#if error}<p class="caption error" role="alert">{error}</p>{/if}
		{#if notice}<p class="caption ok" role="status">{notice}</p>{/if}
	</div>
</Card>

<style>
	.form {
		display: grid;
		gap: var(--sp-3);
	}

	.row {
		display: flex;
		flex-wrap: wrap;
		gap: var(--sp-2);
		align-items: center;
	}

	.row.end {
		justify-content: flex-end;
	}

	.panel {
		display: grid;
		gap: var(--sp-2);
		padding: var(--sp-3);
		border: 1px solid var(--border);
		border-radius: var(--r-control);
	}

	.panel p {
		margin: 0;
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
		font-family: ui-monospace, monospace;
	}

	.warn {
		color: var(--warn);
	}

	.error {
		color: var(--danger);
	}

	.ok {
		color: var(--ok);
	}
</style>
