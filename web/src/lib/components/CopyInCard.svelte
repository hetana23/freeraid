<script lang="ts">
	// Migration assistant, step 1: copy the files of a disk that is not in
	// the array (Windows NTFS, external exFAT, old Linux disk) into a pool
	// folder. The source is mounted read-only and never changed.
	import { api, type Disk, type Job, type RAIDSource } from '#lib/api.ts';
	import { bytes } from '#lib/format.ts';
	import Card from '#lib/ui/Card.svelte';
	import DataTable from '#lib/ui/DataTable.svelte';
	import Button from '#lib/ui/Button.svelte';
	import StatusBadge from '#lib/ui/StatusBadge.svelte';
	import PlanDialog from '#lib/ui/PlanDialog.svelte';

	let { disks, writable }: { disks: Disk[]; writable: boolean } = $props();

	// Mirrors SourceSupport in internal/storage/snapraid/copyin.go.
	const copyable = ['ntfs', 'exfat', 'vfat', 'ext2', 'ext3', 'ext4', 'xfs', 'btrfs'];
	function unsupported(fstype: string): string {
		if (copyable.includes(fstype)) return '';
		if (fstype === 'linux_raid_member') return 'Synology/RAID — 위 묶음에서 가져오기';
		if (fstype === 'LVM2_member') return 'LVM — 아직 지원 안 함';
		if (fstype === 'apfs' || fstype === 'hfsplus') return 'macOS — 아직 지원 안 함';
		return fstype ? `${fstype} — 지원 안 함` : '파일시스템 없음';
	}

	type Row = { disk: Disk; part: NonNullable<Disk['partitions']>[number]; why: string };
	let rows = $derived<Row[]>(
		disks
			.filter((d) => d.role === 'unassigned' && !d.system)
			.flatMap((d) => (d.partitions ?? []).filter((p) => p.fstype).map((p) => ({ disk: d, part: p, why: (p.mountpoints ?? []).length ? '사용 중' : unsupported(p.fstype) })))
	);

	// Synology/mdadm disk sets, read from md superblocks (read-only). Fetched
	// again whenever the disk list changes.
	let raid = $state<RAIDSource[]>([]);
	$effect(() => {
		void disks.length;
		api.importSources().then((r) => (raid = r.raid), () => (raid = []));
	});
	let raidFolders = $state<Record<string, string>>({});
	const raidFolderOf = (s: RAIDSource) => raidFolders[s.host] ?? `imported-${s.host}`;
	function copyRaid(s: RAIDSource) {
		params = { raid: s.host, folder: raidFolderOf(s) };
		fromDisk = true;
		planOp = 'copy-in';
	}

	let folders = $state<Record<string, string>>({});
	const folderOf = (r: Row) => folders[r.part.name] ?? `imported-${r.part.label || r.part.name}`;

	let planOp = $state<string | null>(null);
	let params = $state<unknown>(undefined);
	let applied = $state(false);
	let fromDisk = $state(false); // the last copy read disks here (not the network)

	function copyIn(r: Row) {
		params = { id: r.disk.id, partition: r.part.name, folder: folderOf(r) };
		fromDisk = true;
		planOp = 'copy-in';
	}

	// From another NAS or PC over the network (SMB): log in, pick a share.
	let net = $state({ host: '', user: '', password: '', busy: false, error: '', shares: null as string[] | null, login: '', share: '', folder: '' });
	async function listShares() {
		net.busy = true;
		net.error = '';
		try {
			const r = await api.netShares(net.host.trim(), net.user.trim(), net.password);
			net.shares = r.shares;
			net.login = r.login;
			net.password = ''; // kept on the NAS for this copy only
			if (r.shares.length) {
				net.share = r.shares[0];
				net.folder = `imported-${r.shares[0]}`;
			}
		} catch (e) {
			net.error = e instanceof Error ? e.message : String(e);
		} finally {
			net.busy = false;
		}
	}
	function copyNet() {
		fromDisk = false;
		params = { host: net.host.trim(), share: net.share, folder: net.folder.trim(), login: net.login, user: net.user.trim() };
		planOp = 'net-copy-in';
	}

	const disabledTitle = '변경하려면 로그인하세요';
</script>

<PlanDialog bind:op={planOp} {params} onapplied={(_j: Job) => (applied = true)} />

