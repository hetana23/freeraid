<script lang="ts">
	// Virtual machines — docs/ko/design-vms.md.
	import { api, type ISO, type VM, type VMDevice, type VMInput, type VMSnapshot } from '#lib/api.ts';
	import { useArray, useSystem, useVMs } from '#lib/live.svelte.ts';
	import { bytes } from '#lib/format.ts';
	import Card from '#lib/ui/Card.svelte';
	import DataTable from '#lib/ui/DataTable.svelte';
	import Button from '#lib/ui/Button.svelte';
	import StatusBadge from '#lib/ui/StatusBadge.svelte';
	import UsageBar from '#lib/ui/UsageBar.svelte';
	import VMConsole from '#lib/components/VMConsole.svelte';
	import ISOPicker from '#lib/components/ISOPicker.svelte';

	const vms = useVMs();
	const system = useSystem();
	const array = useArray();
	let real = $derived(system.data?.backend === 'snapraid');
	let writable = $derived(!!system.data?.writable);
	const disabledTitle = '변경하려면 로그인하세요';

	let error = $state('');
	let notice = $state('');
	let busy = $state('');
	async function run(what: string, fn: () => Promise<unknown>, done: string) {
		error = notice = '';
		busy = what;
		try {
			await fn();
			notice = done;
			return true;
		} catch (e) {
			error = e instanceof Error ? e.message : String(e);
			return false;
		} finally {
			busy = '';
			await useVMs.refresh();
		}
	}
	const message = (e: unknown) => (e instanceof Error ? e.message : String(e));

	let isos = $state<ISO[]>([]);
	let picking = $state(false);
	// Ports VMs may attach to (설정 › 네트워크).
	let lans = $state<{ id: string; label: string }[]>([]);
	$effect(() => {
		if (real) api.networkStatus().then((s) => (lans = s.links.flatMap((l, i) => (l.bridge ? [{ id: l.bridge, label: `공유기에 직접 연결 (유선 랜 ${i + 1})` }] : []))), () => {});
	});
	// Real devices, loaded when asked for.
	let devices = $state<{ pci: VMDevice[]; usb: VMDevice[]; iommu: boolean } | null>(null);
	const showDevices = () => api.vmDevices().then((d) => (devices = d), (e) => (error = message(e)));
	const kinds: Record<VMDevice['kind'], string> = { gpu: '그래픽카드', audio: '오디오', usb: 'USB', network: '네트워크', storage: '저장장치', other: '기타' };
	function toggle(list: 'pci' | 'usb', d: VMDevice, on: boolean) {
		const ids = [d.id, ...(d.group ?? [])];
		form[list] = on ? [...new Set([...form[list], ...ids])] : form[list].filter((x) => !ids.includes(x));
	}
	const loadISOs = () => api.isos().then((l) => (isos = l), () => {});
	$effect(() => {
		if (real) loadISOs();
	});

	const stateLabel: Record<string, string> = { running: '실행 중', paused: '일시 정지', stopped: '꺼짐', stopping: '끄는 중' };
	const stateStatus = (s: string) => (s === 'running' ? 'ok' : s === 'stopped' ? 'unknown' : 'warn');

	const blank = (): VMInput => ({ name: '', os: 'linux', cpus: 2, memoryMB: 2048, diskGB: 32, iso: '', autostart: false, performance: false, network: '', pci: [], usb: [] });
	let form = $state<VMInput>(blank());
	let editing = $state('');
	let cores = $derived(system.data?.cpuCores ?? 1);
	const mem = (mb: number) => (mb < 1024 ? `${mb}MB` : `${mb / 1024}GB`);
	let totalGB = $derived(Math.round((system.data?.memTotalBytes ?? 0) / 2 ** 30));
	function pickOS(os: 'linux' | 'windows') {
		form.os = os;
		// Windows 11's minimum.
		form.memoryMB = os === 'windows' ? 4096 : 2048;
		form.diskGB = os === 'windows' ? 64 : 32;
	}
	function edit(v: VM) {
		editing = v.name;
		form = { name: v.name, os: v.os as 'linux' | 'windows', cpus: v.cpus ?? v.vcpus, memoryMB: v.memoryMB ?? 2048, diskGB: v.diskGB ?? 32, iso: v.iso ?? '', autostart: !!v.autostart, performance: !!v.performance, network: v.network ?? '', pci: v.pci ?? [], usb: v.usb ?? [] };
		if (form.pci.length + form.usb.length) showDevices();
	}
	function reset() {
		editing = '';
		form = blank();
	}
	async function save() {
		const v = { ...form, name: form.name.trim() };
		const ok = editing
			? await run('save', () => api.updateVM(v), `${v.name} 을(를) 저장했습니다`)
			: await run('save', () => api.createVM(v), `${v.name} 을(를) 만들었습니다 — "시작"을 누르고 "화면"에서 설치하세요`);
		if (ok) reset();
	}

	// Upload with progress (fetch cannot report it).
	let upload = $state<{ name: string; pct: number; xhr: XMLHttpRequest } | null>(null);
	function uploadISO(e: Event) {
		const input = e.currentTarget as HTMLInputElement;
		const f = input.files?.[0];
		input.value = '';
		if (!f) return;
		error = notice = '';
		const xhr = new XMLHttpRequest();
		upload = { name: f.name, pct: 0, xhr };
		xhr.open('PUT', `/api/v1/isos/${encodeURIComponent(f.name)}`);
		xhr.upload.onprogress = (p) => upload && (upload.pct = Math.floor((p.loaded / p.total) * 100));
		xhr.onloadend = () => {
			upload = null;
			if (xhr.status >= 200 && xhr.status < 300) {
				notice = `${f.name} 을(를) 올렸습니다`;
				form.iso ||= f.name;
			} else if (xhr.status) {
				let msg = '';
				try {
					msg = JSON.parse(xhr.responseText).error;
				} catch {
					/* not JSON */
				}
				error = msg || `올리지 못했습니다 (${xhr.status})`;
			} else error = '올리기를 멈췄습니다';
			loadISOs();
		};
		xhr.send(f);
	}

	function picked(name: string) {
		picking = false;
		error = '';
		notice = `${name} 을(를) 목록에 추가했습니다 (복사하지 않음)`;
		form.iso ||= name;
		loadISOs();
	}

	let console_ = $state('');
	let deleting = $state('');
	let withDisk = $state(false);

	// Snapshots and copies of a stopped VM.
	let snaps = $state<{ name: string; list: VMSnapshot[] | null; label: string } | null>(null);
	async function openSnaps(name: string) {
		snaps = { name, list: null, label: '' };
		try {
			const list = await api.vmSnapshots(name);
			if (snaps?.name === name) snaps.list = list;
		} catch (e) {
			error = e instanceof Error ? e.message : String(e);
			snaps = null;
		}
	}
	async function snapAct(fn: () => Promise<unknown>, done: string) {
		const name = snaps!.name;
		if (await run('snap', fn, done)) await openSnaps(name);
	}
	const when = (t: string) => new Date(t).toLocaleString('ko-KR', { dateStyle: 'medium', timeStyle: 'short' });
	async function clone(name: string) {
		const to = prompt(`${name} 을(를) 복사할 새 VM 이름 (영문 소문자·숫자·-)`, `${name}-2`);
		if (!to) return;
		await run('clone', () => api.cloneVM(name, to.trim()), `${name} 을(를) ${to.trim()} (으)로 복사했습니다. 장치 연결과 자동 시작은 빼고 복사합니다`);
	}
