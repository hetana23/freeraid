<script lang="ts">
	// Login, first admin account, and "forgot password" (recovery key) —
	// docs/ko/design-auth.md.
	import { api, type AuthStatus } from '#lib/api.ts';
	import Button from '#lib/ui/Button.svelte';
	import RecoveryKeyBox from '#lib/components/RecoveryKeyBox.svelte';

	let status = $state<AuthStatus | null>(null);
	let mode = $state<'login' | 'setup' | 'recover'>('login');
	let username = $state('');
	let password = $state('');
	let confirm = $state('');
	let recoveryKey = $state('');
	let shownKey = $state(''); // a new recovery key to show once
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
				if (!s.enabled || s.loggedIn || (s.trusted && !s.setupRequired)) {
					location.replace(next());
					return;
				}
				mode = s.setupRequired ? 'setup' : 'login';
				if (s.setupRequired) username = s.defaultUser;
			},
			(e) => (error = e instanceof Error ? e.message : String(e))
		);
	});

	function show(m: typeof mode) {
		mode = m;
		error = '';
		password = confirm = recoveryKey = '';
	}

	// A new NAS runs on UTC; the person setting it up is almost always in the
	// right time zone, so take the browser's (they can change it later).
	async function adoptBrowserZone() {
		try {
			const tz = Intl.DateTimeFormat().resolvedOptions().timeZone;
			const cur = await api.systemSettings();
			if (tz && cur.timezone === 'UTC' && tz !== 'UTC') {
				await api.setSystemSettings({ hostname: cur.hostname, timezone: tz, ntpServers: cur.ntpServers });
			}
		} catch {
			// not available (development) or failed: the system page can do it
		}
	}

	async function submit(e: SubmitEvent) {
		e.preventDefault();
		error = '';
		if (mode !== 'login' && password !== confirm) {
			error = '비밀번호 확인이 다릅니다';
			return;
		}
		busy = true;
		try {
			if (mode === 'setup') {
				shownKey = (await api.setupAdmin(username.trim(), password)).recoveryKey;
				adoptBrowserZone();
			} else if (mode === 'recover') {
				shownKey = (await api.recover(username.trim(), recoveryKey, password)).recoveryKey;
			} else {
				await api.login(username.trim(), password);
				location.replace(next());
			}
		} catch (err) {
			error = err instanceof Error ? err.message : String(err);
			password = confirm = '';
		} finally {
			busy = false;
		}
	}

	let ready = $derived(
		username.trim().length > 0 &&
			(mode === 'login' ? password.length > 0 : password.length >= 8) &&
			(mode !== 'recover' || recoveryKey.trim().length >= 20)
	);
</script>

<svelte:head><title>로그인 · freeRaid</title></svelte:head>

<main class="wrap">
	<div class="box">
		<div class="brand"><span class="logo" aria-hidden="true">fR</span> freeRaid</div>
		{#if !status}
			<p class="muted">확인 중…</p>
		{:else if shownKey}
			<h1>{mode === 'setup' ? '관리자 계정을 만들었습니다' : '새 비밀번호로 바꿨습니다'}</h1>
			{#if mode === 'recover'}<p class="caption muted">방금 쓴 복구 키는 더 이상 쓸 수 없습니다. 아래 새 복구 키를 저장하세요.</p>{/if}
			<RecoveryKeyBox key={shownKey} username={username.trim()} ondone={() => location.replace(next())} />
		{:else}
			<form class="form" onsubmit={submit}>
				{#if mode === 'setup'}
					<h1>관리자 계정 만들기</h1>
					<p class="caption muted">이 NAS 를 처음 설정합니다. 관리 화면에 들어올 때 쓸 아이디와 비밀번호를 정하세요. 공유 폴더 접속용 계정과는 다릅니다.</p>
				{:else if mode === 'recover'}
					<h1>비밀번호 재설정</h1>
					<p class="caption muted">관리자 계정을 만들 때 받은 복구 키로 새 비밀번호를 정합니다.</p>
				{:else}
					<h1>로그인</h1>
				{/if}

				<label>
					<span class="caption muted">아이디</span>
					<input bind:value={username} autocomplete="username" autocapitalize="none" spellcheck="false" required maxlength="32" />
				</label>
				{#if mode === 'recover'}
					<label>
						<span class="caption muted">복구 키</span>
						<input bind:value={recoveryKey} placeholder="XXXXX-XXXXX-XXXXX-XXXXX" autocapitalize="characters" spellcheck="false" required class="mono" />
					</label>
				{/if}
				<label>
					<span class="caption muted">{mode === 'login' ? '비밀번호' : '새 비밀번호 (8자 이상)'}</span>
					<input type="password" bind:value={password} autocomplete={mode === 'login' ? 'current-password' : 'new-password'} required />
				</label>
				{#if mode !== 'login'}
					<label>
						<span class="caption muted">비밀번호 확인</span>
						<input type="password" bind:value={confirm} autocomplete="new-password" required />
					</label>
				{/if}

				{#if error}<p class="error" role="alert">{error}</p>{/if}
				<Button variant="primary" type="submit" disabled={busy || !ready}>
					{mode === 'setup' ? '계정 만들기' : mode === 'recover' ? '새 비밀번호 저장' : '로그인'}
				</Button>

				{#if mode === 'login'}
					<button type="button" class="link caption" onclick={() => show('recover')}>비밀번호를 잊었어요</button>
				{:else if mode === 'recover'}
					<button type="button" class="link caption" onclick={() => show('login')}>로그인으로 돌아가기</button>
					<details class="caption muted">
						<summary>복구 키도 없어요</summary>
						NAS 를 끄고 부팅 USB 를 다른 PC 에 꽂은 뒤 <code>config/admin.hash</code> 파일을 지우세요. 다시 켜면 관리자 계정을 새로 만들 수 있습니다. 디스크의 파일과 다른 설정은 그대로입니다.
					</details>
				{/if}
			</form>
		{/if}
	</div>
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
		width: min(100%, 26rem);
		display: grid;
		gap: var(--sp-3);
		padding: var(--sp-5, 1.5rem);
		border: 1px solid var(--border);
		border-radius: var(--r-card, 8px);
		background: var(--surface);
	}

	.form {
		display: grid;
		gap: var(--sp-3);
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

	.mono,
	code {
		font-family: Consolas, 'Cascadia Mono', Menlo, ui-monospace, monospace; /* Korean Windows fonts draw \ as ₩ */
	}

	.caption {
		font-size: var(--fs-caption);
	}

	.link {
		justify-self: center;
		background: none;
		border: none;
		color: var(--text-muted, inherit);
		text-decoration: underline;
		cursor: pointer;
		padding: 0;
	}

	.error {
		color: var(--danger);
	}
</style>