<Card title="파일 가져오기">
	<p class="caption muted intro">
		Windows·외장 디스크·다른 PC의 디스크에 있는 파일을 풀로 복사합니다. 원본 디스크는 읽기만 하고 바꾸지 않습니다. 복사한 뒤 원본을 확인하고, 원하면 그 디스크를 어레이에 추가하세요.
	</p>
	{#if applied}
		<p class="notice" role="status">복사를 시작했습니다 — 진행 상황은 하단 상태 바에 표시됩니다. 끝나면 동기화해야 보호됩니다.{#if fromDisk}
			복사한 파일을 확인한 뒤 원본 디스크들을 어레이 공간으로 쓰려면 <a href="#add-disk">디스크 추가</a>에서 그 디스크를 추가하세요 (그때 포맷되어 원본의 파일은 지워집니다).{/if}</p>
	{/if}
	<section class="net" aria-label="다른 NAS 에서 네트워크로 가져오기">
		<p class="caption"><strong>다른 NAS·PC 에서 네트워크로</strong> <span class="muted">— 디스크를 옮기지 않고, 켜져 있는 예전 NAS(시놀로지 등)의 공유 폴더를 복사합니다</span></p>
		{#if !net.shares}
			<form class="row" onsubmit={(e) => { e.preventDefault(); listShares(); }}>
				<input bind:value={net.host} placeholder="주소 (예: 192.168.0.10)" aria-label="예전 NAS 주소" disabled={!writable} />
				<input bind:value={net.user} placeholder="아이디 (예전 NAS 의)" aria-label="예전 NAS 아이디" autocomplete="off" disabled={!writable} />
				<input type="password" bind:value={net.password} placeholder="비밀번호" aria-label="예전 NAS 비밀번호" autocomplete="off" disabled={!writable} />
				<Button type="submit" disabled={!writable || !net.host.trim() || net.busy}>{net.busy ? '연결 중…' : '공유 폴더 보기'}</Button>
			</form>
		{:else if !net.shares.length}
			<p class="caption warn">{net.host} 에 볼 수 있는 공유 폴더가 없습니다. 아이디를 확인하세요.</p>
			<Button onclick={() => (net.shares = null)}>다시</Button>
		{:else}
			<div class="row">
				<span class="caption">\\{net.host}\</span>
				<select bind:value={net.share} onchange={() => (net.folder = `imported-${net.share}`)} aria-label="가져올 공유 폴더">
					{#each net.shares as s (s)}<option value={s}>{s}</option>{/each}
				</select>
				<span class="caption">→ 풀 폴더</span>
				<input bind:value={net.folder} aria-label="대상 폴더" />
				<Button disabled={!writable || !net.folder.trim()} onclick={copyNet}>가져오기…</Button>
				<Button onclick={() => (net.shares = null)}>다른 NAS</Button>
			</div>
		{/if}
		{#if net.error}<p class="caption warn">{net.error}</p>{/if}
	</section>
	{#if raid.length > 0}
		<DataTable caption="Synology/RAID 디스크 묶음" columns={[{ label: 'NAS' }, { label: '디스크' }, { label: 'RAID' }, { label: '상태' }, { label: '풀 폴더' }, { label: '가져오기', hideLabel: true }]} rows={raid} key={(s) => s.host}>
			{#snippet row(s)}
				<td><strong>{s.host}</strong></td>
				<td>{s.disks.join(', ')}</td>
				<td class="caption">{#each s.arrays as a (a.uuid)}<div>{a.name} · {a.level} · {a.present}/{a.devices}</div>{/each}</td>
				<td>{#if s.problem}<span title={s.problem}><StatusBadge status="warn" label="디스크 부족" /></span>{:else}<StatusBadge status="ok" label="가져오기 가능" />{/if}</td>
				<td>
					<input type="text" value={raidFolderOf(s)} oninput={(e) => (raidFolders[s.host] = e.currentTarget.value)} disabled={!!s.problem || !writable} aria-label="{s.host} 대상 폴더" />
				</td>
				<td class="actions">
					<Button disabled={!!s.problem || !writable} title={s.problem || (!writable ? disabledTitle : undefined)} onclick={() => copyRaid(s)}>가져오기…</Button>
				</td>
			{/snippet}
		</DataTable>
		{#each raid.filter((s) => s.problem) as s (s.host)}<p class="caption warn">{s.host}: {s.problem}</p>{/each}
	{/if}
	<DataTable caption="가져올 수 있는 파티션" columns={[{ label: '디스크' }, { label: '파티션' }, { label: '크기', numeric: true }, { label: '상태' }, { label: '풀 폴더' }, { label: '가져오기', hideLabel: true }]} rows={rows} key={(r) => r.part.name}>
		{#snippet row(r)}
			<td><strong>{r.disk.name}</strong> <span class="muted">{r.disk.model}</span></td>
			<td>{r.part.name} · {r.part.fstype}{#if r.part.label}<span class="muted">{` · ${r.part.label}`}</span>{/if}</td>
			<td class="num">{bytes(r.part.sizeBytes)}</td>
			<td>{#if r.why}<StatusBadge status="unknown" label={r.why} />{:else}<StatusBadge status="ok" label="가져오기 가능" />{/if}</td>
			<td>
				<input type="text" value={folderOf(r)} oninput={(e) => (folders[r.part.name] = e.currentTarget.value)} disabled={!!r.why || !writable} aria-label="{r.part.name} 대상 폴더" />
			</td>
			<td class="actions">
				<Button disabled={!!r.why || !writable || !folderOf(r).trim()} title={!writable ? disabledTitle : undefined} onclick={() => copyIn(r)}>가져오기…</Button>
			</td>
		{/snippet}
	</DataTable>
</Card>

<style>
	.intro {
		margin-bottom: var(--sp-3);
	}

	.net {
		margin-bottom: var(--sp-3);
		padding-bottom: var(--sp-3);
		border-bottom: 1px solid var(--border);
	}

	.row {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: var(--sp-2);
		margin-top: var(--sp-2);
	}

	.row input {
		width: auto;
		flex: 1 1 14ch;
	}

	select {
		height: var(--control-h);
		padding: 0 var(--sp-2);
		border: 1px solid var(--border);
		border-radius: var(--r-control);
		background: var(--surface-2);
		color: var(--text);
		font: inherit;
	}

	.notice {
		margin-bottom: var(--sp-3);
		padding: var(--sp-3);
		border: 1px solid var(--ok);
		border-radius: var(--r-control);
	}

	.caption {
		font-size: var(--fs-caption);
	}

	.warn {
		color: var(--warn);
		margin-top: var(--sp-2);
	}

	input {
		height: var(--control-h);
		width: 100%;
		min-width: 10ch;
		padding: 0 var(--sp-2);
		border: 1px solid var(--border);
		border-radius: var(--r-control);
		background: var(--surface-2);
		color: var(--text);
		font: inherit;
	}

	input:disabled {
		opacity: var(--disabled-opacity);
	}

	.actions {
		display: flex;
		justify-content: flex-end;
	}
</style>
