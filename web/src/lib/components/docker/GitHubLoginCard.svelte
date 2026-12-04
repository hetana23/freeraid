<script lang="ts">
	// The login for private images on ghcr.io.
	import { api } from '#lib/api.ts';
	import Card from '#lib/ui/Card.svelte';
	import Button from '#lib/ui/Button.svelte';

	let { writable }: { writable: boolean } = $props();
	let user = $state<string | null>(null);
	let token = $state('');
	let busy = $state(false);
	let error = $state('');
	const load = () => api.githubLogin().then((s) => (user = s.user), () => {}); // no apps here: no card
	$effect(() => {
		load();
	});
	async function act(f: () => Promise<unknown>) {
		error = '';
		busy = true;
		try {
			await f();
			token = '';
			await load();
		} catch (e) {
			error = e instanceof Error ? e.message : String(e);
		} finally {
			busy = false;
		}
	}
</script>

{#if user !== null}
	<Card title="GitHub 로그인 (ghcr.io)">
		{#if user}
			<div class="form">
				<p><strong>{user}</strong> 계정으로 로그인되어 있습니다.</p>
				<p class="muted">이 계정의 비공개 이미지를 Docker 앱에서 쓸 수 있습니다.</p>
				{#if error}<p class="error" role="alert">{error}</p>{/if}
				<div class="end"><Button disabled={!writable || busy} onclick={() => act(api.removeGithubLogin)}>로그아웃</Button></div>
			</div>
		{:else}
			<form class="form" onsubmit={(e) => { e.preventDefault(); act(() => api.setGithubLogin(token)); }}>
				<p class="muted">비공개 이미지를 쓸 때만 필요합니다. 공개 이미지는 로그인 없이 받습니다.</p>
				<ol>
					<li><a href="https://github.com/settings/tokens/new?scopes=read:packages&description=freeRaid" target="_blank" rel="noreferrer">GitHub 에서 토큰 만들기</a>를 열고 맨 아래 초록색 버튼을 누릅니다. 권한은 미리 골라져 있습니다.</li>
					<li>나온 토큰(ghp_…)을 복사해 아래에 붙여 넣습니다.</li>
				</ol>
				<input type="password" aria-label="GitHub 토큰" placeholder="ghp_…" autocomplete="off" bind:value={token} disabled={!writable || busy} />
				{#if error}<p class="error" role="alert">{error}</p>{/if}
				<div class="end"><Button type="submit" variant="primary" disabled={!writable || busy || !token.trim()}>{busy ? '확인하는 중…' : '로그인'}</Button></div>
			</form>
		{/if}
	</Card>
{/if}

<style>
	.form {
		display: grid;
		gap: var(--sp-3);
		min-width: 0;
		font-size: var(--fs-caption);
		word-break: keep-all;
	}

	.form p,
	ol {
		margin: 0;
	}

	ol {
		display: grid;
		gap: var(--sp-2);
		padding-left: 1.4em;
	}

	a {
		text-decoration: underline;
	}

	input {
		width: 100%;
		min-width: 0;
		height: var(--control-h);
		padding: 0 var(--sp-3);
		border: 1px solid var(--border);
		border-radius: var(--r-control);
		background: var(--bg);
		color: var(--text);
		font: inherit;
	}

	.end {
		display: flex;
		justify-content: flex-end;
	}

	.error {
		color: var(--danger);
	}
</style>
