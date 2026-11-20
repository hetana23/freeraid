<script lang="ts">
	import {
		history,
		useApps,
		useArray,
		useDisks,
		useShares,
		useSystem,
		useVMs
	} from '#lib/live.svelte.ts';
	import { bytes, duration, percent } from '#lib/format.ts';
	import Panel from '#lib/components/Panel.svelte';
	import Meter from '#lib/components/Meter.svelte';
	import Ring from '#lib/components/Ring.svelte';
	import Sparkline from '#lib/components/Sparkline.svelte';
	import DiskRow from '#lib/components/DiskRow.svelte';
	import Activity from '@lucide/svelte/icons/activity';
	import Boxes from '@lucide/svelte/icons/boxes';
	import HardDrive from '@lucide/svelte/icons/hard-drive';
	import FolderOpen from '@lucide/svelte/icons/folder-open';
	import Monitor from '@lucide/svelte/icons/monitor';
	import ShieldCheck from '@lucide/svelte/icons/shield-check';
	import ShieldAlert from '@lucide/svelte/icons/shield-alert';
	import TriangleAlert from '@lucide/svelte/icons/triangle-alert';
	import ExternalLink from '@lucide/svelte/icons/external-link';
	import ArrowUpCircle from '@lucide/svelte/icons/circle-arrow-up';
	import WifiOff from '@lucide/svelte/icons/wifi-off';

	const system = useSystem();
	const array = useArray();
	const disks = useDisks();
	const shares = useShares();
	const apps = useApps();
	const vms = useVMs();

	let parity = $derived((disks.data ?? []).filter((d) => d.role === 'parity'));
	let data = $derived((disks.data ?? []).filter((d) => d.role === 'data'));
	let cache = $derived((disks.data ?? []).filter((d) => d.role === 'cache'));
	let diskWarnings = $derived((disks.data ?? []).filter((d) => !d.smartOk).length);

	let usedPct = $derived(array.data ? percent(array.data.usedBytes, array.data.sizeBytes) : 0);
	let memPct = $derived(
		system.data ? percent(system.data.memUsedBytes, system.data.memTotalBytes) : 0
	);
	let running = $derived((apps.data ?? []).filter((a) => a.state === 'running').length);
	let updates = $derived((apps.data ?? []).filter((a) => a.updateAvailable).length);
	let vmsRunning = $derived((vms.data ?? []).filter((v) => v.state === 'running').length);

	const parityLabel = { realtime: '실시간 패리티', snapshot: '스냅샷 패리티', none: '패리티 없음' };

	// Stable color per app name for the letter avatar.
	const hue = (name: string) => [...name].reduce((h, c) => (h * 31 + c.charCodeAt(0)) % 360, 7);

	// App web UIs are given as ":port" relative to this host.
	const appUrl = (u: string) =>
		u.startsWith(':') ? `${location.protocol}//${location.hostname}${u}` : u;
</script>

