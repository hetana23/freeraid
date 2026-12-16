<script lang="ts">
	// Docker settings. Every change is saved at once.
	import { api, type AppSettings, type AppsLAN, type DockerSpace, type NetLink } from '#lib/api.ts';
	import { useSystem } from '#lib/live.svelte.ts';
	import { bytes } from '#lib/format.ts';
	import Button from '#lib/ui/Button.svelte';
	import Card from '#lib/ui/Card.svelte';
	import Dialog from '#lib/ui/Dialog.svelte';
	import Switch from '#lib/ui/Switch.svelte';
	import DockerNav from '#lib/components/docker/DockerNav.svelte';
	import GitHubLoginCard from '#lib/components/docker/GitHubLoginCard.svelte';
	import ScheduleInput from '#lib/components/settings/ScheduleInput.svelte';

	const system = useSystem();
	let can = $derived(!!system.data?.writable);
	let st = $state<AppSettings | null>(null);
	let saved = $state('');
	let missing = $state(false);
	let space = $state<DockerSpace | null>(null);
	let error = $state('');
	let notice = $state('');
	const measure = () => api.dockerSpace().then((s) => (space = s), () => {});
	$effect(() => {
		api.appSettings().then((s) => ((saved = JSON.stringify({ ...s, lanTaken: undefined, leftover: undefined, leftoverBytes: undefined })), (st = s)), () => (missing = true));
		measure();
	});

	// Saved half a second after the last change. Switching Docker off asks.
	let ask = $state(false);
	$effect(() => {
		const now = JSON.stringify(st ? { ...st, lanTaken: undefined, leftover: undefined, leftoverBytes: undefined } : st);
		if (!st || !saved || now === saved) return;
		if (!st.enabled && JSON.parse(saved).enabled) {
			ask = true;
			return;
		}
		const t = setTimeout(() => save(now), 500);
		return () => clearTimeout(t);
	});
	async function save(now: string) {
		error = notice = '';
		try {
			await api.setAppSettings(JSON.parse(now));
			notice = '저장했습니다';
		} catch (e) {
			error = e instanceof Error ? e.message : String(e);
			// Saved, but the network was not changed under its apps: keep it.
			if (error.startsWith('설정은 저장했지만')) saved = now;
			else st = { ...JSON.parse(saved), lanTaken: st?.lanTaken, leftover: st?.leftover, leftoverBytes: st?.leftoverBytes };
			return;
		}
		saved = now;
	}
	async function turnOff() {
		ask = false;
		await save(JSON.stringify(st));
	}
	function keepOn() {
		ask = false;
		if (st && JSON.parse(saved).enabled) st.enabled = true;
	}

	let moving = $state(false);
	async function moveToSSD() {
		if (!confirm('앱을 잠깐 멈추고 앱 폴더를 SSD 로 옮길까요?\n\n복사가 끝난 앱만 데이터 디스크의 예전 폴더를 지웁니다. SSD 에 이미 있던 폴더는 <앱>.before-move 로 남겨 둡니다.')) return;
		moving = true;
		error = notice = '';
		try {
			await api.moveAppData();
			notice = '옮기는 중입니다 — 하단 상태 바에 진행 상황이 보입니다';
			if (st) st.leftover = [];
		} catch (e) {
			error = e instanceof Error ? e.message : String(e);
		}
		moving = false;
	}
	let cleaning = $state(false);
	async function clean() {
		cleaning = true;
		error = notice = '';
		try {
			await api.pruneImages();
			notice = '안 쓰는 이미지를 정리했습니다';
			await measure();
		} catch (e) {
			error = e instanceof Error ? e.message : String(e);
		}
		cleaning = false;
	}
	// Apps' own addresses on the home network: edited here, saved with 적용.
	let links = $state<NetLink[]>([]);
	let draft = $state<AppsLAN | null>(null);
	$effect(() => {
		api.networkStatus().then((n) => (links = n.links.filter((l) => l.up && l.addrs.some((a) => a.includes('.')))), () => {});
	});
	// A proposal from the port: its network, the router, the top 16 addresses.
	function propose(port: string): AppsLAN {
		const l = links.find((x) => x.name === port) ?? links[0];
		const cidr = l?.addrs.find((a) => a.includes('.')) ?? '192.168.0.2/24';
		const [ip, bits] = cidr.split('/');
		const n = ip.split('.').map(Number);
		const b = Number(bits);
		const v = (((n[0] << 24) >>> 0) + (n[1] << 16) + (n[2] << 8) + n[3]) >>> 0;
		const mask = b ? (~0 << (32 - b)) >>> 0 : 0;
		const dot = (x: number) => [x >>> 24, (x >> 16) & 255, (x >> 8) & 255, x & 255].join('.');
		const net = (v & mask) >>> 0;
		const top = (net | (~mask >>> 0)) >>> 0;
		return { parent: l?.name ?? '', subnet: `${dot(net)}/${b}`, gateway: l?.gateway || dot(net + 1), range: `${dot((top - 15) >>> 0)}/28` };
	}
	function lanSwitch() {
		if (!st) return;
		if (st.lan) {
			st.lan = null; // saved by the effect; refused while apps use it
			draft = null;
		} else draft = propose(links[0]?.name ?? '');
	}
	function applyLAN() {
		if (!st || !draft) return;
		st.lan = { ...draft };
		draft = null;
	}
	let total = $derived(space ? Math.max(space.images + space.appData + space.logs, 1) : 1);
	let place = $derived(space?.where.startsWith('/mnt/cache') ? 'SSD 풀' : '데이터 디스크');