</script>

<h1 class="page-title">가상 머신</h1>

{#if error}<p class="msg error" role="alert">{error}</p>{/if}
{#if notice}<p class="msg ok" role="status">{notice}</p>{/if}
{#if !real}
	<p class="muted intro">가상 머신은 어레이를 만든 뒤에 쓸 수 있습니다. {#if system.data?.backend === 'mock'}지금 보이는 목록은 예시 데이터입니다.{:else}먼저 <a href="/storage">디스크 화면</a>에서 어레이를 만드세요.{/if}</p>
{:else if !array.data?.cache}
	<p class="caption warn intro">SSD 풀이 없어 VM 디스크가 disk1(HDD)에 놓입니다 — 느리고, 디스크가 쉬지 못합니다. 디스크 화면에서 SSD 풀을 만드는 것을 권장합니다.</p>
{/if}

{#if console_}<VMConsole name={console_} onclose={() => (console_ = '')} />{/if}

<div class="grid">
	<div class="wide">
		<Card title="가상 머신 목록">
			<DataTable caption="가상 머신" columns={[{ label: '상태' }, { label: '이름' }, { label: '종류' }, { label: 'CPU', numeric: true }, { label: '메모리', numeric: true }, { label: '작업', hideLabel: true }]} rows={vms.data ?? []} key={(v) => v.name}>
				{#snippet row(v)}
					<td><StatusBadge status={stateStatus(v.state)} label={stateLabel[v.state] ?? v.state} /></td>
					<td><strong>{v.name}</strong>{#if v.error}<div class="caption error">{v.error}</div>{/if}</td>
					<td>{v.os === 'windows' ? 'Windows' : v.os === 'linux' ? 'Linux' : v.os}</td>
					<td class="num">{v.vcpus}</td>
					<td class="num">{v.memoryMB ? mem(v.memoryMB) : bytes(v.memBytes)}</td>
					<td class="actions">
						{#if real}
							{#if v.state === 'stopped'}
								<Button variant="primary" disabled={!writable || !!busy} title={!writable ? disabledTitle : undefined} onclick={() => run(v.name, () => api.startVM(v.name), `${v.name} 을(를) 시작했습니다`)}>{busy === v.name ? '시작하는 중…' : '시작'}</Button>
								<Button disabled={!writable || !!busy} onclick={() => edit(v)}>편집</Button>
								<Button disabled={!writable || !!busy} title="지금 상태를 저장해 두고 나중에 되돌립니다" onclick={() => openSnaps(v.name)}>스냅샷</Button>
								<Button disabled={!writable || !!busy} title="같은 디스크와 설정으로 새 VM 을 만듭니다" onclick={() => clone(v.name)}>{busy === 'clone' ? '복사 중…' : '복사'}</Button>
								<Button variant="danger" disabled={!writable || !!busy} onclick={() => ((deleting = v.name), (withDisk = false))}>지우기…</Button>
							{:else}
								<Button onclick={() => (console_ = v.name)}>화면</Button>
								<Button disabled={!writable || !!busy} title="VM 의 전원 버튼을 누른 것과 같습니다" onclick={() => run(v.name, () => api.stopVM(v.name, false), `${v.name} 에 종료 신호를 보냈습니다`)}>종료</Button>
								<Button variant="danger" disabled={!writable || !!busy} title="전원 코드를 뽑은 것과 같습니다" onclick={() => confirm(`${v.name} 을(를) 강제로 끌까요? 저장하지 않은 내용을 잃습니다.`) && run(v.name, () => api.stopVM(v.name, true), `${v.name} 을(를) 강제로 껐습니다`)}>강제 종료</Button>
							{/if}
						{/if}
					</td>
				{/snippet}
			</DataTable>
			{#if real && (vms.data ?? []).length === 0}<p class="muted">아직 가상 머신이 없습니다.</p>{/if}
			{#if snaps}
				<div class="panel" role="dialog" aria-label="스냅샷">
					<p><strong>{snaps.name}</strong> 스냅샷 — 꺼진 VM 의 디스크와 UEFI·TPM 상태를 저장합니다. SSD 풀(XFS)에서는 바로 만들어지고, 바뀐 부분만 자리를 차지합니다.</p>
					{#if !snaps.list}<p class="muted caption">불러오는 중…</p>
					{:else if !snaps.list.length}<p class="muted caption">아직 스냅샷이 없습니다.</p>
					{:else}
						{#each snaps.list as s (s.id)}
							<div class="snap">
								<span>{when(s.time)}{#if s.label} · {s.label}{/if} <span class="muted caption">({s.diskGB}GB)</span></span>
								<span class="actions">
									<Button disabled={!writable || !!busy} onclick={() => confirm(`${snaps!.name} 을(를) ${when(s.time)} 상태로 되돌릴까요?\n\n그 뒤에 VM 안에서 바뀐 내용은 모두 사라집니다. 필요하면 먼저 지금 상태를 스냅샷으로 남기세요.`) && snapAct(() => api.restoreVMSnapshot(snaps!.name, s.id), `${when(s.time)} 상태로 되돌렸습니다`)}>되돌리기</Button>
									<Button variant="danger" disabled={!writable || !!busy} onclick={() => confirm('이 스냅샷을 지울까요? 되돌릴 수 없습니다.') && snapAct(() => api.deleteVMSnapshot(snaps!.name, s.id), '스냅샷을 지웠습니다')}>지우기</Button>
								</span>
							</div>
						{/each}
					{/if}
					<div class="actions">
						<input bind:value={snaps.label} placeholder="메모 (선택, 예: 업데이트 전)" maxlength="100" aria-label="스냅샷 메모" />
						<Button variant="primary" disabled={!writable || !!busy} onclick={() => snapAct(() => api.takeVMSnapshot(snaps!.name, snaps!.label), '스냅샷을 만들었습니다')}>{busy === 'snap' ? '만드는 중…' : '지금 상태 저장'}</Button>
						<Button onclick={() => (snaps = null)}>닫기</Button>
					</div>
				</div>
			{/if}
			{#if deleting}
				<div class="panel" role="dialog" aria-label="VM 지우기">
					<p>가상 머신 <strong>{deleting}</strong> 을(를) 지울까요?</p>
					<label class="check caption"><input type="checkbox" bind:checked={withDisk} /> VM 디스크도 지우기 — 안에 있는 파일을 모두 잃고 되돌릴 수 없습니다</label>
					<div class="actions">
						<Button onclick={() => (deleting = '')}>취소</Button>
						<Button variant="danger" onclick={async () => (await run('delete', () => api.deleteVM(deleting, withDisk), `${deleting} 을(를) 지웠습니다${withDisk ? '' : ' (디스크는 남김)'}`)) && (deleting = '')}>지우기</Button>
					</div>
				</div>
			{/if}
		</Card>
	</div>

	{#if real}
		<Card title={editing ? `편집: ${editing}` : '새 가상 머신'}>
			<form class="form" onsubmit={(e) => { e.preventDefault(); save(); }}>
				{#if !editing}
					<div class="seg">
						<button type="button" class:on={form.os === 'linux'} aria-pressed={form.os === 'linux'} onclick={() => pickOS('linux')}>Linux</button>
						<button type="button" class:on={form.os === 'windows'} aria-pressed={form.os === 'windows'} onclick={() => pickOS('windows')}>Windows</button>
					</div>
					<label><span class="caption muted">이름 (영문 소문자·숫자·-)</span><input bind:value={form.name} placeholder={form.os === 'windows' ? 'win11' : 'ubuntu'} maxlength="31" disabled={!writable} /></label>
				{/if}
				<div class="fields">
					<label><span class="caption muted">CPU (이 PC 는 {cores}개)</span><input type="number" min="1" max={cores} bind:value={form.cpus} disabled={!writable} /></label>
					<label>
						<span class="caption muted">메모리 (이 PC 는 {totalGB}GB)</span>
						<select bind:value={form.memoryMB} disabled={!writable}>
							{#each [...new Set([512, 1024, 2048, 4096, 6144, 8192, 12288, 16384, 24576, 32768, 49152, 65536, form.memoryMB])].sort((a, b) => a - b) as m (m)}<option value={m}>{mem(m)}</option>{/each}
						</select>
					</label>
					<label><span class="caption muted">디스크 (GB)</span><input type="number" min="1" bind:value={form.diskGB} disabled={!writable} /></label>
				</div>
				<label>
					<span class="caption muted">설치 ISO</span>
					<select bind:value={form.iso} disabled={!writable}>
						<option value="">없음</option>
						{#each isos as i (i.name)}<option value={i.name}>{i.name}{i.missing ? ' (파일 없음)' : ''}</option>{/each}
					</select>
				</label>
				<label>
					<span class="caption muted">네트워크</span>
					<select bind:value={form.network} disabled={!writable}>
						<option value="">NAS 뒤에 두기 (다른 PC 에서 VM 으로 접속 안 됨)</option>
						{#each lans as l (l.id)}<option value={l.id}>{l.label}</option>{/each}
						{#if form.network && !lans.some((l) => l.id === form.network)}<option value={form.network}>꺼진 랜 연결 ({form.network})</option>{/if}
					</select>
					{#if !lans.length}<span class="caption muted">VM 이 공유기에서 직접 IP 를 받게 하려면 <a href="/system#network">설정 › 네트워크</a>에서 켜세요.</span>{/if}
				</label>
				{#if devices}
					<fieldset>
						<legend class="caption muted">실제 장치 연결 — 고른 장치는 VM 만 쓸 수 있습니다</legend>
						{#if !devices.iommu}<p class="caption warn">그래픽카드 같은 PCI 장치를 연결하려면 BIOS 설정에서 IOMMU(Intel VT-d 또는 AMD-Vi)를 켜세요.</p>{/if}
						{#each [['usb', devices.usb], ['pci', devices.pci.filter((d) => d.group || !d.blocked || devices!.iommu)]] as [list, all] (list)}
							{#each all as VMDevice[] as d (d.id)}
								{@const taken = d.usedBy && d.usedBy !== editing ? `VM ${d.usedBy} 가 사용` : ''}
								<label class="check caption">
									<input type="checkbox" checked={form[list as 'pci' | 'usb'].includes(d.id)} disabled={!writable || !!d.blocked || !!taken} onchange={(e) => toggle(list as 'pci' | 'usb', d, e.currentTarget.checked)} />
									<span>{kinds[d.kind]} · {d.name}{#if d.blocked || taken}<span class="muted">{` — ${d.blocked || taken}`}</span>{:else if d.group?.length}<span class="muted">{` — 묶인 장치 ${d.group.length}개와 함께`}</span>{/if}</span>
								</label>
							{/each}
						{/each}
					</fieldset>
				{:else}
					<button type="button" class="link caption" onclick={showDevices}>그래픽카드·USB 장치 연결</button>
				{/if}
				<label class="check caption"><input type="checkbox" bind:checked={form.performance} disabled={!writable} /> 성능 모드 — CPU 코어를 이 VM 전용으로 쓰고 메모리를 고정합니다 (게임·작업용)</label>
				<label class="check caption"><input type="checkbox" bind:checked={form.autostart} disabled={!writable} /> 서버가 켜질 때 자동 시작</label>
				<p class="caption muted">디스크는 쓰는 만큼만 공간을 차지합니다.</p>
				<div class="actions">
					{#if editing}<Button onclick={reset}>취소</Button>{/if}
					<Button variant="primary" type="submit" disabled={!writable || !!busy || !form.name.trim()} title={!writable ? disabledTitle : undefined}>{editing ? '저장' : '만들기'}</Button>
				</div>
			</form>
		</Card>

		<Card title="설치 ISO">
			<div class="form">
				{#if isos.length}
					<ul class="isos">
						{#each isos as i (i)}
							<li>
								<span class="iso">
									<span>{i.name}</span>
									{#if i.link}<span class="caption muted mono" title={i.link}>{i.missing ? '⚠ 파일이 없습니다: ' : ''}{i.link}</span>
									{:else}<span class="caption muted">{bytes(i.size)}</span>{/if}
								</span>
								{#if i.link}
									<Button disabled={!writable} onclick={() => confirm(`${i.name} 을(를) 목록에서 뺄까요? 원래 파일(${i.link})은 그대로 남습니다.`) && api.deleteISO(i.name).then(loadISOs, (e) => (error = message(e)))}>목록에서 빼기</Button>
								{:else}
									<Button disabled={!writable} onclick={() => confirm(`${i.name} 을(를) 지울까요?`) && api.deleteISO(i.name).then(loadISOs, (e) => (error = message(e)))}>지우기</Button>
								{/if}
							</li>
						{/each}
					</ul>
				{:else}
					<p class="muted">운영체제를 설치할 ISO 파일을 올리거나, NAS 에 이미 있는 파일을 고르세요.</p>
				{/if}
				<p class="caption muted">Windows 를 빠르게 쓰려면 VM 을 만들기 전에 virtio-win ISO 도 올리세요. 설치 중 "드라이버 로드"에서 고르면 됩니다.</p>
				{#if upload}
					<div><span class="caption">{upload.name} 올리는 중 {upload.pct}%</span><UsageBar value={upload.pct} /></div>
					<div class="actions"><Button onclick={() => upload?.xhr.abort()}>멈추기</Button></div>
				{:else}
					<div class="actions"><label class="file" class:off={!writable}><input type="file" accept=".iso" disabled={!writable} onchange={uploadISO} />ISO 올리기…</label><Button disabled={!writable} title={!writable ? disabledTitle : undefined} onclick={() => (picking = true)}>NAS 에 있는 파일 사용…</Button></div>
				{/if}
			</div>
		</Card>
	{/if}
</div>

{#if picking}<ISOPicker onpicked={picked} onclose={() => (picking = false)} />{/if}

<style>
	.snap {
		display: flex;
		justify-content: space-between;
		align-items: center;
		gap: var(--sp-2);
		padding: var(--sp-1) 0;
		border-top: 1px solid var(--border);
	}

	.page-title {
		font-size: var(--fs-page-title);
		font-weight: var(--fw-semibold);
		margin-bottom: var(--sp-4);
	}

	.intro,
	.msg {
		margin-bottom: var(--sp-3);
	}

	.grid {
		display: grid;
		grid-template-columns: repeat(auto-fill, minmax(min(100%, 26rem), 1fr));
		gap: var(--sp-4);
		align-items: start;
	}

	.wide {
		grid-column: 1 / -1;
		min-width: 0;
	}

	.msg {
		padding: var(--sp-2) var(--sp-3);
		border: 1px solid currentColor;
		border-radius: var(--r-control);
	}

	.form,
	.form label:not(.check, .file) {
		display: grid;
		grid-template-columns: minmax(0, 1fr);
		gap: var(--sp-1);
	}

	.form {
		gap: var(--sp-3);
	}

	fieldset {
		display: grid;
		gap: var(--sp-2);
		border: 1px solid var(--border);
		border-radius: var(--r-control);
		padding: var(--sp-2) var(--sp-3);
		min-width: 0;
	}

	.link {
		justify-self: start;
		background: none;
		border: 0;
		padding: 0;
		color: var(--accent-start);
		cursor: pointer;
		text-decoration: underline;
	}

	.fields {
		display: grid;
		grid-template-columns: repeat(auto-fit, minmax(7rem, 1fr));
		gap: var(--sp-3);
		align-items: end;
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
		padding: var(--sp-1) var(--sp-4);
		color: var(--text-muted);
		cursor: pointer;
		font: inherit;
	}

	.seg button.on {
		background: var(--surface-2);
		color: var(--text);
		box-shadow: inset 0 -2px 0 var(--accent-start);
	}

	.check {
		display: flex;
		gap: var(--sp-2);
		align-items: flex-start;
	}

	.actions {
		display: flex;
		flex-wrap: wrap;
		justify-content: flex-end;
		gap: var(--sp-2);
	}

	.panel {
		display: grid;
		gap: var(--sp-2);
		margin-top: var(--sp-3);
		padding: var(--sp-3);
		border: 1px solid var(--border);
		border-radius: var(--r-control);
	}

	.isos {
		list-style: none;
		margin: 0;
		padding: 0;
		display: grid;
		gap: var(--sp-2);
	}

	.iso {
		display: grid;
		min-width: 0;
	}

	.mono {
		font-family: Consolas, 'Cascadia Mono', Menlo, ui-monospace, monospace;
		overflow-wrap: anywhere;
	}

	.isos li {
		display: flex;
		justify-content: space-between;
		align-items: center;
		gap: var(--sp-2);
		overflow-wrap: anywhere;
	}

	.file {
		position: relative;
		padding: var(--sp-1) var(--sp-3);
		border: 1px solid var(--border);
		border-radius: var(--r-control);
		background: var(--surface-2);
		font-weight: var(--fw-semibold);
		cursor: pointer;
	}

	.file input {
		position: absolute;
		inset: 0;
		opacity: 0;
		cursor: pointer;
	}

	.off {
		opacity: 0.5;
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
