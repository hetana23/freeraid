<script lang="ts">
	// Firewall, web UI ports and what is reachable (docs/ko/design-settings.md
	// §6). Everything applies at once; only a new HTTPS port has to be
	// confirmed through itself — the old one stays open until then.
	import { api, type SecurityPending, type SecurityStatus } from '#lib/api.ts';
	import Card from '#lib/ui/Card.svelte';
	import Button from '#lib/ui/Button.svelte';
	import DataTable from '#lib/ui/DataTable.svelte';
	import StatusBadge from '#lib/ui/StatusBadge.svelte';

	let { writable }: { writable: boolean } = $props();
	let st = $state<SecurityStatus | null>(null);
	let on = $state(true);
	let own = $state(false); // own list of networks
	let nets = $state('');
	let http = $state(80);
	let https = $state(443);
	let offOK = $state(false);
	let pending = $state<SecurityPending | null>(null);
	let left = $state(0);
	let busy = $state(false);
	let msg = $state<{ where: 'firewall' | 'ports'; ok: boolean; text: string } | null>(null);

	async function load(reset = true) {
		const s = await api.security().catch(() => null);
		if (!s) return;
		st = s;
		if (reset) {
			on = s.firewall;
			own = s.allow.length > 0;
			nets = s.allow.join('\n');
			http = s.httpPort;
			https = s.httpsPort;
			offOK = false;
		}
	}
	$effect(() => {
		load();
		const t = setInterval(() => load(false), 5000); // services come and go
		return () => clearInterval(t);
	});

	// Waiting for the new port: count down, and notice when it was confirmed
	// (in the other tab) or given up.
	$effect(() => {
		if (!pending) return;
		const p = pending;
		const t = setInterval(async () => {
			left = Math.max(0, Math.round((new Date(p.deadline).getTime() - Date.now()) / 1000));
			const gone = await api.securityPending(p.token).then(() => false, () => true);
			if (gone && pending === p) {
				pending = null;
				await load();
				msg = { where: 'ports', ok: st?.httpsPort === p.port, text: st?.httpsPort === p.port ? `저장했습니다. 이제 ${p.port} 포트를 씁니다.` : '확인되지 않아 원래 포트를 계속 씁니다.' };
			}
		}, 1000);
		return () => clearInterval(t);
	});

	let list = $derived(own ? nets.split(/[\s,]+/).filter(Boolean) : []);
	let fwChanged = $derived(!!st && (on !== st.firewall || list.join() !== st.allow.join()));
	let portsChanged = $derived(!!st && (http !== st.httpPort || https !== st.httpsPort));
	const newURL = (p: SecurityPending) => `https://${location.hostname}${p.port === 443 ? '' : `:${p.port}`}/confirm?kind=port&token=${p.token}`;

	async function save(where: 'firewall' | 'ports') {
		if (!st) return;
		busy = true;
		msg = null;
		try {
			// Each card sends its own fields and the saved rest.
			const r = await api.setSecurity({
				firewall: where === 'firewall' ? on : st.firewall,
				allow: where === 'firewall' ? list : st.allow,
				httpPort: where === 'ports' ? http : st.httpPort,
				httpsPort: where === 'ports' ? https : st.httpsPort
			});
			if (r.pending) {
				left = 90;
				pending = r.pending;
			} else {
				msg = { where, ok: true, text: '저장했습니다. 바로 적용됩니다.' };
			}
			await load(!r.pending);
		} catch (e) {
			msg = { where, ok: false, text: e instanceof Error ? e.message : String(e) };
		} finally {
			busy = false;
		}
	}
	const ports = (s: SecurityStatus['services'][number]) => [...new Set([...(s.tcp ?? []), ...(s.udp ?? [])])].sort((a, b) => a - b).join(', ');
</script>

