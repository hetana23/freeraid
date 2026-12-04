<script lang="ts">
	// Docker apps — docs/ko/design-docker.md. Every app is a Compose project;
	// "simple" apps are a compose file with one service.
	import { api, type App, type AppReport } from '#lib/api.ts';
	import { useApps, useArray, useSystem } from '#lib/live.svelte.ts';
	import { statusOf } from '#lib/status.ts';
	import { ago, bytes } from '#lib/format.ts';
	import { toCompose, type FolderRow, type PortRow } from '#lib/compose.ts';
	import Card from '#lib/ui/Card.svelte';
	import Button from '#lib/ui/Button.svelte';
	import StatusBadge from '#lib/ui/StatusBadge.svelte';

	const apps = useApps();
	const system = useSystem();
	const array = useArray();
	let real = $derived(system.data?.backend === 'snapraid');
	let writable = $derived(!!system.data?.writable);
	let hasCache = $derived(!!array.data?.cache);
	let host = $derived(typeof location === 'undefined' ? 'freeraid' : location.hostname);
	const disabledTitle = '변경하려면 로그인하세요';

	let error = $state('');
	let notice = $state('');
	async function run(fn: () => Promise<unknown>, done: string) {
		error = notice = '';
		try {
			await fn();
			notice = done;
			await useApps.refresh();
			return true;
		} catch (e) {
			error = e instanceof Error ? e.message : String(e);
			return false;
		}
	}

	const stateLabel: Record<App['state'], string> = {
		running: '실행 중',
		stopped: '정지',
		partial: '일부 실행',
		starting: '작업 중',
		error: '오류'
	};
	const opLabel: Record<string, string> = {
		install: '설치 중 (이미지 받는 중)',
		update: '업데이트 중',
		start: '시작 중',
		stop: '정지 중',
		remove: '지우는 중',
		backup: '백업 중'
	};

	let tab = $state<'simple' | 'compose'>('simple');

	// Simple form → compose.
	let simple = $state({
		image: '',
		ports: [{ host: '', container: '', proto: 'tcp' }] as PortRow[],
		folders: [{ host: './config', container: '/config', readOnly: false }] as FolderRow[],
		env: '',
		nobodyUser: true
	});
	function simpleToCompose() {
		form.compose = toCompose({ name: form.name.trim(), ...simple });
		tab = 'compose';
	}

	// Updates and backups.
	let checkingUpdates = $state(false);
	async function checkUpdates() {
		checkingUpdates = true;
		error = notice = '';
		try {
			const r = await api.checkAppUpdates();
			await useApps.refresh();
			const n = (apps.data ?? []).filter((a) => a.updateAvailable).length;
			notice = n ? `업데이트가 있는 앱 ${n}개` : '모든 앱이 최신입니다';
			if (r.error) error = `일부 이미지는 확인하지 못했습니다: ${r.error}`;
		} catch (e) {
			error = e instanceof Error ? e.message : String(e);
		} finally {
			checkingUpdates = false;
		}
	}

	// Add / edit form.
	const example = `services:
  web:
    image: traefik/whoami
    ports:
      - "8081:80"
    volumes:
      - ./data:/data            # → 이 앱의 appdata 폴더
      - /mnt/user/media:/media:ro
    restart: unless-stopped`;
	let editing = $state<string | null>(null);
	let form = $state({ name: '', compose: '', env: '' });
	let showEnv = $state(false);
	let report = $state<AppReport | null>(null);
	let acknowledged = $state(false);
	let checking = $state(false);

	function resetForm() {
		editing = null;
		tab = 'simple';
		form = { name: '', compose: '', env: '' };
		report = null;
		acknowledged = false;
		showEnv = false;
	}
	async function edit(a: App) {
		error = '';
		try {
			const got = await api.app(a.name);
			editing = a.name;
			form = { name: got.name, compose: got.compose, env: got.env };
			showEnv = !!got.env;
			report = null;
			acknowledged = false;
		} catch (e) {
			error = e instanceof Error ? e.message : String(e);
		}
	}
	// Any change invalidates the last check.
	$effect(() => {
		void form.name;
		void form.compose;
		void form.env;
		report = null;
		acknowledged = false;
	});
	async function check() {
		error = '';
		checking = true;
		try {
			const r = await api.checkApp({ name: form.name.trim(), compose: form.compose, env: form.env }, !!editing);
			report = r;
		} catch (e) {
			error = e instanceof Error ? e.message : String(e);
		} finally {
			checking = false;
		}
	}
	let canSave = $derived(!!report && report.errors.length === 0 && (report.warnings.length === 0 || acknowledged));
	async function save() {
		const a = { name: form.name.trim(), compose: form.compose, env: form.env };
		const ok = editing
			? await run(() => api.updateApp(a, acknowledged), `앱 ${a.name}을(를) 저장했습니다 — 바뀐 컨테이너를 다시 만듭니다`)
			: await run(() => api.createApp(a, acknowledged), `앱 ${a.name}을(를) 만들었습니다 — 이미지를 받은 뒤 시작합니다 (몇 분 걸릴 수 있음)`);
		if (ok) resetForm();
	}

	// Logs.
	let logsFor = $state<string | null>(null);
	let logs = $state('');
	async function showLogs(name: string) {
		logsFor = name;
		logs = '불러오는 중…';
		try {
			logs = (await api.appLogs(name, 300)).log || '(로그 없음)';
		} catch (e) {
			logs = e instanceof Error ? e.message : String(e);
		}
	}

	// Delete.
	let deleting = $state<string | null>(null);
	let removeData = $state(false);
	async function confirmDelete() {
		const name = deleting!;
		if (await run(() => api.deleteApp(name, removeData), removeData ? `앱 ${name}과(와) appdata를 지우는 중입니다` : `앱 ${name}을(를) 지우는 중입니다 (appdata는 남김)`)) {
			deleting = null;
			removeData = false;
			if (editing === name) resetForm();
		}
	}
