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
		planOp = 'copy-in';
	}

	let folders = $state<Record<string, string>>({});
	const folderOf = (r: Row) => folders[r.part.name] ?? `imported-${r.part.label || r.part.name}`;

	let planOp = $state<string | null>(null);
	let params = $state<unknown>(undefined);
	let applied = $state(false);

	function copyIn(r: Row) {
		params = { id: r.disk.id, partition: r.part.name, folder: folderOf(r) };
		planOp = 'copy-in';
	}

	const disabledTitle = '이 기기에서는 변경할 수 없습니다 (로그인 기능 전까지 서버 자신만 가능)';
</script>

<PlanDialog bind:op={planOp} {params} onapplied={(_j: Job) => (applied = true)} />

<Card title="Import files">
	<p class="caption muted intro">
		Windows·외장 디스크·다른 PC의 디스크에 있는 파일을 풀로 복사합니다. 원본 디스크는 읽기만 하고 바꾸지 않습니다. 복사한 뒤 원본을 확인하고, 원하면 그 디스크를 어레이에 추가하세요.
	</p>
	{#if applied}
		<p class="notice" role="status">복사를 시작했습니다 — 진행 상황은 하단 상태 바에 표시됩니다. 끝나면 동기화해야 보호됩니다.</p>
	{/if}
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
