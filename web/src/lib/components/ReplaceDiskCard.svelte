<script lang="ts">
	// Replace a missing array disk with a new one; the slot keeps its name and
	// its files are rebuilt from parity (design §7.2). Shown only while a
	// configured disk is missing.
	import type { Disk, Job } from '#lib/api.ts';
	import { bytes } from '#lib/format.ts';
	import Card from '#lib/ui/Card.svelte';
	import DataTable from '#lib/ui/DataTable.svelte';
	import Button from '#lib/ui/Button.svelte';
	import PlanDialog from '#lib/ui/PlanDialog.svelte';

	let { disks, writable, protected: isProtected }: { disks: Disk[]; writable: boolean; protected: boolean } = $props();

	const inUse = (d: Disk) => (d.partitions ?? []).some((p) => (p.mountpoints ?? []).length > 0);
	let missing = $derived(disks.filter((d) => d.state === 'missing' && (d.role === 'data' || d.role === 'parity')));
	let candidates = $derived(disks.filter((d) => d.role === 'unassigned' && !d.system && !inUse(d)));

	let chosen = $state<Record<string, string>>({});
	let planOp = $state<string | null>(null);
	let params = $state<{ slot: string; id: string }>({ slot: '', id: '' });
	let applied = $state(false);

	function replace(slot: string) {
		params = { slot, id: chosen[slot] };
		planOp = 'replace';
	}

	const disabledTitle = '변경하려면 로그인하세요';
</script>

<PlanDialog bind:op={planOp} {params} onapplied={(_j: Job) => (applied = true)} />

<Card title="디스크 교체">
	{#if applied}
		<p class="notice" role="status">새 디스크를 포맷하고 구성을 저장했습니다. freeraidd가 재시작한 뒤 복구가 자동으로 시작됩니다 — 진행 상황은 하단 상태 바에 표시됩니다.</p>
	{/if}
	{#if !isProtected}
		<p class="caption warn">패리티 디스크가 없어 없어진 디스크의 파일은 복구할 수 없습니다.</p>
	{:else}
		<p class="caption muted intro">
			없어진 디스크 자리에 새 디스크를 연결하고 아래에서 고르면, 새 디스크를 포맷한 뒤 패리티로 파일을 되살립니다. 새 디스크는 없어진 디스크의 파일을 담을 수 있어야 하고, 패리티 디스크보다 크면 안 됩니다.
		</p>
		<DataTable caption="교체가 필요한 디스크" columns={[{ label: '슬롯' }, { label: '없어진 디스크' }, { label: '새 디스크' }, { label: '교체', hideLabel: true }]} rows={missing} key={(d) => d.name}>
			{#snippet row(d)}
				<td><strong>{d.name}</strong></td>
				<td class="mono">{d.id}</td>
				<td>
					{#if candidates.length === 0}
						<span class="muted caption">연결된 새 디스크 없음</span>
					{:else}
						<select bind:value={() => chosen[d.name] ?? '', (v) => (chosen[d.name] = v)} disabled={!writable} aria-label="{d.name}의 새 디스크">
							<option value="">새 디스크 선택…</option>
							{#each candidates as c (c.id)}
								<option value={c.id}>{c.name} · {bytes(c.sizeBytes)} · {c.model}{c.contents ? ` · ${c.contents} 있음` : ''}</option>
							{/each}
						</select>
					{/if}
				</td>
				<td class="actions">
					<Button disabled={!writable || !chosen[d.name]} title={!writable ? disabledTitle : undefined} onclick={() => replace(d.name)}>교체…</Button>
				</td>
			{/snippet}
		</DataTable>
	{/if}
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
	}

	.mono {
		font-family: Consolas, 'Cascadia Mono', Menlo, ui-monospace, monospace; /* Korean Windows fonts draw \ as ₩ */
		font-size: var(--fs-caption);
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

	select:disabled {
		opacity: var(--disabled-opacity);
	}

	.actions {
		display: flex;
		justify-content: flex-end;
	}
</style>