</script>

<h1 class="page-title">앱</h1>

{#if error}<p class="msg error" role="alert">{error}</p>{/if}
{#if notice}<p class="msg ok" role="status">{notice}</p>{/if}

{#if !real}
	<p class="muted intro">앱은 어레이를 만든 뒤에 쓸 수 있습니다. {#if system.data?.backend === 'mock'}지금 보이는 목록은 예시 데이터입니다.{:else}먼저 <a href="/storage">디스크 화면</a>에서 어레이를 만드세요.{/if}</p>
{:else if !hasCache}
	<p class="caption warn intro">SSD 캐시가 없어 앱 데이터가 disk1 에 놓입니다 — 앱이 HDD 를 계속 깨웁니다. 디스크 화면에서 SSD 캐시를 만드는 것을 권장합니다.</p>
{/if}

<div class="grid">
	<Card title="앱 목록">
		{#if real && (apps.data ?? []).length > 0}
			<div class="toolbar">
				<Button disabled={checkingUpdates} onclick={checkUpdates}>{checkingUpdates ? '확인 중…' : '업데이트 확인'}</Button>
				<Button disabled={!writable} title={!writable ? disabledTitle : '앱을 잠깐 멈추고 appdata 를 어레이(/mnt/user/backups/appdata)로 복사합니다'} onclick={() => run(() => api.backupApps(), '앱 데이터 백업을 시작했습니다 (하단 상태 바)')}>지금 백업</Button>
			</div>
		{/if}
		<div class="list">
			<table>
				<caption class="visually-hidden">앱 목록</caption>
				<thead>
					<tr><th scope="col">상태</th><th scope="col" class="wide">이름</th><th scope="col">포트</th><th scope="col" class="num">CPU</th><th scope="col" class="num">메모리</th></tr>
				</thead>
				{#each apps.data ?? [] as a (a.name)}
					{@const on = a.state === 'running' || a.state === 'partial'}
					<tbody>
						<tr>
							<td><StatusBadge status={statusOf(a.state)} label={a.op ? (opLabel[a.op] ?? a.op) : (stateLabel[a.state] ?? a.state)} /></td>
							<td class="wide">
								<strong>{a.name}</strong>
								{#if (a.services ?? 0) > 1}<span class="muted">{` · 서비스 ${a.running}/${a.services}`}</span>{/if}
								{#if a.updateAvailable}<span class="caption warn">{' · 업데이트 있음'}</span>{/if}
								<div class="mono muted">{a.image}</div>
								{#if a.error}<div class="caption danger" title={a.error}>{a.error.split('\n').at(-1)}</div>{/if}
								{#if on}<div class="caption muted narrow">CPU {a.cpuPercent.toFixed(1)}%{a.memBytes ? ` · ${bytes(a.memBytes)}` : ''}</div>{/if}
							</td>
							<td>
								{#each a.ports ?? [] as p (p)}
									<a class="port" href={`http://${host}:${p}`} target="_blank" rel="noopener">{p}</a>
								{/each}
							</td>
							<td class="num">{on ? `${a.cpuPercent.toFixed(1)}%` : '—'}</td>
							<td class="num">{a.memBytes ? bytes(a.memBytes) : '—'}</td>
						</tr>
						<tr class="below">
							<td colspan="5">
								<div class="actions">
									<span class="caption muted backup">{a.lastBackup ? `백업 ${ago(a.lastBackup)}` : '백업 없음'}</span>
							{#if real}
								{#if a.updateAvailable}
									<Button variant="primary" disabled={!writable || !!a.op} title={!writable ? disabledTitle : '새 이미지를 받아 다시 만듭니다. 시작되지 않으면 이전 버전으로 되돌립니다'} onclick={() => run(() => api.updateAppImages(a.name), `앱 ${a.name}을(를) 업데이트하는 중입니다`)}>업데이트</Button>
								{/if}
								{#if a.state === 'running' || a.state === 'partial'}
									<Button disabled={!writable || !!a.op} title={!writable ? disabledTitle : undefined} onclick={() => run(() => api.stopApp(a.name), `앱 ${a.name}을(를) 멈추는 중입니다`)}>정지</Button>
								{:else}
									<Button disabled={!writable || !!a.op} title={!writable ? disabledTitle : undefined} onclick={() => run(() => api.startApp(a.name), `앱 ${a.name}을(를) 시작하는 중입니다`)}>시작</Button>
								{/if}
								<Button onclick={() => showLogs(a.name)}>로그</Button>
								<Button disabled={!writable || !!a.op} title={!writable ? disabledTitle : undefined} onclick={() => edit(a)}>편집</Button>
								<Button variant="danger" disabled={!writable || !!a.op} title={!writable ? disabledTitle : undefined} onclick={() => ((deleting = a.name), (removeData = false))}>지우기…</Button>
							{/if}
								</div>
							</td>
						</tr>
					</tbody>
				{/each}
			</table>
		</div>
		{#if real && (apps.data ?? []).length === 0}<p class="muted empty">아직 앱이 없습니다. 앱이 없으면 Docker 엔진도 돌지 않습니다.</p>{/if}

		{#if deleting}
			<div class="panel" role="dialog" aria-label="앱 지우기">
				<p>앱 <strong>{deleting}</strong>을(를) 지울까요? 컨테이너와 부팅 USB의 compose 파일이 지워집니다.</p>
				<label class="caption"><input type="checkbox" bind:checked={removeData} /> appdata 폴더(앱의 설정·DB)도 지우기 — 되돌릴 수 없습니다</label>
				<div class="row-actions">
					<Button onclick={() => (deleting = null)}>취소</Button>
					<Button variant="danger" onclick={confirmDelete}>지우기</Button>
				</div>
			</div>
		{/if}

		{#if logsFor}
			<div class="panel">
				<div class="row-actions between">
					<strong>{logsFor} 로그 (최근 300줄)</strong>
					<span>
						<Button onclick={() => showLogs(logsFor!)}>새로 고침</Button>
						<Button onclick={() => (logsFor = null)}>닫기</Button>
					</span>
				</div>
				<pre class="logs">{logs}</pre>
			</div>
		{/if}
	</Card>

	{#if real}
		<Card title={editing ? `앱 편집: ${editing}` : '새 앱'}>
			{#if !editing}
				<div class="tabs" role="tablist">
					<button type="button" role="tab" aria-selected={tab === 'simple'} class:on={tab === 'simple'} onclick={() => (tab = 'simple')}>간단 폼</button>
					<button type="button" role="tab" aria-selected={tab === 'compose'} class:on={tab === 'compose'} onclick={() => (tab = 'compose')}>compose 붙여넣기</button>
				</div>
			{/if}
			{#if tab === 'simple' && !editing}
				<form class="form" onsubmit={(e) => { e.preventDefault(); simpleToCompose(); }}>
					<label>
						<span class="caption muted">이름 (영문 소문자·숫자·-)</span>
						<input bind:value={form.name} disabled={!writable} placeholder="myapp" maxlength="63" />
					</label>
					<label>
						<span class="caption muted">이미지 (Docker Hub 는 nginx:latest, GitHub 는 ghcr.io/주인/이름:latest)</span>
						<input bind:value={simple.image} disabled={!writable} placeholder="nginx:latest 또는 ghcr.io/주인/이름:latest" />
					</label>
					<fieldset>
						<legend class="caption muted">포트 (서버 포트 → 컨테이너 포트)</legend>
						{#each simple.ports as p, i (i)}
							<div class="row">
								<input aria-label="서버 포트" bind:value={p.host} placeholder="8081" inputmode="numeric" />
								<span>→</span>
								<input aria-label="컨테이너 포트" bind:value={p.container} placeholder="80" inputmode="numeric" />
								<select aria-label="프로토콜" bind:value={p.proto}><option value="tcp">TCP</option><option value="udp">UDP</option></select>
								<button type="button" class="link caption" onclick={() => simple.ports.splice(i, 1)}>빼기</button>
							</div>
						{/each}
						<button type="button" class="link caption" onclick={() => simple.ports.push({ host: '', container: '', proto: 'tcp' })}>포트 추가</button>
					</fieldset>
					<fieldset>
						<legend class="caption muted">폴더 (./이름 = 이 앱의 appdata, 공유는 /mnt/user/공유이름)</legend>
						{#each simple.folders as f, i (i)}
							<div class="row">
								<input aria-label="서버 폴더" bind:value={f.host} placeholder="./config" />
								<span>→</span>
								<input aria-label="컨테이너 폴더" bind:value={f.container} placeholder="/config" />
								<label class="caption inline"><input type="checkbox" bind:checked={f.readOnly} /> 읽기 전용</label>
								<button type="button" class="link caption" onclick={() => simple.folders.splice(i, 1)}>빼기</button>
							</div>
						{/each}
						<button type="button" class="link caption" onclick={() => simple.folders.push({ host: '', container: '', readOnly: false })}>폴더 추가</button>
					</fieldset>
					<label>
						<span class="caption muted">환경 변수 (한 줄에 이름=값, 선택)</span>
						<textarea class="code" rows="3" bind:value={simple.env} spellcheck="false"></textarea>
					</label>
					<label class="caption inline"><input type="checkbox" bind:checked={simple.nobodyUser} /> PUID·PGID·TZ 넣기 (linuxserver.io 이미지 등 — 공유와 같은 소유자로 파일을 씀)</label>
					<div class="row-actions">
						<Button type="submit" disabled={!writable || !form.name.trim() || !simple.image.trim()}>compose 만들기 →</Button>
					</div>
				</form>
			{:else}
			<form class="form" onsubmit={(e) => { e.preventDefault(); if (canSave) save(); else check(); }}>
				<label>
					<span class="caption muted">이름 (영문 소문자·숫자·-)</span>
					<input bind:value={form.name} disabled={!!editing || !writable} placeholder="whoami" maxlength="63" />
				</label>
				<label>
					<span class="caption muted">compose.yaml — 상대 경로(./data)는 이 앱의 appdata 폴더, 공유는 /mnt/user/공유이름</span>
					<textarea class="code" rows="14" bind:value={form.compose} disabled={!writable} placeholder={example} spellcheck="false"></textarea>
				</label>
				{#if showEnv}
					<label>
						<span class="caption muted">.env (선택) — 비밀번호 등 변수. ${'{'}APPDATA{'}'}, ${'{'}PUID{'}'}, ${'{'}PGID{'}'}, ${'{'}TZ{'}'} 는 자동으로 채워집니다</span>
						<textarea class="code" rows="4" bind:value={form.env} disabled={!writable} spellcheck="false"></textarea>
					</label>
				{:else}
					<button type="button" class="link caption" onclick={() => (showEnv = true)}>.env 변수 추가</button>
				{/if}

				{#if report}
					<div class="report">
						{#each report.errors as e}<p class="caption danger">✕ {e}</p>{/each}
						{#each report.warnings as w}<p class="caption warn">! {w}</p>{/each}
						{#if report.errors.length === 0}
							<p class="caption muted">서비스 {report.services.join(', ')}{report.ports.length ? ` · 포트 ${report.ports.join(', ')}` : ''}</p>
						{/if}
						{#if report.errors.length === 0 && report.warnings.length > 0}
							<label class="caption"><input type="checkbox" bind:checked={acknowledged} /> 위 경고를 이해했고 이대로 실행합니다</label>
						{/if}
					</div>
				{/if}

				<div class="row-actions">
					{#if editing}<Button onclick={resetForm}>취소</Button>{/if}
					{#if canSave}
						<Button variant="primary" type="submit" disabled={!writable}>{editing ? '저장하고 다시 만들기' : '만들고 시작'}</Button>
					{:else}
						<Button type="submit" disabled={!writable || checking || !form.name.trim() || !form.compose.trim()} title={!writable ? disabledTitle : undefined}>{checking ? '검사 중…' : '검사'}</Button>
					{/if}
				</div>
			</form>
			{/if}
		</Card>
	{/if}
</div>

<style>
	.page-title {
		font-size: var(--fs-page-title);
		font-weight: var(--fw-semibold);
		margin-bottom: var(--sp-4);
	}

	.intro {
		margin-bottom: var(--sp-3);
	}

	.grid {
		display: grid;
		grid-template-columns: repeat(auto-fit, minmax(min(100%, 30rem), 1fr));
		gap: var(--sp-4);
		align-items: start;
	}

	.msg {
		margin-bottom: var(--sp-3);
		padding: var(--sp-2) var(--sp-3);
		border-radius: var(--r-control);
		border: 1px solid var(--border);
	}

	.msg.error {
		border-color: var(--danger);
		color: var(--danger);
	}

	.msg.ok {
		border-color: var(--ok);
	}

	.caption {
		font-size: var(--fs-caption);
	}

	.warn {
		color: var(--warn);
	}

	.danger {
		color: var(--danger);
	}

	.mono {
		font-family: ui-monospace, monospace;
		font-size: var(--fs-caption);
		word-break: break-all;
	}

	.toolbar {
		display: flex;
		flex-wrap: wrap;
		justify-content: flex-end;
		gap: var(--sp-2);
		margin-bottom: var(--sp-3);
	}

	.list {
		container-type: inline-size;
		border: 1px solid var(--border);
		border-radius: var(--r-control);
		overflow: hidden;
	}

	.list table {
		width: 100%;
		border-collapse: collapse;
	}

	.list th {
		height: var(--row-h);
		padding: 0 var(--sp-3);
		background: var(--surface-2);
		color: var(--text-muted);
		font-size: var(--fs-caption);
		font-weight: var(--fw-semibold);
		text-align: left;
		white-space: nowrap;
	}

	.list td {
		padding: var(--sp-4) var(--sp-3) 0;
		vertical-align: top;
		line-height: 1.6;
	}

	.list .below td {
		padding: var(--sp-3) var(--sp-3) var(--sp-4);
	}

	.list tbody + tbody {
		border-top: 1px solid var(--border);
	}

	.list .wide {
		width: 100%;
	}

	.list .num {
		text-align: right;
		white-space: nowrap;
		font-variant-numeric: tabular-nums;
	}

	.list .narrow {
		display: none;
	}

	.backup {
		margin-right: auto;
	}

	/* Narrow card: CPU and memory go under the name. */
	@container (max-width: 34rem) {
		.list .num {
			display: none;
		}

		.list .narrow {
			display: block;
		}
	}

	@container (max-width: 380px) {
		.backup {
			flex: 1 1 100%;
		}
	}

	.tabs {
		display: flex;
		gap: var(--sp-1);
		margin-bottom: var(--sp-3);
		border-bottom: 1px solid var(--border);
	}

	.tabs button {
		background: none;
		border: 0;
		border-bottom: 2px solid transparent;
		padding: var(--sp-2) var(--sp-3);
		color: var(--text-muted);
		cursor: pointer;
	}

	.tabs button.on {
		color: inherit;
		border-bottom-color: var(--accent-start);
	}

	fieldset {
		border: 1px solid var(--border);
		border-radius: var(--r-control);
		padding: var(--sp-2) var(--sp-3);
		display: grid;
		gap: var(--sp-2);
	}

	.row {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: var(--sp-2);
	}

	.row input:not([type='checkbox']) {
		flex: 1;
		min-width: 5rem;
	}

	.form label.inline {
		display: flex;
		align-items: center;
		gap: var(--sp-1);
	}

	.port {
		display: block;
		white-space: nowrap;
		overflow-wrap: normal;
		margin-right: var(--sp-2);
	}

	.empty {
		margin-top: var(--sp-3);
	}

	.actions {
		display: flex;
		flex-wrap: wrap;
		justify-content: flex-end;
		align-items: center;
		gap: var(--sp-2);
	}

	.form {
		display: grid;
		gap: var(--sp-3);
	}

	.form label {
		display: grid;
		gap: var(--sp-1);
	}

	.code {
		font-family: ui-monospace, monospace;
		font-size: var(--fs-caption);
		resize: vertical;
		width: 100%;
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

	.report {
		display: grid;
		gap: var(--sp-1);
		padding: var(--sp-2) var(--sp-3);
		border: 1px solid var(--border);
		border-radius: var(--r-control);
	}

	.panel {
		display: grid;
		gap: var(--sp-2);
		margin-top: var(--sp-3);
		padding: var(--sp-3);
		border: 1px solid var(--border);
		border-radius: var(--r-control);
	}

	.row-actions {
		display: flex;
		flex-wrap: wrap;
		justify-content: flex-end;
		align-items: center;
		gap: var(--sp-2);
	}

	.row-actions.between {
		justify-content: space-between;
	}

	.logs {
		max-height: 24rem;
		overflow: auto;
		margin: 0;
		padding: var(--sp-2);
		font-size: var(--fs-caption);
		background: var(--surface-2, transparent);
		border-radius: var(--r-control);
		white-space: pre-wrap;
		word-break: break-all;
	}
</style>