{#snippet message(where: 'firewall' | 'ports')}
	{#if msg?.where === where}<p class="caption {msg.ok ? 'ok' : 'error'}" role={msg.ok ? 'status' : 'alert'}>{msg.text}</p>{/if}
{/snippet}

{#if st}
	<Card title="방화벽">
		<div class="form">
			<label class="check"><input type="checkbox" bind:checked={on} disabled={!writable} /> 방화벽 사용 (권장)</label>
			{#if on}
				<div class="seg">
					<button type="button" class:on={!own} aria-pressed={!own} disabled={!writable} onclick={() => (own = false)}>사설망 전체 (권장)</button>
					<button type="button" class:on={own} aria-pressed={own} disabled={!writable} onclick={() => ((own = true), (nets ||= st!.defaultAllow.join('\n')))}>직접 입력</button>
				</div>
				{#if own}
					<label><span class="caption muted">접속을 허용할 네트워크 (한 줄에 하나, 예: 192.168.0.0/24)</span><textarea rows="5" bind:value={nets} disabled={!writable} spellcheck="false"></textarea></label>
				{:else}
					<p class="caption muted">집·사무실 네트워크에서 오는 연결만 받습니다. 공유기에서 포트를 열어도 밖에서는 닿지 않습니다.</p>
				{/if}
				<p class="caption muted">지금 접속한 주소: <span class="mono">{st.client}</span></p>
			{:else if st.firewall}
				<p class="caption warn">끄면 이 서버에 닿을 수 있는 누구나 모든 서비스에 접속을 시도할 수 있습니다. 공유기에서 포트를 열어 두었다면 인터넷에서도 닿습니다.</p>
				<label class="check caption"><input type="checkbox" bind:checked={offOK} /> 위험을 이해했고 방화벽을 끕니다</label>
			{/if}
			{@render message('firewall')}
			<div class="actions"><Button variant="primary" disabled={!writable || busy || !fwChanged || (!on && !offOK) || (on && own && !list.length)} onclick={() => save('firewall')}>저장</Button></div>
		</div>
	</Card>

	<Card title="관리 화면 포트">
		<div class="form">
			{#if pending}
				<div class="pending" role="status">
					<p><strong>새 포트에서 확인하세요 — {left}초 남음.</strong> 지금 포트도 계속 열려 있습니다. 확인하지 않으면 원래 포트를 그대로 씁니다.</p>
					<p><a href={newURL(pending)} target="_blank" rel="noopener">새 포트({pending.port})로 열기</a></p>
					<div class="actions"><Button onclick={() => api.cancelSecurity(pending!.token).catch(() => {})}>되돌리기</Button></div>
				</div>
			{:else if st.httpsPort === 0}
				<p class="caption muted">HTTPS 가 꺼져 있어 포트를 바꿀 수 없습니다.</p>
			{:else}
				<div class="fields">
					<label><span class="caption muted">HTTPS</span><input type="number" min="1" max="65535" bind:value={https} disabled={!writable} /></label>
					<label><span class="caption muted">HTTP (HTTPS 로 이동만 시킴)</span><input type="number" min="1" max="65535" bind:value={http} disabled={!writable} /></label>
				</div>
				<p class="caption muted">80·443 포트를 쓰는 앱(역방향 프록시 등)을 돌리려면 관리 화면을 다른 포트로 옮기세요. 예: 8443, 8080</p>
				{@render message('ports')}
				<div class="actions"><Button variant="primary" disabled={!writable || busy || !portsChanged} onclick={() => save('ports')}>저장</Button></div>
			{/if}
		</div>
	</Card>

	<div class="wide">
		<Card title="열린 포트">
			<p class="caption muted lead">켜진 서비스에 따라 자동으로 열고 닫습니다.</p>
			<DataTable caption="열린 포트" columns={[{ label: '상태' }, { label: '서비스' }, { label: '포트' }, { label: '이유' }]} rows={st.services} key={(s) => s.name + ports(s)}>
				{#snippet row(s)}
					<td><StatusBadge status={s.open ? 'ok' : 'unknown'} label={s.open ? '열림' : '닫힘'} /></td>
					<td>{s.name}</td>
					<td class="mono">{ports(s)}</td>
					<td class="muted">{s.reason}</td>
				{/snippet}
			</DataTable>
		</Card>
	</div>
{/if}

<style>
	.wide {
		grid-column: 1 / -1;
		min-width: 0;
	}

	.form,
	.form label:not(.check) {
		display: grid;
		grid-template-columns: minmax(0, 1fr);
		gap: var(--sp-1);
	}

	.form {
		gap: var(--sp-3);
	}

	.fields {
		display: grid;
		grid-template-columns: repeat(2, minmax(0, 1fr));
		gap: var(--sp-3);
		align-items: end;
	}

	.check {
		display: flex;
		gap: var(--sp-2);
		align-items: flex-start;
	}

	.seg {
		display: inline-flex;
		justify-self: start;
		border: 1px solid var(--border);
		border-radius: var(--r-control);
		overflow: hidden;
	}

	.seg button {
		background: none;
		border: 0;
		padding: var(--sp-1) var(--sp-3);
		color: var(--text-muted);
		cursor: pointer;
		font: inherit;
	}

	.seg button.on {
		background: var(--surface-2);
		color: var(--text);
		box-shadow: inset 0 -2px 0 var(--accent-start);
	}

	.pending {
		display: grid;
		gap: var(--sp-2);
		padding: var(--sp-3);
		border: 1px solid var(--warn);
		border-radius: var(--r-control);
	}

	.pending p,
	.caption {
		margin: 0;
	}

	.lead {
		margin-bottom: var(--sp-3);
	}

	textarea,
	.mono {
		font-family: Consolas, 'Cascadia Mono', Menlo, ui-monospace, monospace; /* Korean Windows fonts draw \ as ₩ */
		font-size: var(--fs-caption);
	}

	.actions {
		display: flex;
		justify-content: flex-end;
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
