<script lang="ts">
	// A real name for the NAS with a certificate browsers trust. Nothing is
	// opened on the router: the name points to the NAS's address at home.
	import { api, type DomainStatus } from '#lib/api.ts';
	import Card from '#lib/ui/Card.svelte';
	import Button from '#lib/ui/Button.svelte';
	import StatusBadge from '#lib/ui/StatusBadge.svelte';

	let { writable, onchange }: { writable: boolean; onchange?: () => void } = $props();
	let d = $state<DomainStatus | null>(null);
	let editing = $state(false);
	let removing = $state(false);
	let provider = $state('duckdns');
	let domain = $state('');
	let token = $state('');
	let agree = $state(false);
	let error = $state('');

	$effect(() => {
		api.domain().then((s) => (d = s), () => {}); // not on this system: no card
	});
	// Getting a certificate takes a minute or two.
	$effect(() => {
		if (!d?.busy) return;
		const t = setInterval(async () => {
			const s = await api.domain().catch(() => null);
			if (!s) return;
			d = s;
			if (!s.busy && !s.error) onchange?.();
		}, 2000);
		return () => clearInterval(t);
	});

	let url = $derived(d?.domain ? `https://${d.domain}${location.protocol === 'https:' && location.port ? ':' + location.port : ''}` : '');

	async function act(fn: () => Promise<DomainStatus>) {
		error = '';
		try {
			d = await fn();
			return true;
		} catch (e) {
			error = e instanceof Error ? e.message : String(e);
			return false;
		}
	}
	async function connect() {
		if (await act(() => api.setDomain(provider, domain, token))) {
			editing = false;
			token = '';
		}
	}
	async function remove() {
		if (await act(() => api.removeDomain())) {
			removing = false;
			onchange?.();
		}
	}
	function edit() {
		provider = d?.provider || 'duckdns';
		domain = d?.domain ?? '';
		token = '';
		agree = false;
		error = '';
		editing = true;
	}
</script>

{#if d}
	<Card title="도메인">
		<div class="form caption">
			{#if d.busy}
				<div class="row"><StatusBadge status="warn" label="연결하는 중" /><span class="muted">{d.step}</span></div>
				<p class="muted">1~3분 걸립니다. 이 화면을 닫아도 계속됩니다.</p>
			{:else if d.domain}
				<div class="row"><StatusBadge status="ok" label="연결됨" /><a href={url}>{url}</a></div>
				<p class="muted">집 안에서 이 주소로 접속하면 브라우저 경고가 없습니다.{#if d.notAfter}{' '}인증서 만료: {new Date(d.notAfter).toLocaleDateString('ko-KR')} (30일 전에 자동 갱신){/if}</p>
			{:else if !editing}
				<p class="muted">도메인을 연결하면 무료 인증서(Let's Encrypt)를 받아 브라우저의 "안전하지 않음" 경고가 사라집니다. 공유기 포트는 열지 않고, 집 밖에서는 접속되지 않습니다.</p>
			{/if}
			{#if d.error}<p class="error" role="alert">{d.error}</p>{/if}

			{#if editing && !d.busy}
				<label><span class="muted">도메인 서비스</span>
					<select bind:value={provider}>
						<option value="duckdns">DuckDNS (무료, 도메인이 없을 때)</option>
						<option value="cloudflare">Cloudflare (내 도메인이 있을 때)</option>
					</select>
				</label>
				<p class="muted">
					{#if provider === 'duckdns'}<a href="https://www.duckdns.org" target="_blank" rel="noreferrer">duckdns.org</a> 에 로그인해 이름을 하나 만들고, 위쪽에 보이는 token 을 복사해 넣으세요.{:else}Cloudflare 의 API 토큰 화면에서 "영역 DNS 편집" 토큰을 이 도메인에만 만들어 넣으세요.{/if}
				</p>
				<label><span class="muted">도메인</span><input bind:value={domain} placeholder={provider === 'duckdns' ? 'mynas.duckdns.org' : 'nas.example.com'} spellcheck="false" autocapitalize="off" /></label>
				<label><span class="muted">토큰 (부팅 USB 에만 저장되고 다시 보이지 않습니다)</span><input type="password" bind:value={token} autocomplete="off" /></label>
				<ul class="muted">
					<li>도메인 이름은 공개 인증서 기록에 남고, NAS 의 집 안 주소(192.168… 등)가 DNS 에 등록됩니다.</li>
					<li>일부 공유기는 이런 도메인을 막습니다 (DNS 리바인딩 보호). 접속이 안 되면 공유기에서 이 도메인을 예외로 넣으세요. 지금 쓰는 주소로는 계속 접속됩니다.</li>
				</ul>
				<label class="check"><input type="checkbox" bind:checked={agree} /><span><a href="https://letsencrypt.org/repository/" target="_blank" rel="noreferrer">Let's Encrypt 이용 약관</a>에 동의합니다</span></label>
				<div class="row end">
					<Button onclick={() => (editing = false)}>취소</Button>
					<Button variant="primary" disabled={!domain.trim() || !token.trim() || !agree} onclick={connect}>연결</Button>
				</div>
			{:else if removing}
				<p>도메인 연결을 끊을까요? 자체 서명 인증서로 돌아가고 브라우저 경고가 다시 보입니다.</p>
				<div class="row end">
					<Button onclick={() => (removing = false)}>취소</Button>
					<Button variant="danger" onclick={remove}>연결 끊기</Button>
				</div>
			{:else if !d.busy}
				<div class="row end">
					{#if d.domain}<Button disabled={!writable} onclick={() => (removing = true)}>연결 끊기…</Button>{/if}
					<Button disabled={!writable} onclick={edit}>{d.domain ? '바꾸기' : '도메인 연결…'}</Button>
				</div>
			{/if}
			{#if error}<p class="error" role="alert">{error}</p>{/if}
		</div>
	</Card>
{/if}

<style>
	.form {
		display: grid;
		gap: var(--sp-2);
		min-width: 0;
		overflow-wrap: anywhere;
	}

	.form p {
		margin: 0;
	}

	.form label:not(.check) {
		display: grid;
		gap: var(--sp-1);
	}

	.form input:not([type='checkbox']),
	select {
		width: 100%;
		min-width: 0;
	}

	ul {
		margin: 0;
		padding-left: var(--sp-4);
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

	.check {
		display: flex;
		gap: var(--sp-2);
		align-items: flex-start;
	}

	.caption {
		font-size: var(--fs-caption);
	}

	.error {
		color: var(--danger);
	}
</style>