{#if array.error}
	<div class="error-banner"><WifiOff size={16} /> freeraidd에 연결할 수 없습니다: {array.error}</div>
{/if}

<div class="board">
	<!-- Left column: system + apps -->
	<div class="col side">
		<Panel title="시스템" icon={Activity} href="/system">
			{#snippet summary()}
				{#if system.data}<span class="faint">v{system.data.version}</span>{/if}
			{/snippet}
			{#if system.data}
				<div class="rings">
					<Ring pct={system.data.cpuPercent} label="CPU" sub="{system.data.cpuCores}코어" warnAt={70} dangerAt={90} />
					<Ring pct={memPct} label="메모리" sub="{bytes(system.data.memUsedBytes)} / {bytes(system.data.memTotalBytes)}" />
				</div>
				<div class="spark">
					<div class="spark-head">
						<span class="muted">CPU 추이</span>
						<span class="faint">최근 3분</span>
					</div>
					<Sparkline values={history.cpu} />
				</div>
				<div class="tiles">
					<div class="tile"><span class="faint">부하</span><b>{system.data.load1.toFixed(2)}</b></div>
					<div class="tile"><span class="faint">가동</span><b>{duration(system.data.uptimeSeconds)}</b></div>
					<div class="tile"><span class="faint">백엔드</span><b>{system.data.backend}</b></div>
				</div>
			{:else}
				<p class="empty">불러오는 중…</p>
			{/if}
		</Panel>

		<Panel title="앱" icon={Boxes} href="/apps">
			{#snippet summary()}
				<span class="muted">{running}/{(apps.data ?? []).length} 실행</span>
				{#if updates > 0}<span class="tag sm accent"><ArrowUpCircle size={11} /> {updates}</span>{/if}
			{/snippet}
			{#each apps.data ?? [] as app (app.name)}
				<div class="item">
					<span class="avatar" style:--h={hue(app.name)}>{app.name[0]}</span>
					<span class="grow app-name">
						<span class="name">{app.name}</span>
						<span class="faint sub">{app.state === 'running' ? bytes(app.memBytes) : '중지됨'}</span>
					</span>
					{#if app.updateAvailable}
						<span class="update" title="업데이트 가능"><ArrowUpCircle size={15} /></span>
					{/if}
					<span class="dot {app.state === 'running' ? 'ok' : 'off'}"></span>
					{#if app.state === 'running' && app.webUrl}
						<a class="open" href={appUrl(app.webUrl)} target="_blank" rel="noopener" title="열기">
							<ExternalLink size={14} />
						</a>
					{:else}
						<span class="open"></span>
					{/if}
				</div>
			{/each}
		</Panel>
	</div>

	<!-- Main column: array, shares, VMs -->
	<div class="col main">
		<Panel title="어레이" icon={HardDrive} href="/storage">
			{#snippet summary()}
				{#if array.data}
					{#if diskWarnings > 0}
						<span class="tag warn"><TriangleAlert size={12} /> 경고 {diskWarnings}</span>
					{/if}
					<span class="tag {array.data.protected ? 'ok' : 'danger'}">
						{#if array.data.protected}<ShieldCheck size={12} />{:else}<ShieldAlert size={12} />{/if}
						{array.data.protected ? '보호 중' : '보호 안 됨'}
					</span>
					<span class="muted">{parityLabel[array.data.parityMode]}</span>
				{/if}
			{/snippet}

			{#if array.data}
				<div class="capacity">
					<div class="cap-main">
						<span class="cap-num">{bytes(array.data.usedBytes)}</span>
						<span class="muted">/ {bytes(array.data.sizeBytes)} 사용</span>
					</div>
					<div class="cap-side">
						<span><b>{usedPct}%</b> <span class="faint">사용률</span></span>
						<span><b>{bytes(array.data.sizeBytes - array.data.usedBytes)}</b> <span class="faint">여유</span></span>
						<span><b>{array.data.dataDisks}+{array.data.parityDisks}</b> <span class="faint">데이터+패리티</span></span>
					</div>
					<Meter pct={usedPct} size="lg" />
				</div>
			{/if}

			<div class="group">패리티</div>
			{#each parity as d (d.id)}<DiskRow disk={d} />{/each}
			<div class="group">데이터 <span class="count">{data.length}</span></div>
			{#each data as d (d.id)}<DiskRow disk={d} />{/each}
			{#if cache.length}
				<div class="group">캐시 풀</div>
				{#each cache as d (d.id)}<DiskRow disk={d} />{/each}
			{/if}
		</Panel>

		<div class="pair">
			<Panel title="공유" icon={FolderOpen} href="/shares">
				{#snippet summary()}<span class="muted">{(shares.data ?? []).length}개</span>{/snippet}
				{#each shares.data ?? [] as s (s.name)}
					<div class="item">
						<span class="grow app-name">
							<span class="name">{s.name}</span>
							<span class="faint sub">{s.comment}</span>
						</span>
						<span class="tags">
							{#if s.smb}<span class="tag sm">SMB</span>{/if}
							{#if s.nfs}<span class="tag sm">NFS</span>{/if}
							{#if s.useCache}<span class="tag sm accent">캐시</span>{/if}
						</span>
						<span class="size">{bytes(s.usedBytes)}</span>
					</div>
				{/each}
			</Panel>

			<Panel title="VM" icon={Monitor} href="/vms">
				{#snippet summary()}
					<span class="muted">{vmsRunning}/{(vms.data ?? []).length} 실행</span>
				{/snippet}
				{#each vms.data ?? [] as vm (vm.name)}
					<div class="item">
						<span class="vm-icon" class:on={vm.state === 'running'}><Monitor size={15} /></span>
						<span class="grow app-name">
							<span class="name">{vm.name}</span>
							<span class="faint sub">{vm.os} · {vm.vcpus} vCPU · {bytes(vm.memBytes)}</span>
						</span>
						<span class="tag sm {vm.state === 'running' ? 'ok' : vm.state === 'paused' ? 'warn' : ''}">
							{vm.state === 'running' ? '실행 중' : vm.state === 'paused' ? '일시정지' : '중지'}
						</span>
					</div>
				{:else}
					<p class="empty">VM이 없습니다</p>
				{/each}
			</Panel>
		</div>
	</div>
</div>

<style>
	.board {
		display: grid;
		grid-template-columns: minmax(280px, 340px) minmax(0, 1fr);
		gap: 16px;
		align-items: start;
	}

	.col {
		display: flex;
		flex-direction: column;
		gap: 16px;
		min-width: 0;
	}

	.pair {
		display: grid;
		grid-template-columns: repeat(auto-fit, minmax(340px, 1fr));
		gap: 16px;
		align-items: start;
	}

	/* system panel */
	.rings {
		display: grid;
		grid-template-columns: 1fr 1fr;
		gap: 8px;
		padding: 8px 8px 4px;
	}

	.spark {
		margin: 8px 8px 0;
		padding: 10px 12px 6px;
		border-radius: var(--radius);
		background: var(--track);
	}

	.spark-head {
		display: flex;
		justify-content: space-between;
		font-size: 11.5px;
		margin-bottom: 4px;
	}

	.tiles {
		display: grid;
		grid-template-columns: repeat(3, 1fr);
		gap: 8px;
		padding: 8px;
	}

	.tile {
		display: flex;
		flex-direction: column;
		gap: 2px;
		padding: 8px 10px;
		border-radius: var(--radius);
		background: var(--track);
		min-width: 0;
	}

	.tile span {
		font-size: 11px;
	}

	.tile b {
		font-weight: 650;
		font-size: 13px;
		white-space: nowrap;
		overflow: hidden;
		text-overflow: ellipsis;
	}

	/* generic list item */
	.item {
		display: flex;
		align-items: center;
		gap: 10px;
		min-height: 46px;
		padding: 0 10px;
		border-radius: var(--radius);
		min-width: 0;
		transition: background 0.15s ease;
	}

	.item:hover {
		background: var(--surface-hover);
	}

	.grow {
		flex: 1;
		min-width: 0;
	}

	.app-name {
		display: flex;
		flex-direction: column;
		line-height: 1.25;
	}

	.name {
		font-weight: 600;
		white-space: nowrap;
	}

	.sub {
		font-size: 11.5px;
		white-space: nowrap;
		overflow: hidden;
		text-overflow: ellipsis;
	}

	.avatar {
		display: grid;
		place-items: center;
		width: 30px;
		height: 30px;
		border-radius: 9px;
		flex: none;
		font-size: 13px;
		font-weight: 700;
		color: hsl(var(--h) 65% var(--avatar-fg));
		background: hsl(var(--h) 55% var(--avatar-bg));
	}

	.update {
		display: grid;
		color: var(--accent);
	}

	.open {
		display: grid;
		place-items: center;
		width: 28px;
		height: 28px;
		border-radius: 8px;
		color: var(--faint);
		transition: all 0.15s ease;
	}

	a.open:hover {
		color: var(--accent);
		background: color-mix(in srgb, var(--accent) 14%, transparent);
	}

	.vm-icon {
		display: grid;
		place-items: center;
		width: 30px;
		height: 30px;
		border-radius: 9px;
		flex: none;
		color: var(--faint);
		background: var(--track);
	}

	.vm-icon.on {
		color: var(--ok);
		background: color-mix(in srgb, var(--ok) 14%, transparent);
	}

	.tags {
		display: flex;
		gap: 4px;
	}

	.size {
		width: 64px;
		text-align: right;
		font-weight: 600;
		white-space: nowrap;
	}

	/* array capacity header */
	.capacity {
		display: grid;
		grid-template-columns: auto 1fr;
		align-items: end;
		gap: 10px 16px;
		margin: 4px 2px 6px;
		padding: 14px 14px 16px;
		border-radius: var(--radius);
		background: var(--track);
	}

	.cap-main {
		display: flex;
		align-items: baseline;
		gap: 8px;
	}

	.cap-num {
		font-size: 26px;
		font-weight: 750;
		letter-spacing: -0.03em;
		line-height: 1;
	}

	.cap-side {
		display: flex;
		justify-content: flex-end;
		gap: 18px;
		font-size: 12.5px;
	}

	.cap-side b {
		font-weight: 650;
	}

	.capacity :global(.meter) {
		grid-column: 1 / -1;
	}

	.group {
		display: flex;
		align-items: center;
		gap: 6px;
		padding: 12px 10px 4px;
		font-size: 11px;
		font-weight: 650;
		color: var(--faint);
		text-transform: uppercase;
		letter-spacing: 0.06em;
	}

	.count {
		padding: 0 6px;
		border-radius: 999px;
		background: var(--track);
		color: var(--muted);
	}

	.empty {
		margin: 0;
		padding: 8px 10px;
		color: var(--muted);
	}

	@media (max-width: 960px) {
		.board {
			grid-template-columns: 1fr;
		}

		.side {
			order: 2;
		}
	}

	@media (max-width: 600px) {
		.capacity {
			grid-template-columns: 1fr;
		}

		.cap-side {
			justify-content: flex-start;
		}

		.cap-num {
			font-size: 22px;
		}
	}
</style>
