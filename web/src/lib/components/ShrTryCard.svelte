<script lang="ts">
	// Check whether a Synology disk can be used as it is. Nothing is written
	// to the disk (docs/ko/design-migration.md §5).
	import { api, type Disk } from '#lib/api.ts';
	import { bytes, jobStateLabel } from '#lib/format.ts';
	import { useJobs } from '#lib/live.svelte.ts';
	import { statusOf } from '#lib/status.ts';
	import Button from '#lib/ui/Button.svelte';
	import Card from '#lib/ui/Card.svelte';
	import PlanDialog from '#lib/ui/PlanDialog.svelte';
	import StatusBadge from '#lib/ui/StatusBadge.svelte';

	// canKeep: no array yet, so the disk can become the data disk as it is.
	let { disks, writable, canKeep }: { disks: Disk[]; writable: boolean; canKeep: boolean } = $props();

	const jobs = useJobs();
	let last = $derived((jobs.data ?? []).find((j) => j.kind === 'shr-try' || j.kind === 'keep-shr') ?? null);
	let busy = $derived((jobs.data ?? []).some((j) => j.state === 'running'));
	let error = $state('');
	let planOp = $state<string | null>(null);
	let params = $state({ id: '' });

	async function start(d: Disk) {
		error = '';
		try {
			await api.tryShr(d.id);
		} catch (e) {
			error = e instanceof Error ? e.message : String(e);
		}
	}
</script>

<PlanDialog bind:op={planOp} {params} />

<Card title="시놀로지 디스크">
	<p class="muted">
		시놀로지에서 쓰던 디스크를 <strong>포맷하지 않고</strong> 이어 쓸 수 있습니다. "열리는지 확인"은 디스크를 바꾸지 않습니다.
	</p>
	{#each disks as d (d.id)}
		<div class="row">
			<span><strong>{d.name}</strong> · {bytes(d.sizeBytes)} · {d.model}</span>
			<span class="buttons">
				<Button disabled={!writable || busy} title={!writable ? '변경하려면 로그인하세요' : undefined} onclick={() => start(d)}>열리는지 확인</Button>
				{#if canKeep}
					<Button
						variant="primary"
						disabled={!writable || busy}
						title={!writable ? '변경하려면 로그인하세요' : undefined}
						onclick={() => {
							params = { id: d.id };
							planOp = 'keep-shr';
						}}>이어 쓰기</Button
					>
				{/if}
			</span>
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

	.buttons {
		display: flex;
		flex-wrap: wrap;
		gap: var(--sp-2);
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
