<script lang="ts">
	// Check whether a Synology disk can be used as it is. Nothing is written
	// to the disk (docs/ko/design-migration.md §5).
	import { api, type Disk } from '#lib/api.ts';
	import { bytes, jobStateLabel } from '#lib/format.ts';
	import { useJobs } from '#lib/live.svelte.ts';
	import { statusOf } from '#lib/status.ts';
	import Button from '#lib/ui/Button.svelte';
	import Card from '#lib/ui/Card.svelte';
	import StatusBadge from '#lib/ui/StatusBadge.svelte';

	let { disks, writable }: { disks: Disk[]; writable: boolean } = $props();

	const jobs = useJobs();
	let last = $derived((jobs.data ?? []).find((j) => j.kind === 'shr-try') ?? null);
	let busy = $derived((jobs.data ?? []).some((j) => j.state === 'running'));
	let error = $state('');

	async function start(d: Disk) {
		error = '';
		try {
			await api.tryShr(d.id);
		} catch (e) {
			error = e instanceof Error ? e.message : String(e);
		}
	}
</script>

<Card title="시놀로지 디스크">
	<p class="muted">
		시놀로지에서 쓰던 디스크를 freeRaid 에서 열 수 있는지 확인합니다. <strong>디스크의 내용은 바뀌지 않습니다</strong> — 쓰기 시험도 메모리에서만 합니다.
	</p>
	{#each disks as d (d.id)}
		<div class="row">
			<span><strong>{d.name}</strong> · {bytes(d.sizeBytes)} · {d.model}</span>
			<Button disabled={!writable || busy} title={!writable ? '변경하려면 로그인하세요' : undefined} onclick={() => start(d)}>열리는지 확인</Button>
		</div>
	{/each}
	{#if error}<p class="error" role="alert">{error}</p>{/if}
	{#if last}
		<div class="result" role="status">
			<StatusBadge
				status={last.state === 'running' ? 'unknown' : statusOf(last.state === 'succeeded' ? 'healthy' : 'error')}
				label={last.state === 'running' ? '확인 중' : (jobStateLabel[last.state] ?? last.state)}
			/>
			<span>{last.error || last.progress.message}</span>
		</div>
		{#if last.log?.length}
			<ul class="log">
				{#each last.log as l, i (i)}<li>{l}</li>{/each}
			</ul>
		{/if}
	{/if}
</Card>

<style>
	.row,
	.result {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: var(--sp-2) var(--sp-3);
		margin-top: var(--sp-3);
	}

	.row {
		justify-content: space-between;
	}

	.log {
		margin: var(--sp-2) 0 0;
		padding-left: var(--sp-4);
		color: var(--text-muted);
		font-size: var(--fs-caption);
		overflow-wrap: anywhere;
	}

	.error {
		margin-top: var(--sp-3);
		color: var(--danger);
	}
</style>
