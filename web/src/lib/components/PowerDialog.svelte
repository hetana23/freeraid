<script lang="ts">
	// Confirm a restart or shutdown. The server stops the array in order
	// first (apps → shares → disks).
	import { api } from '#lib/api.ts';
	import Button from '#lib/ui/Button.svelte';

	let { what, onclose }: { what: 'reboot' | 'shutdown'; onclose: () => void } = $props();
	let dialog: HTMLDialogElement;
	let understood = $state(false);
	let busy = $state(false);
	let error = $state('');
	let notice = $state('');
	let wakesAt = $state(''); // scheduled power: on again by itself

	$effect(() => {
		dialog.showModal();
		if (what === 'shutdown') api.powerSchedule().then((p) => (wakesAt = p.off ? p.on : ''), () => {});
	});

	async function go() {
		error = '';
		busy = true;
		try {
			if (what === 'reboot') {
				await api.reboot();
				notice = '다시 시작하는 중입니다. 1~2분 뒤 이 페이지를 새로 고치세요.';
			} else {
				await api.shutdown();
				notice = '종료하는 중입니다. 다시 켜려면 서버의 전원 버튼을 누르세요.';
			}
		} catch (e) {
			error = e instanceof Error ? e.message : String(e);
		} finally {
			busy = false;
		}
	}
</script>

<dialog bind:this={dialog} {onclose} aria-labelledby="power-title">
	<h2 id="power-title">{what === 'reboot' ? '서버를 다시 시작할까요?' : '서버를 끌까요?'}</h2>
	{#if notice}
		<p role="status">{notice}</p>
		<div class="actions"><Button onclick={() => dialog.close()}>닫기</Button></div>
	{:else}
		<p class="muted">{what === 'reboot' ? '1~2분 동안 공유 폴더, 앱, 이 화면을 쓸 수 없습니다.' : '공유 폴더, 앱, 이 화면을 쓸 수 없게 됩니다.'}</p>
		{#if what === 'shutdown'}
			<label><input type="checkbox" bind:checked={understood} /> {wakesAt ? `예약 전원에 따라 다음 ${wakesAt}에 저절로 켜진다는 것을 압니다. 그 전에 켜려면 전원 버튼을 눌러야 합니다` : '다시 켜려면 서버의 전원 버튼을 눌러야 한다는 것을 압니다'}</label>
			{#if wakesAt}<p class="warn">PC 를 열어 부품을 만지려면 전원 케이블을 뽑으세요.</p>{/if}
		{/if}
		{#if error}<p class="error" role="alert">{error}</p>{/if}
		<div class="actions">
			<Button onclick={() => dialog.close()}>취소</Button>
			<Button variant={what === 'shutdown' ? 'danger' : 'primary'} disabled={busy || (what === 'shutdown' && !understood)} onclick={go}>{what === 'reboot' ? '다시 시작' : '종료'}</Button>
		</div>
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
	}

	.actions {
		display: flex;
		justify-content: flex-end;
		gap: var(--sp-3);
	}

	.warn {
		color: var(--warn);
	}

	.error {
		color: var(--danger);
	}
</style>
