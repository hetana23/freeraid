<script lang="ts">
	// One network interface: DHCP or a static address, DNS, MTU. Applying
	// starts the confirm-or-revert window (docs/ko/design-settings.md §4):
	// the change must be confirmed from the new address in 90 seconds.
	import { api, type InterfaceConfig, type NetLink, type NetworkPending } from '#lib/api.ts';
	import { untrack } from 'svelte';
	import Card from '#lib/ui/Card.svelte';
	import Button from '#lib/ui/Button.svelte';
	import StatusBadge from '#lib/ui/StatusBadge.svelte';

	let {
		link,
		links = [],
		index = 0,
		dns,
		writable,
		waiting = null,
		onchange
	}: { link: NetLink; links?: NetLink[]; index?: number; dns: string[]; writable: boolean; waiting?: NetworkPending | null; onchange: () => void } = $props();

	const v4 = (l: NetLink) => l.addrs.find((a) => !a.includes(':')) ?? '';
	const prefixMask = (p: number) => {
		const m = p === 0 ? 0 : (0xffffffff << (32 - p)) >>> 0;
		return [24, 16, 8, 0].map((s) => (m >>> s) & 255).join('.');
	};

	// The form starts from what is saved; switching to static fills in what
	// DHCP gave (most people only change the last number of the address).
	function initial(l: NetLink) {
		const c = l.config;
		const cur = v4(l);
		const [ip, pfx] = (c.mode === 'static' ? c.address : cur).split('/');
		return {
			mode: c.mode,
			ip: ip ?? '',
			prefix: Number(pfx) || 24,
			gateway: c.mode === 'static' ? c.gateway : l.gateway,
			dns: (c.dns && c.dns.length ? c.dns : dns).join(', '),
			customDNS: !!(c.dns && c.dns.length),
			mtu: c.mtu || 0,
			bridge: !!c.bridge,
			bond: c.bond ?? ''
		};
	}
	// The section remounts the card after a change, so the start values are enough.
	let f = $state(untrack(() => initial(link)));
	let showAdvanced = $state(false);
	let confirming = $state(false);
	let understood = $state(false);
	let error = $state('');
	let pending = $state<NetworkPending | null>(null);
	let secondsLeft = $state(0);
	let here = $state(false); // this page still reaches the NAS: confirm in place
	let done = $state('');

	// Ports this one can be joined to: not itself joined, not used by VMs.
	let mains = $derived(links.map((l, i) => ({ l, label: `유선 랜 ${i + 1}` })).filter(({ l }) => l.mac !== link.mac && !l.config.bond && !l.config.bridge));
	let isMain = $derived(links.some((l) => l.config.bond === link.mac));
	const bondText = (m?: string) => (m ? `유선 랜 ${links.findIndex((l) => l.mac === m) + 1} 과 묶음` : '따로 사용');

	function wanted(): InterfaceConfig {
		if (f.bond) return { mac: link.mac, mode: 'dhcp', address: '', gateway: '', dns: [], mtu: 0, bridge: false, bond: f.bond };
		const dnsList = f.dns.split(/[\s,]+/).filter(Boolean);
		if (f.mode === 'static') {
			return { mac: link.mac, mode: 'static', address: `${f.ip.trim()}/${f.prefix}`, gateway: f.gateway.trim(), dns: dnsList, mtu: f.mtu || 0, bridge: f.bridge };
		}
		return { mac: link.mac, mode: 'dhcp', address: '', gateway: '', dns: f.customDNS ? dnsList : [], mtu: f.mtu || 0, bridge: f.bridge };
	}
	let before = $derived(link.config);
	let after = $derived(wanted());
	let changed = $derived(
		before.mode !== after.mode || (after.mode === 'static' && (before.address !== after.address || before.gateway !== after.gateway)) ||
			(before.dns ?? []).join() !== (after.dns ?? []).join() || (before.mtu || 0) !== (after.mtu || 0) || !!before.bridge !== after.bridge || (before.bond ?? '') !== (after.bond ?? '')
	);
	const modeText = (m: string) => (m === 'static' ? '고정 IP' : '자동 (DHCP)');
	let rows = $derived(
		[
			['방식', modeText(before.mode), modeText(after.mode)],
			['IP 주소', before.bond ? '묶은 포트와 같음' : before.mode === 'static' ? before.address : v4(link) + ' (DHCP)', after.bond ? '묶은 포트와 같음' : after.mode === 'static' ? after.address : '공유기가 정함'],
			['게이트웨이', before.mode === 'static' ? before.gateway : link.gateway, after.mode === 'static' ? after.gateway : '공유기가 정함'],
			['DNS', (before.dns?.length ? before.dns : dns).join(', '), after.dns?.length ? after.dns.join(', ') : '공유기가 정함'],
			['VM 직접 연결', before.bridge ? '켜짐' : '꺼짐', after.bridge ? '켜짐' : '꺼짐'],
			['포트 묶기', bondText(before.bond), bondText(after.bond)],
			['MTU', String(before.mtu || '기본'), String(after.mtu || '기본')]
		].filter(([, a, b]) => a !== b)
	);

	let timer: ReturnType<typeof setInterval> | undefined;
	$effect(() => () => clearInterval(timer));
	// After a reload (or the section remounting the cards) a change that
	// still waits comes from the server: keep showing it and its buttons.
	$effect(() => {
		const w = untrack(() => waiting);
		if (w) untrack(() => watch(w));
	});
	function watch(p: NetworkPending) {
		pending = p;
		secondsLeft = Math.round((new Date(p.deadline).getTime() - Date.now()) / 1000);
		clearInterval(timer);
		timer = setInterval(poll, 2000);
		poll();
	}

	async function apply() {
		error = done = '';
		try {
			const p = await api.setNetwork(after);
			confirming = false;
			watch(p);
		} catch (e) {
			error = e instanceof Error ? e.message : String(e);
		}
	}
	// Ask the NAS at this page's own address: it answers if the address
	// did not change (DNS only, same DHCP lease).
	async function poll() {
		if (!pending) return;
		secondsLeft = Math.max(0, Math.round((new Date(pending.deadline).getTime() - Date.now()) / 1000));
		try {
			const s = await api.networkPending(pending.token);
			if (s.state === 'waiting') {
				here = true;
				secondsLeft = Math.max(0, s.secondsLeft);
			} else if (s.state === 'confirmed') {
				finish('저장했습니다. 다시 시작해도 이 설정을 씁니다.'); // e.g. in the tab at the new address
			} else {
				finish(s.why || '원래 설정으로 되돌렸습니다.');
			}
		} catch {
			// the NAS does not answer at this page's address (it moved)
			here = false;
			if (secondsLeft === 0) finish('확인되지 않았다면 원래 설정으로 돌아갔습니다. 이 화면에서는 결과를 알 수 없으니 새로고침해 보세요.');
		}
	}
	function finish(msg: string) {
		clearInterval(timer);
		pending = null;
		here = false;
		done = msg;
		onchange();
	}
	async function confirmHere() {
		if (!pending) return;
		try {
			await api.confirmNetwork(pending.token);
			finish('저장했습니다. 다시 시작해도 이 설정을 씁니다.');
		} catch (e) {
			error = e instanceof Error ? e.message : String(e);
		}
	}
	async function cancelHere() {
		if (!pending) return;
		await api.cancelNetwork(pending.token).catch(() => {});
		finish('원래 설정으로 되돌렸습니다.');
	}