</script>

<h1 class="visually-hidden">Docker 설정</h1>
<DockerNav>
	{#if error}<span class="error" role="alert">{error}</span>{:else if notice}<span class="ok" role="status">{notice}</span>{/if}
</DockerNav>

{#if missing}
	<p class="muted">Docker 설정은 어레이를 만든 뒤에 바꿀 수 있습니다. 먼저 <a class="link" href="/storage">디스크 화면</a>에서 어레이를 만드세요.</p>
{:else if st}
	<div class="cols">
		<div>
			<Card title="기본">
				<div class="rows">
					<div><div class="pair"><span>Docker 사용<small>끄면 모든 앱이 멈춥니다. 앱과 설정은 남습니다.</small></span><Switch label="Docker 사용" checked={st.enabled} disabled={!can} onclick={() => (st!.enabled = !st!.enabled)} /></div></div>
					<div class="pair"><span>앱 폴더 위치</span><span>{space ? place : '—'}</span></div>
				</div>
			</Card>
			{#if st.leftover?.length}
				<Card title="SSD 로 옮길 앱 폴더">
					<div class="rows">
						<div><p>SSD 풀을 만들기 전의 앱 폴더가 데이터 디스크에 남아 있습니다 ({st.leftover.join(', ')} · {bytes(st.leftoverBytes ?? 0)}). 앱은 지금 SSD 의 폴더를 쓰므로, 예전 설정과 데이터를 쓰려면 옮기세요. 옮기면 디스크도 잠들 수 있습니다.</p></div>
						<div class="pair"><span></span><span class="act"><Button variant="primary" disabled={!can || moving} onclick={moveToSSD}>{moving ? '시작하는 중…' : 'SSD 로 옮기기'}</Button></span></div>
					</div>
				</Card>
			{/if}
			<Card title="업데이트">
				<div class="rows">
					<div><span>새 버전 확인</span><ScheduleInput label="새 버전 확인 일정" bind:value={st.updateCheck} disabled={!can} /></div>
					<div><div class="pair"><span>자동으로 업데이트<small>확인할 때 새 버전이 있으면 바로 적용합니다. 시작되지 않으면 이전 버전으로 되돌립니다. 앱 목록의 메뉴에서 앱마다 따로 정할 수 있습니다.</small></span><Switch label="자동으로 업데이트" checked={st.autoUpdate} disabled={!can} onclick={() => (st!.autoUpdate = !st!.autoUpdate)} /></div></div>
				</div>
			</Card>
			<Card title="LAN 에 직접 연결">
				<div class="rows">
					<div><div class="pair"><span>앱이 공유기에서 자기 주소 받기<small>Unraid 의 br0 와 같습니다. 켜면 앱 설치 화면의 네트워크에서 고를 수 있습니다. 그 앱은 NAS 자신과 NAS 의 다른 앱에서는 접속할 수 없습니다.</small></span><Switch label="LAN 에 직접 연결" checked={!!st.lan || !!draft} disabled={!can} onclick={lanSwitch} /></div></div>
					{#if draft}
						<div class="pair"><label for="lanport">NAS 포트</label>
							<select id="lanport" value={draft.parent} onchange={(e) => (draft = propose(e.currentTarget.value))}>
								{#each links as l (l.name)}<option value={l.name}>{l.name} ({l.addrs.find((a) => a.includes('.'))})</option>{/each}
							</select></div>
						<div class="pair"><label for="lansub">집 네트워크</label><input id="lansub" bind:value={draft.subnet} /></div>
						<div class="pair"><label for="langw">공유기</label><input id="langw" bind:value={draft.gateway} /></div>
						<div><div class="pair"><label for="lanrange">앱용 주소 범위</label><input id="lanrange" bind:value={draft.range} /></div>
							<p>공유기가 다른 기기에 나눠 주지 않는 범위여야 합니다. 공유기 DHCP 범위를 확인하세요 (보통 맨 끝 16개는 비어 있습니다).</p></div>
						<div class="pair"><span></span><span class="act"><Button variant="secondary" onclick={() => (draft = null)}>취소</Button><Button disabled={!can || !draft.parent} onclick={applyLAN}>적용</Button></span></div>
					{:else if st.lan}
						<div class="pair"><span>NAS 포트</span><span>{st.lan.parent}</span></div>
						<div class="pair"><span>앱용 주소 범위</span><span>{st.lan.range}</span></div>
						<div class="pair"><span>쓰는 주소</span><span>{st.lanTaken?.length ? st.lanTaken.join(', ') : '없음'}</span></div>
					{/if}
				</div>
			</Card>
			<GitHubLoginCard writable={can} />
		</div>
		<div>
			<Card title="저장 공간">
				{#if space}
					<div class="bar" aria-hidden="true">
						<i style:width="{(space.images / total) * 100}%"></i><i style:width="{(space.appData / total) * 100}%"></i><i style:width="{(space.logs / total) * 100}%"></i>
					</div>
					<div class="rows tight">
						<div class="pair"><span><i class="key"></i>앱 이미지</span><span>{bytes(space.images)}</span></div>
						<div class="pair"><span><i class="key two"></i>앱 폴더</span><span>{bytes(space.appData)}</span></div>
						<div class="pair"><span><i class="key three"></i>로그</span><span>{bytes(space.logs)}</span></div>
						<div class="pair"><span>안 쓰는 이미지</span><span class="act">{bytes(space.unused)} <Button disabled={!can || cleaning || !space.unused} onclick={clean}>{cleaning ? '정리 중…' : '정리'}</Button></span></div>
					</div>
				{:else}<p class="muted">재는 중…</p>{/if}
			</Card>
			<Card title="백업">
				<div class="rows">
					<div><span>자동 백업</span><ScheduleInput label="자동 백업 일정" bind:value={st.backup} disabled={!can} /><p>앱을 잠깐 멈추고 앱 폴더를 디스크로 복사합니다.</p></div>
					<div class="pair">
						<label for="keep">보관 개수</label>
						<select id="keep" bind:value={st.keep} disabled={!can}>
							{#each [...new Set([1, 2, 3, 4, 7, 14, 30, st.keep])].sort((a, b) => a - b) as n (n)}<option value={n}>{n}개</option>{/each}
						</select>
					</div>
				</div>
			</Card>
		</div>
	</div>
{/if}

{#if ask}
	<Dialog title="Docker 끄기" onclose={keepOn}>
		<p>실행 중인 앱이 모두 멈춥니다. 앱과 설정은 남아 있고, 다시 켜면 앱도 다시 시작합니다.</p>
		{#snippet actions()}
			<Button onclick={keepOn}>취소</Button>
			<Button variant="danger" onclick={turnOff}>끄기</Button>
		{/snippet}
	</Dialog>
{/if}

<style>
	.cols {
		display: grid;
		grid-template-columns: repeat(auto-fit, minmax(min(100%, 26rem), 1fr));
		align-items: start;
		gap: var(--sp-4);
	}

	.cols > div {
		display: grid;
		gap: var(--sp-4);
		min-width: 0;
	}

	.rows {
		display: grid;
	}

	.rows > div:not(.pair) {
		display: grid;
	}

	.rows > div {
		gap: var(--sp-2);
		padding: var(--sp-3) 0;
		border-top: 1px solid var(--border);
	}

	.rows > div:first-child {
		border-top: 0;
		padding-top: 0;
	}

	.rows > div:last-child {
		padding-bottom: 0;
	}

	.rows.tight > div {
		border: 0;
		padding: var(--sp-1) 0;
	}

	.pair {
		display: flex;
		gap: var(--sp-3);
		align-items: center;
		justify-content: space-between;
		min-height: var(--control-h);
	}

	.act {
		display: flex;
		align-items: center;
		gap: var(--sp-3);
	}

	select {
		height: var(--control-h);
		padding: 0 var(--sp-2);
		border: 1px solid var(--border);
		border-radius: var(--r-control);
		background: var(--bg);
		color: var(--text);
		font: inherit;
	}

	small {
		display: block;
	}

	p,
	small {
		color: var(--text-muted);
		font-size: var(--fs-caption);
		word-break: keep-all;
	}

	.bar {
		display: flex;
		gap: 2px;
		height: var(--sp-2);
		margin-bottom: var(--sp-3);
		border-radius: var(--r-pill);
		overflow: hidden;
	}

	.bar i,
	.key {
		background: var(--ok);
	}

	.bar i:nth-child(2),
	.two {
		opacity: 0.6;
	}

	.bar i:nth-child(3),
	.three {
		opacity: 0.35;
	}

	.key {
		display: inline-block;
		width: var(--sp-2);
		height: var(--sp-2);
		margin-right: var(--sp-2);
		border-radius: var(--r-pill);
	}

	.ok {
		color: var(--ok);
	}

	.error {
		color: var(--danger);
	}

	.link {
		text-decoration: underline;
	}
</style>
