<script lang="ts">
	// Login, or the first admin password on a new install — docs/ko/design-auth.md.
	import { api, type AuthStatus } from '#lib/api.ts';
	import Button from '#lib/ui/Button.svelte';

	let status = $state<AuthStatus | null>(null);
	let password = $state('');
	let confirm = $state('');
	let error = $state('');
	let busy = $state(false);

	const next = () => {
		const n = new URLSearchParams(location.search).get('next') ?? '/';
		return n.startsWith('/') && !n.startsWith('//') ? n : '/';
	};

	$effect(() => {
		api.authStatus().then(
			(s) => {
				status = s;
				if (!s.enabled || s.loggedIn || (s.trusted && !s.setupRequired)) location.replace(next());
			},
			(e) => (error = e instanceof Error ? e.message : String(e))
		);
	});

	async function submit(e: SubmitEvent) {
		e.preventDefault();
		error = '';
		if (status?.setupRequired && password !== confirm) {
			error = '비밀번호 확인이 다릅니다';
			return;
		}
		busy = true;
		try {
			await (status?.setupRequired ? api.setupPassword(password) : api.login(password));
			location.replace(next());
		} catch (err) {
			error = err instanceof Error ? err.message : String(err);
			password = confirm = '';
		} finally {
			busy = false;
		}
	}
</script>

<svelte:head><title>로그인 · freeRaid</title></svelte:head>

<main class="wrap">
	<form class="box" onsubmit={submit}>
		<div class="brand"><span class="logo" aria-hidden="true">fR</span> freeRaid</div>
		{#if !status}
			<p class="muted">확인 중…</p>
		{:else if status.setupRequired}
			<h1>관리자 비밀번호 만들기</h1>
			<p class="caption muted">이 NAS 를 처음 설정합니다. 앞으로 관리 화면에 들어올 때 쓸 비밀번호를 정하세요 (8자 이상). 공유 폴더 접속용 비밀번호와는 다릅니다.</p>
			<label>
				<span class="caption muted">새 비밀번호</span>
				<input type="password" bind:value={password} autocomplete="new-password" required minlength="8" />
			</label>
			<label>
				<span class="caption muted">비밀번호 확인</span>
				<input type="password" bind:value={confirm} autocomplete="new-password" required minlength="8" />
			</label>
		{:else}
			<h1>로그인</h1>
			<label>
				<span class="caption muted">관리자 비밀번호</span>
				<input type="password" bind:value={password} autocomplete="current-password" required />
			</label>
		{/if}
		{#if error}<p class="error" role="alert">{error}</p>{/if}
		{#if status}
			<Button variant="primary" type="submit" disabled={busy || password.length < (status.setupRequired ? 8 : 1)}>
				{status.setupRequired ? '비밀번호 만들고 시작' : '로그인'}
			</Button>
			{#if !status.setupRequired}
				<details class="caption muted">
					<summary>비밀번호를 잊었어요</summary>
					NAS 를 끄고 부팅 USB 를 다른 PC 에 꽂은 뒤 <code>config/admin.hash</code> 파일을 지우세요. 다시 켜면 새 비밀번호를 만들 수 있습니다. 디스크의 파일과 다른 설정은 그대로입니다.
				</details>
			{/if}
		{/if}
	</form>
</main>

<style>
	.wrap {
		min-height: 100vh;
		display: grid;
		place-items: center;
		padding: var(--sp-4);
		background: var(--bg);
		border-top: 3px solid var(--accent);
	}

	.box {
		width: min(100%, 24rem);
		display: grid;
		gap: var(--sp-3);
		padding: var(--sp-5, 1.5rem);
		border: 1px solid var(--border);
		border-radius: var(--r-card, 8px);
		background: var(--surface);
	}

	.brand {
		display: flex;
		align-items: center;
		gap: var(--sp-2);
		font-weight: var(--fw-semibold);
	}

	.logo {
		display: inline-grid;
		place-items: center;
		width: 1.75rem;
		height: 1.75rem;
		border-radius: var(--r-control);
		background: var(--accent);
		color: var(--on-accent, #fff);
		font-size: var(--fs-caption);
	}

	h1 {
		font-size: var(--fs-page-title);
		font-weight: var(--fw-semibold);
	}

	label {
		display: grid;
		gap: var(--sp-1);
	}

	input {
		height: var(--control-h);
		padding: 0 var(--sp-2);
		border: 1px solid var(--border);
		border-radius: var(--r-control);
		background: var(--surface-2);
		color: var(--text);
		font: inherit;
	}

	.caption {
		font-size: var(--fs-caption);
	}

	.error {
		color: var(--danger);
	}

	code {
		font-family: ui-monospace, monospace;
	}
</style>
