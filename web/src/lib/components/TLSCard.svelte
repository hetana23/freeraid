<script lang="ts">
	// HTTPS certificate: the self-signed one (fingerprint to compare with the
	// browser's warning) or the user's own (PEM certificate + key), switched
	// without a restart.
	import { api, type TLSInfo } from '#lib/api.ts';
	import Card from '#lib/ui/Card.svelte';
	import Button from '#lib/ui/Button.svelte';
	import StatusBadge from '#lib/ui/StatusBadge.svelte';

	let { writable = true }: { writable?: boolean } = $props();
	let info = $state<TLSInfo | null>(null);
	let error = $state('');
	let notice = $state('');
	let uploading = $state(false);
	let certText = $state('');
	let keyText = $state('');
	let busy = $state(false);
	$effect(() => {
		api.tls().then((t) => (info = t), () => {});
	});
	let c = $derived(info?.certificate);

	async function readFile(e: Event, set: (v: string) => void) {
		const f = (e.currentTarget as HTMLInputElement).files?.[0];
		if (f) set(await f.text());
	}
	async function act(fn: () => Promise<TLSInfo>, done: string) {
		error = notice = '';
		busy = true;
		try {
			info = await fn();
			notice = done;
			return true;
		} catch (e) {
			error = e instanceof Error ? e.message : String(e);
			return false;
		} finally {
			busy = false;
		}
	}
	async function install() {
		if (await act(() => api.installTLS(certText, keyText), '내 인증서로 바꿨습니다. 브라우저를 새로 고치면 새 인증서가 보입니다.')) {
			uploading = false;
			certText = keyText = '';
		}
	}
</script>

{#if info?.enabled && c}
	<Card title="HTTPS 인증서">
		<div class="body caption">
			<div class="row">
				<StatusBadge status={c.warnings?.length ? 'warn' : 'ok'} label={c.managed ? '도메인 인증서' : c.custom ? '내 인증서' : '자체 서명'} />
				{#if c.custom && c.issuer}<span class="muted">발급: {c.issuer}</span>{/if}
			</div>
			{#if c.managed}
				<p class="muted">도메인 카드에서 받은 인증서입니다. 만료 30일 전에 자동으로 갱신됩니다.</p>
			{:else if c.custom}
				<p class="muted">올린 인증서로 관리 화면을 암호화합니다. 자동으로 갱신되지 않으니 만료 전에 새 인증서를 올리세요.</p>
			{:else}
				<p class="muted">이 NAS 가 직접 만든 인증서라 브라우저가 처음에 "안전하지 않음" 경고를 보여 줍니다. 아래 지문이 브라우저의 인증서 정보와 같으면 이 NAS 가 맞습니다. 도메인 인증서(Let's Encrypt 등)가 있으면 올려서 쓸 수 있고, 없으면 도메인 카드에서 무료로 받을 수 있습니다.</p>
			{/if}
			{#each c.warnings ?? [] as w}<p class="warn">{w}</p>{/each}
			<dl>
				<dt>지문 (SHA-256)</dt>
				<dd class="mono">{c.fingerprint}</dd>
				<dt>이름</dt>
				<dd>{[...c.names, ...c.ips.filter((i) => i !== '127.0.0.1' && i !== '::1')].join(', ')}</dd>
				<dt>만료</dt>
				<dd>{new Date(c.notAfter).toLocaleDateString('ko-KR')}{c.custom ? '' : ' (만료 30일 전에 자동으로 새로 만듭니다)'}</dd>
			</dl>

			{#if uploading}
				<div class="upload">
					<label>
						<span class="muted">인증서 (PEM — 중간 인증서가 있으면 이어서 붙임, fullchain.pem)</span>
						<span class="filebtn"><input type="file" accept=".pem,.crt,.cer,text/plain" onchange={(e) => readFile(e, (v) => (certText = v))} />파일에서 불러오기</span>
						<textarea rows="4" bind:value={certText} placeholder="-----BEGIN CERTIFICATE-----" spellcheck="false"></textarea>
					</label>
					<label>
						<span class="muted">개인 키 (PEM, privkey.pem — 부팅 USB 에만 저장되고 화면에 다시 보이지 않습니다)</span>
						<span class="filebtn"><input type="file" accept=".pem,.key,text/plain" onchange={(e) => readFile(e, (v) => (keyText = v))} />파일에서 불러오기</span>
						<textarea rows="4" bind:value={keyText} placeholder="-----BEGIN PRIVATE KEY-----" spellcheck="false"></textarea>
					</label>
					<div class="actions">
						<Button onclick={() => ((uploading = false), (certText = keyText = ''))}>취소</Button>
						<Button variant="primary" disabled={busy || !certText.trim() || !keyText.trim()} onclick={install}>이 인증서 쓰기</Button>
					</div>
				</div>
			{:else}
				<div class="actions">
					{#if c.custom}
						<Button disabled={!writable || busy} onclick={() => act(() => api.removeCustomTLS(), '자체 서명 인증서로 돌아갔습니다.')}>자체 서명으로 돌아가기</Button>
					{:else}
						<Button disabled={!writable || busy} onclick={() => act(() => api.regenerateTLS(), '자체 서명 인증서를 새로 만들었습니다. 브라우저 경고가 한 번 더 뜹니다.')}>다시 만들기</Button>
					{/if}
					<Button disabled={!writable} onclick={() => ((uploading = true), (error = notice = ''))}>{c.custom ? '새 인증서 올리기' : '내 인증서 올리기'}</Button>
				</div>
			{/if}
			{#if error}<p class="error" role="alert">{error}</p>{/if}
			{#if notice}<p class="ok" role="status">{notice}</p>{/if}
		</div>
	</Card>
{/if}

<style>
	.body {
		display: grid;
		gap: var(--sp-2);
		min-width: 0;
	}

	.body p {
		margin: 0;
	}

	.row {
		display: flex;
		flex-wrap: wrap;
		gap: var(--sp-2);
		align-items: center;
	}

	dl {
		display: grid;
		grid-template-columns: auto minmax(0, 1fr);
		gap: var(--sp-1) var(--sp-3);
		margin: 0;
	}

	dt {
		color: var(--text-muted, inherit);
	}

	dd {
		margin: 0;
		overflow-wrap: anywhere;
	}

	.mono {
		font-family: Consolas, 'Cascadia Mono', Menlo, ui-monospace, monospace; /* Korean Windows fonts draw \ as ₩ */
		word-break: break-all;
	}

	.upload {
		display: grid;
		gap: var(--sp-3);
	}

	.upload label {
		display: grid;
		gap: var(--sp-1);
	}

	/* The native file button speaks the browser's language; this one is Korean. */
	.filebtn {
		position: relative;
		justify-self: start;
		padding: var(--sp-1) var(--sp-3);
		border: 1px solid var(--border);
		border-radius: var(--r-control);
		background: var(--surface-2);
		cursor: pointer;
	}

	.filebtn input {
		position: absolute;
		inset: 0;
		opacity: 0;
		cursor: pointer;
	}

	textarea {
		font-family: Consolas, 'Cascadia Mono', Menlo, ui-monospace, monospace; /* Korean Windows fonts draw \ as ₩ */
		font-size: var(--fs-caption);
		width: 100%;
		resize: vertical;
	}

	.actions {
		display: flex;
		flex-wrap: wrap;
		justify-content: flex-end;
		gap: var(--sp-2);
	}

	.caption {
		font-size: var(--fs-caption);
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