</script>

<Card title={`유선 랜 ${index + 1}`}>
	<div class="form">
		<div class="row">
			<StatusBadge status={link.up ? 'ok' : 'danger'} label={link.up ? (link.speedMbps ? `연결됨 · ${link.speedMbps >= 1000 ? `${link.speedMbps / 1000} Gbps` : `${link.speedMbps} Mbps`}` : '연결됨') : '연결 안 됨'} />
			<span class="mono muted">{link.name} · {link.mac}</span>
		</div>
		<dl>
			<dt>지금 주소</dt>
			<dd class="mono">{link.addrs.join(', ') || '—'}</dd>
			<dt>게이트웨이</dt>
			<dd class="mono">{link.gateway || '—'}</dd>
			<dt>DNS</dt>
			<dd class="mono">{dns.join(', ') || '—'}</dd>
		</dl>

		{#if pending}
			<div class="pending" role="status">
				<p><strong>확인을 기다리는 중 — {secondsLeft}초 남음.</strong> 아래 주소 중 열리는 곳에서 "확인하고 저장"을 누르세요. 누르지 않으면 원래 설정으로 돌아갑니다.</p>
				<ul>
					{#each pending.urls as u (u)}<li><a href={u} target="_blank" rel="noopener">{u.replace(/\?token=.*/, '')}</a></li>{/each}
				</ul>
				{#if here}
					<p class="caption">이 화면에서도 NAS 가 응답합니다 (주소가 그대로입니다).</p>
					<div class="actions">
						<Button onclick={cancelHere}>되돌리기</Button>
						<Button variant="primary" onclick={confirmHere}>확인하고 저장</Button>
					</div>
				{/if}
			</div>
		{:else}
			{#if isMain}
				<p class="caption info">다른 포트와 묶여 있습니다. 한쪽 선이 빠져도 연결이 이어집니다. 아래 설정은 묶은 포트 전체에 적용됩니다.</p>
			{:else if mains.length}
				<label>
					<span class="caption muted">다른 포트와 묶기 (같은 공유기나 스위치에 두 선을 꽂으면, 한쪽이 빠져도 연결이 이어집니다. 속도는 그대로입니다)</span>
					<select bind:value={f.bond} disabled={!writable}>
						<option value="">묶지 않음</option>
						{#each mains as m (m.l.mac)}<option value={m.l.mac}>{m.label}</option>{/each}
					</select>
				</label>
			{/if}
			{#if !f.bond}
			<div class="row">
				<span class="muted">주소 받는 방식</span>
				<div class="seg">
					<button type="button" class:on={f.mode === 'dhcp'} aria-pressed={f.mode === 'dhcp'} disabled={!writable} onclick={() => (f.mode = 'dhcp')}>자동 (DHCP)</button>
					<button type="button" class:on={f.mode === 'static'} aria-pressed={f.mode === 'static'} disabled={!writable} onclick={() => (f.mode = 'static')}>고정 IP</button>
				</div>
			</div>
			{#if f.mode === 'static'}
				{#if link.config.mode !== 'static'}
					<p class="caption info">지금 받은 값으로 채웠습니다. 보통 IP 주소의 마지막 숫자만 바꾸면 됩니다 — 공유기의 DHCP 범위 밖 주소를 권장합니다.</p>
				{/if}
				<div class="fields">
					<label><span class="caption muted">IP 주소</span><input bind:value={f.ip} disabled={!writable} inputmode="decimal" spellcheck="false" /></label>
					<label>
						<span class="caption muted">서브넷</span>
						<select bind:value={f.prefix} disabled={!writable}>
							{#each [8, 16, 20, 22, 23, 24, 25, 26, 27, 28] as p (p)}<option value={p}>/{p} ({prefixMask(p)})</option>{/each}
						</select>
					</label>
					<label><span class="caption muted">게이트웨이 (공유기)</span><input bind:value={f.gateway} disabled={!writable} inputmode="decimal" spellcheck="false" /></label>
					<label><span class="caption muted">DNS 서버 (여러 개는 쉼표로)</span><input bind:value={f.dns} disabled={!writable} spellcheck="false" /></label>
				</div>
			{:else}
				<label class="check caption"><input type="checkbox" bind:checked={f.customDNS} disabled={!writable} /> DNS 서버 직접 지정 (공유기가 알려 주는 것 대신)</label>
				{#if f.customDNS}
					<label><span class="caption muted">DNS 서버 (여러 개는 쉼표로)</span><input bind:value={f.dns} disabled={!writable} spellcheck="false" /></label>
				{/if}
			{/if}
			{#if !isMain}<label class="check caption"><input type="checkbox" bind:checked={f.bridge} disabled={!writable} /> 가상 머신이 이 포트로 공유기에 직접 연결 (VM 마다 공유기에서 IP 를 받음)</label>{/if}
			{#if !showAdvanced}
				<button type="button" class="link caption" onclick={() => (showAdvanced = true)}>고급 (MTU)</button>
			{:else}
				<label>
					<span class="caption muted">MTU (비우면 기본 1500 — 점보 프레임은 스위치·PC 도 같아야 함)</span>
					<input type="number" min="576" max="9216" placeholder="기본" value={f.mtu || ''} disabled={!writable} oninput={(e) => (f.mtu = Number(e.currentTarget.value) || 0)} />
				</label>
			{/if}
			{/if}
			{#if confirming}
				<div class="panel" role="dialog" aria-label="네트워크 설정 적용">
					<p><strong>바뀌는 것</strong></p>
					<table>
						<tbody>
							{#each rows as [k, a, b] (k)}<tr><td class="muted">{k}</td><td class="from">{a}</td><td>→</td><td><strong>{b}</strong></td></tr>{/each}
						</tbody>
					</table>
					<p class="caption warn">적용하면 이 화면의 연결이 끊길 수 있습니다. 새 주소로 접속해 <strong>90초 안에 확인</strong>을 누르세요. 누르지 않으면 원래대로 돌아갑니다. 공유 폴더(SMB)와 앱도 새 주소로 다시 연결하세요.</p>
					<label class="check caption"><input type="checkbox" bind:checked={understood} /> 새 주소로 접속해 확인하겠습니다</label>
					<div class="actions">
						<Button onclick={() => (confirming = false)}>취소</Button>
						<Button variant="primary" disabled={!understood} onclick={apply}>적용</Button>
					</div>
				</div>
			{:else}
				<div class="actions">
					<Button onclick={() => (f = initial(link))} disabled={!changed}>되돌리기</Button>
					<Button variant="primary" disabled={!writable || !changed} onclick={() => ((confirming = true), (understood = false), (error = ''))}>적용…</Button>
				</div>
			{/if}
		{/if}
		{#if error}<p class="caption error" role="alert">{error}</p>{/if}
		{#if done}<p class="caption ok" role="status">{done}</p>{/if}
	</div>
</Card>

<style>
	.form {
		display: grid;
		grid-template-columns: minmax(0, 1fr);
		gap: var(--sp-3);
	}

	.form > label,
	.fields label {
		display: grid;
		grid-template-columns: minmax(0, 1fr);
		gap: var(--sp-1);
	}

	.fields {
		display: grid;
		grid-template-columns: repeat(auto-fit, minmax(min(100%, 12rem), 1fr));
		gap: var(--sp-3);
	}

	.row {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: var(--sp-2);
	}

	dl {
		display: grid;
		grid-template-columns: auto minmax(0, 1fr);
		gap: var(--sp-1) var(--sp-3);
		margin: 0;
	}

	dt {
		color: var(--text-muted);
	}

	dd {
		margin: 0;
	}

	.mono {
		font-family: Consolas, 'Cascadia Mono', Menlo, ui-monospace, monospace; /* Korean Windows fonts draw \ as ₩ */
		font-size: var(--fs-caption);
		overflow-wrap: anywhere;
	}

	.seg {
		display: inline-flex;
		border: 1px solid var(--border);
		border-radius: var(--r-control);
		overflow: hidden;
	}

	.seg button {
		background: none;
		border: 0;
		border-right: 1px solid var(--border);
		padding: var(--sp-1) var(--sp-3);
		color: var(--text-muted);
		cursor: pointer;
		font: inherit;
	}

	.seg button:last-child {
		border-right: 0;
	}

	.seg button.on {
		background: var(--surface-2);
		color: var(--text);
		box-shadow: inset 0 -2px 0 var(--accent-start);
	}

	.check,
	.form > label.check {
		display: flex;
		gap: var(--sp-2);
		align-items: flex-start;
	}

	.panel,
	.pending {
		display: grid;
		gap: var(--sp-2);
		padding: var(--sp-3);
		border: 1px solid var(--border);
		border-radius: var(--r-control);
	}

	.pending {
		border-color: var(--warn);
	}

	.panel p,
	.pending p,
	.pending ul {
		margin: 0;
	}

	.pending ul {
		padding-left: var(--sp-4);
		overflow-wrap: anywhere;
	}

	table {
		border-collapse: collapse;
		font-size: var(--fs-caption);
	}

	td {
		padding: 2px var(--sp-2) 2px 0;
		overflow-wrap: anywhere;
	}

	.from {
		color: var(--text-muted);
		text-decoration: line-through;
	}

	.actions {
		display: flex;
		flex-wrap: wrap;
		justify-content: flex-end;
		gap: var(--sp-2);
	}

	.link {
		justify-self: start;
		background: none;
		border: 0;
		padding: 0;
		color: var(--accent-start);
		cursor: pointer;
		text-decoration: underline;
		font: inherit;
	}

	.caption {
		font-size: var(--fs-caption);
		margin: 0;
	}

	.info {
		color: var(--text-muted);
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
