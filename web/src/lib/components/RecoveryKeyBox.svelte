<script lang="ts">
	// Shows a recovery key once, with copy and download, and asks the user to
	// confirm they saved it before going on.
	import Button from '#lib/ui/Button.svelte';

	let { key, username, ondone }: { key: string; username: string; ondone: () => void } = $props();
	let saved = $state(false);
	let copied = $state(false);

	async function copy() {
		try {
			await navigator.clipboard.writeText(key);
			copied = true;
		} catch {
			copied = false;
		}
	}

	function download() {
		const text = `freeRaid 관리자 복구 키\n\n아이디: ${username}\n복구 키: ${key}\n\n관리자 비밀번호를 잊었을 때 로그인 화면의 "비밀번호를 잊었어요" 에서 씁니다.\n한 번 쓰면 새 복구 키가 발급됩니다. 다른 사람에게 보여주지 마세요.\n`;
		const a = document.createElement('a');
		a.href = URL.createObjectURL(new Blob([text], { type: 'text/plain;charset=utf-8' }));
		a.download = 'freeraid-recovery-key.txt';
		a.click();
		URL.revokeObjectURL(a.href);
	}
</script>

<div class="box">
	<p><strong>복구 키</strong> — 비밀번호를 잊었을 때 이 키로 새 비밀번호를 만들 수 있습니다. <strong>지금만 보여줍니다.</strong> 인쇄하거나 안전한 곳에 저장하세요.</p>
	<code class="key">{key}</code>
	<div class="row">
		<Button onclick={copy}>{copied ? '복사됨' : '복사'}</Button>
		<Button onclick={download}>파일로 저장</Button>
		<Button onclick={() => window.print()}>인쇄</Button>
	</div>
	<label class="caption"><input type="checkbox" bind:checked={saved} /> 복구 키를 저장했습니다</label>
	<Button variant="primary" disabled={!saved} onclick={ondone}>계속</Button>
</div>

<style>
	.box {
		display: grid;
		gap: var(--sp-3);
	}

	.key {
		display: block;
		padding: var(--sp-3);
		border: 1px dashed var(--accent);
		border-radius: var(--r-control);
		font-family: Consolas, 'Cascadia Mono', Menlo, ui-monospace, monospace; /* Korean Windows fonts draw \ as ₩ */
		font-size: 1.15rem;
		letter-spacing: 0.06em;
		text-align: center;
		user-select: all;
	}

	.row {
		display: flex;
		flex-wrap: wrap;
		gap: var(--sp-2);
	}

	.caption {
		font-size: var(--fs-caption);
		display: flex;
		align-items: center;
		gap: var(--sp-2);
	}
</style>
