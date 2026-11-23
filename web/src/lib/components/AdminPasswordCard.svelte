<script lang="ts">
	// Change the admin (web UI) password. Other sessions end; this one stays.
	import { api } from '#lib/api.ts';
	import Card from '#lib/ui/Card.svelte';
	import Button from '#lib/ui/Button.svelte';

	let current = $state('');
	let next = $state('');
	let confirm = $state('');
	let error = $state('');
	let done = $state(false);

	async function submit(e: SubmitEvent) {
		e.preventDefault();
		error = '';
		done = false;
		if (next !== confirm) {
			error = '새 비밀번호 확인이 다릅니다';
			return;
		}
		try {
			await api.changePassword(current, next);
			done = true;
			current = next = confirm = '';
		} catch (err) {
			error = err instanceof Error ? err.message : String(err);
		}
	}
</script>

<Card title="Admin password">
	<form class="form" onsubmit={submit}>
		<p class="caption muted">관리 화면 비밀번호입니다. 바꾸면 다른 기기의 로그인은 모두 끝납니다.</p>
		<input type="password" bind:value={current} placeholder="현재 비밀번호" autocomplete="current-password" aria-label="현재 비밀번호" />
		<input type="password" bind:value={next} placeholder="새 비밀번호 (8자 이상)" autocomplete="new-password" aria-label="새 비밀번호" />
		<input type="password" bind:value={confirm} placeholder="새 비밀번호 확인" autocomplete="new-password" aria-label="새 비밀번호 확인" />
		{#if error}<p class="caption error" role="alert">{error}</p>{/if}
		{#if done}<p class="caption ok" role="status">비밀번호를 바꿨습니다.</p>{/if}
		<div class="actions"><Button type="submit" disabled={!current || next.length < 8}>비밀번호 바꾸기</Button></div>
	</form>
</Card>

<style>
	.form {
		display: grid;
		gap: var(--sp-2);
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

	.ok {
		color: var(--ok);
	}

	.actions {
		display: flex;
		justify-content: flex-end;
	}
</style>
