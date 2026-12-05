<script lang="ts">
	// Opened at the NAS's new address after a network change: confirm it
	// (saved to the boot USB) or go back. The one-time token in the link is
	// the permission — this address has no login session yet.
	import { api } from '#lib/api.ts';
	import Button from '#lib/ui/Button.svelte';

	// kind=port: a new web UI port; otherwise a network change.
	const port = typeof location !== 'undefined' && new URLSearchParams(location.search).get('kind') === 'port';
	const calls = port
		? { pending: api.securityPending, confirm: api.confirmSecurity, cancel: api.cancelSecurity, back: '/system#security', what: '포트' }
		: { pending: api.networkPending, confirm: api.confirmNetwork, cancel: api.cancelNetwork, back: '/system#network', what: '주소' };
	const token = typeof location === 'undefined' ? '' : (new URLSearchParams(location.search).get('token') ?? '');
	let left = $state<number | null>(null);
	let phase = $state<'waiting' | 'confirmed' | 'cancelled' | 'gone'>('waiting');
	let error = $state('');
	let why = $state(''); // why it went back, when the server says

	async function poll() {
		try {
			const s: { secondsLeft?: number; state?: string; why?: string } = await calls.pending(token);
			// a network change that no longer waits says how it ended
			if (s.state && s.state !== 'waiting') {
				if (phase === 'waiting') {
					phase = s.state === 'confirmed' ? 'confirmed' : s.state === 'cancelled' ? 'cancelled' : 'gone';
					why = s.why ?? '';
				}
				return;
			}
			left = s.secondsLeft ?? 0;
		} catch {
			if (phase === 'waiting') phase = 'gone';
		}
	}
	$effect(() => {
		poll();
		const t = setInterval(() => {
			if (phase === 'waiting') {
				if (left !== null && left > 0) left--;
				if (left === 0 || (left ?? 0) % 10 === 0) poll();
			}
		}, 1000);
		return () => clearInterval(t);
	});
	async function confirm() {
		error = '';
		try {
			await calls.confirm(token);
			phase = 'confirmed';
		} catch (e) {
			error = e instanceof Error ? e.message : String(e);
		}
	}
	async function cancel() {
		await calls.cancel(token).catch(() => {});
		phase = 'cancelled';
	}
	const R = 52;
	const C = 2 * Math.PI * R;
</script>

<svelte:head><title>새 설정 확인 · freeRaid</title></svelte:head>

<main>
	<section class="card">
		<h1>{port ? '새 관리 화면 포트 확인' : '새 네트워크 설정 확인'}</h1>
		{#if phase === 'waiting' && left !== null}
			<div class="ring">
				<svg viewBox="0 0 120 120" aria-hidden="true">
					<circle cx="60" cy="60" r={R} class="track" />
					<circle cx="60" cy="60" r={R} class="bar" stroke-dasharray={C} stroke-dashoffset={C * (1 - Math.min(1, left / 90))} transform="rotate(-90 60 60)" />
				</svg>
				<b>{left}<small>초 남음</small></b>
			</div>
			<p>이 페이지가 열렸다면 새 {calls.what}가 잘 동작합니다.</p>
			<p class="caption muted">확인을 누르면 설정이 부팅 USB 에 저장됩니다. 누르지 않으면 원래 설정으로 돌아갑니다.</p>
			{#if error}<p class="caption error" role="alert">{error}</p>{/if}
			<div class="actions">
				<Button onclick={cancel}>되돌리기</Button>
				<Button variant="primary" onclick={confirm}>확인하고 저장</Button>
			</div>
		{:else if phase === 'confirmed'}
			<p class="ok">저장했습니다. 앞으로 이 주소({location.host})를 쓰세요.</p>
			{#if !port}<p class="caption muted">공유 폴더(SMB)와 앱도 새 주소로 다시 연결하세요.</p>{/if}
			<div class="actions"><a class="btn" href={calls.back}>설정으로</a></div>
		{:else if phase === 'cancelled'}
			<p>원래 설정으로 되돌립니다. 몇 초 뒤 예전 {calls.what}로 접속하세요.</p>
		{:else if phase === 'gone'}
			<p>{why || '확인할 변경이 없습니다. 시간이 지나 원래 설정으로 돌아갔거나, 이미 확인했습니다.'}</p>
			<div class="actions"><a class="btn" href={calls.back}>설정으로</a></div>
		{:else}
			<p class="muted">불러오는 중…</p>
		{/if}
	</section>
</main>

<style>
	main {
		min-height: 100vh;
		display: grid;
		place-items: center;
		padding: var(--sp-4);
		background: var(--bg);
	}

	.card {
		width: min(100%, 28rem);
		display: grid;
		gap: var(--sp-3);
		text-align: center;
		padding: var(--sp-6);
		background: var(--surface);
		border: 1px solid var(--border);
		border-radius: var(--r-card);
	}

	h1 {
		font-size: var(--fs-page-title);
		margin: 0;
	}

	p {
		margin: 0;
	}

	.ring {
		position: relative;
		width: 120px;
		height: 120px;
		margin: 0 auto;
	}

	.ring svg {
		width: 100%;
		height: 100%;
	}

	.track {
		fill: none;
		stroke: var(--surface-2);
		stroke-width: 9;
	}

	.bar {
		fill: none;
		stroke: var(--accent-start);
		stroke-width: 9;
		stroke-linecap: round;
		transition: stroke-dashoffset 1s linear;
	}

	.ring b {
		position: absolute;
		inset: 0;
		display: grid;
		place-content: center;
		font-size: 28px;
	}

	.ring small {
		display: block;
		font-size: var(--fs-caption);
		color: var(--text-muted);
		font-weight: var(--fw-regular);
	}

	.actions {
		display: flex;
		justify-content: center;
		gap: var(--sp-2);
	}

	.btn {
		padding: var(--sp-2) var(--sp-4);
		border: 1px solid var(--border);
		border-radius: var(--r-control);
		color: inherit;
		text-decoration: none;
	}

	.caption {
		font-size: var(--fs-caption);
	}

	.error {
		color: var(--danger);
	}

	.ok {
		color: var(--ok);
	}
</style>
