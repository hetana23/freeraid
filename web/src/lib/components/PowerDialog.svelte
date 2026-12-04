<script lang="ts">
	// Confirm a restart or shutdown, then show how it goes. The server stops
	// the array in order first (apps → shares → disks).
	import { api } from '#lib/api.ts';
	import { dayTime, nextTime } from '#lib/power.ts';
	import Button from '#lib/ui/Button.svelte';
	import CircleCheck from '@lucide/svelte/icons/circle-check';
	import Power from '@lucide/svelte/icons/power';

	let { what, onclose }: { what: 'reboot' | 'shutdown'; onclose: () => void } = $props();
	let dialog: HTMLDialogElement;
	let understood = $state(false);
	let error = $state('');
	let wakesAt = $state(''); // scheduled power: on again by itself
	let step = $state<'ask' | 'sent' | 'working' | 'gone' | 'back'>('ask');
	let seconds = $state(0);
	let late = $derived(seconds >= 300 && step === 'working');

	$effect(() => {
		dialog.showModal();
		if (what === 'shutdown') {
			api.powerSchedule().then((p) => {
				const now = new Date(p.now);
				const t = p.on && !p.onPaused ? nextTime(now, p.on, p.onDays) : null;
				wakesAt = t ? dayTime(now, t) : '';
			}, () => {});
		}
	});

	// When the server process started; null when it does not answer.
	const started = () =>
		fetch('/api/v1/health', { cache: 'no-store', signal: AbortSignal.timeout(4000) }).then(
			async (r) => (r.ok ? ((await r.json()).started as number) : null)
		).catch(() => null);

	async function go() {
		error = '';
		step = 'sent';
		let before = await started();
		try {
			await (what === 'reboot' ? api.reboot() : api.shutdown());
		} catch (e) {
			error = e instanceof Error ? e.message : String(e);
			step = 'ask';
			return;
		}
		step = 'working';
		const t0 = Date.now();
		const clock = setInterval(() => (seconds = Math.floor((Date.now() - t0) / 1000)), 1000);
		let silent = 0; // answers missed in a row
		const look = async () => {
			const s = await started();
			silent = s === null ? silent + 1 : 0;
			before ??= s;
			if (s !== null && s !== before) {
				clearInterval(clock);
				step = 'back';
				setTimeout(() => location.reload(), 1200);
				return;
			}
			if (what === 'shutdown') step = silent >= 3 ? 'gone' : 'working';
			timer = setTimeout(look, 2000);
		};
		let timer = setTimeout(look, 2000);
		stop = () => (clearInterval(clock), clearTimeout(timer));
	}
	let stop = () => {};
	$effect(() => () => stop());
</script>

<dialog bind:this={dialog} {onclose} oncancel={(e) => step !== 'ask' && e.preventDefault()} aria-labelledby="power-title">
	{#if step === 'ask' || step === 'sent'}
		<h2 id="power-title">{what === 'reboot' ? '서버를 다시 시작할까요?' : '서버를 끌까요?'}</h2>
		<p class="muted">{what === 'reboot' ? '1~2분 동안 공유 폴더, 앱, 이 화면을 쓸 수 없습니다.' : '공유 폴더, 앱, 이 화면을 쓸 수 없게 됩니다.'}</p>
		{#if what === 'shutdown'}
			<label><input type="checkbox" bind:checked={understood} /> {wakesAt ? `예약 전원에 따라 ${wakesAt}에 저절로 켜진다는 것을 압니다. 그 전에 켜려면 전원 버튼을 눌러야 합니다` : '다시 켜려면 서버의 전원 버튼을 눌러야 한다는 것을 압니다'}</label>
			{#if wakesAt}<p class="warn">PC 를 열어 부품을 만지려면 전원 케이블을 뽑으세요.</p>{/if}
		{/if}
		{#if error}<p class="error" role="alert">{error}</p>{/if}
		<div class="actions">
			<Button disabled={step === 'sent'} onclick={() => dialog.close()}>취소</Button>
			<Button variant={what === 'shutdown' ? 'danger' : 'primary'} disabled={step === 'sent' || (what === 'shutdown' && !understood)} onclick={go}>{what === 'reboot' ? '다시 시작' : '종료'}</Button>
		</div>
	{:else}
		<div class="progress" role="status">
			{#if step === 'back'}
				<span class="ok"><CircleCheck size={32} /></span>
				<h2 id="power-title">다시 켜졌습니다</h2>
				<p class="muted">화면을 여는 중입니다.</p>
			{:else if step === 'gone'}
				<span class="muted"><Power size={32} /></span>
				<h2 id="power-title">서버 연결이 끊겼습니다</h2>
				<p class="muted">본체의 전원 표시등이 꺼지면 종료가 끝난 것입니다. {wakesAt ? `${wakesAt}에 저절로 켜집니다.` : '다시 켜려면 전원 버튼을 누르세요.'}</p>
			{:else}
				<span class="spinner" aria-hidden="true"></span>
				<h2 id="power-title">{what === 'reboot' ? '다시 시작하는 중…' : '종료하는 중…'}</h2>
				{#if late}
					<p class="warn">평소보다 오래 걸립니다. 서버에 연결된 모니터나 전원 표시등을 확인하세요.{what === 'reboot' ? ' 서버 주소가 바뀌었을 수도 있습니다.' : ''}</p>
				{:else}
					<p class="muted">{what === 'reboot' ? '보통 1~2분 걸립니다. 켜지면 이 화면이 저절로 다시 열립니다.' : '앱과 디스크를 안전하게 멈추고 있습니다. 전원 케이블을 뽑지 마세요.'}</p>
				{/if}
			{/if}
		</div>
		{#if step === 'working'}<p class="muted time">{seconds}초 지남</p>{/if}
		{#if late}<div class="actions"><Button onclick={() => dialog.close()}>닫기</Button></div>{/if}
	{/if}
</dialog>

<style>
	dialog {
		width: min(92vw, 26rem);
		padding: var(--sp-6);
		border: 1px solid var(--border);
		border-radius: var(--r-card);
		background: var(--surface);
		color: var(--text);
	}

	dialog[open] {
		display: grid;
		gap: var(--sp-4);
	}

	dialog::backdrop {
		background: color-mix(in srgb, var(--bg) 70%, transparent);
	}

	h2,
	p {
		margin: 0;
	}

	h2 {
		font-size: var(--fs-card-title);
		font-weight: var(--fw-semibold);
	}

	label {
		display: flex;
		gap: var(--sp-2);
		align-items: flex-start;
		word-break: keep-all;
	}

	.actions {
		display: flex;
		justify-content: flex-end;
		gap: var(--sp-3);
	}

	.progress {
		display: grid;
		justify-items: center;
		gap: var(--sp-3);
		text-align: center;
		word-break: keep-all;
	}

	.progress :global(svg) {
		width: 32px;
		height: 32px;
	}

	.time {
		text-align: center;
		font-variant-numeric: tabular-nums;
	}

	.spinner {
		width: 32px;
		height: 32px;
		border: 3px solid var(--border);
		border-top-color: var(--accent);
		border-radius: 50%;
		animation: spin 1s linear infinite;
	}

	@keyframes spin {
		to {
			rotate: 360deg;
		}
	}

	@media (prefers-reduced-motion: reduce) {
		.spinner {
			animation-duration: 4s;
		}
	}

	.ok {
		color: var(--ok);
	}

	.warn {
		color: var(--warn);
	}

	.error {
		color: var(--danger);
	}
</style>
