<script lang="ts">
	// Preview → confirm → apply (design-snapraid-backend.md §6.1).
	// Shows what an operation will do before anything changes. Disks whose
	// data would be erased must each be confirmed with the last four
	// characters of their serial number.
	import { api, type Job, type Plan } from '#lib/api.ts';
	import Button from './Button.svelte';
	import StatusBadge from './StatusBadge.svelte';

	let {
		op = $bindable(null),
		params = undefined,
		onapplied
	}: {
		op: string | null; // set to open the dialog for this operation
		params?: unknown; // the operation's parameters (e.g. selected disks)
		onapplied?: (job: Job) => void;
	} = $props();

	let dialog: HTMLDialogElement | undefined = $state();
	let plan = $state<Plan | null>(null);
	let serials = $state<string[]>([]);
	let error = $state('');
	let stale = $state(false);
	let busy = $state(false);

	let destructive = $derived(
		!!plan && ((plan.destroys?.length ?? 0) > 0 || (plan.steps ?? []).some((s) => s.destructive))
	);
	let confirmed = $derived(
		(plan?.destroys ?? []).every((_, i) => (serials[i] ?? '').trim().length === 4)
	);

	async function preview(o: string) {
		plan = null;
		error = '';
		stale = false;
		busy = true;
		try {
			plan = await api.createPlan(o, params);
			serials = (plan.destroys ?? []).map(() => '');
		} catch (e) {
			error = e instanceof Error ? e.message : String(e);
		} finally {
			busy = false;
		}
	}

	$effect(() => {
		if (op && dialog && !dialog.open) {
			dialog.showModal();
			preview(op);
		}
	});

	function close() {
		dialog?.close();
	}

	async function apply() {
		if (!plan) return;
		busy = true;
		error = '';
		try {
			const job = await api.applyPlan(plan.id, serials);
			close();
			onapplied?.(job);
		} catch (e) {
			error = e instanceof Error ? e.message : String(e);
			// Disk change (409), expiry or reuse (404): the plan is gone, offer a fresh preview.
			stale = /changed|expired|no such plan/.test(error);
		} finally {
			busy = false;
		}
	}
</script>

<dialog bind:this={dialog} onclose={() => (op = null)} aria-labelledby="plan-title">
	<header>
		<h2 id="plan-title">{plan?.title ?? '미리보기'}</h2>
		<span class="caption muted">아직 아무것도 바뀌지 않았습니다</span>
	</header>

	{#if busy && !plan}
		<p class="muted">계획을 만드는 중… (디스크 상태를 확인합니다)</p>
	{/if}

	{#if plan}
		<section>
			<h3>실행할 단계</h3>
			<ol>
				{#each plan.steps ?? [] as s (s.title)}
					<li>
						{s.title}
						{#if s.destructive}<StatusBadge status="danger" label="되돌릴 수 없음" />{/if}
					</li>
				{/each}
			</ol>
		</section>

		{#if (plan.warnings ?? []).length > 0}
			<section>
				<h3>주의</h3>
				<ul class="warnings">
					{#each plan.warnings ?? [] as w (w)}<li>{w}</li>{/each}
				</ul>
			</section>
		{/if}

		{#if (plan.destroys ?? []).length > 0}
			<section>
				<h3>데이터가 지워지는 디스크</h3>
				<p class="caption muted">각 디스크의 시리얼 번호 끝 4자리를 입력하세요. 디스크 라벨이나 디스크 화면에서 확인할 수 있습니다.</p>
				{#each plan.destroys ?? [] as d, i (d.id)}
					<label class="serial">
						<span>
							<strong>{d.slot || d.device}</strong>
							<span class="muted">{d.model} · {d.device}</span>
						</span>
						<input bind:value={serials[i]} maxlength="4" autocomplete="off" spellcheck="false" placeholder="끝 4자리" />
					</label>
				{/each}
			</section>
		{/if}

		<p class="caption muted">이 미리보기는 {new Date(plan.expiresAt).toLocaleTimeString()}까지 유효합니다. 그 사이 디스크가 바뀌면 실행이 거부됩니다.</p>
	{/if}

	{#if error}
		<p class="error" role="alert">{error}</p>
	{/if}

	<footer>
		<Button onclick={close}>취소</Button>
		{#if stale && op}
			<Button onclick={() => op && preview(op)}>다시 미리보기</Button>
		{:else if plan}
			<Button variant={destructive ? 'danger' : 'primary'} disabled={busy || !confirmed} onclick={apply}>
				{destructive ? '이해했습니다, 실행' : '실행'}
			</Button>
		{/if}
	</footer>
</dialog>

<style>
	dialog {
		width: min(calc(100vw - 2 * var(--sp-4)), calc(var(--sidebar-min) * 2));
		padding: var(--sp-6);
		border: 1px solid var(--border);
		border-radius: var(--r-card);
		background: var(--surface);
		color: var(--text);
	}

	dialog::backdrop {
		background: color-mix(in srgb, var(--bg) 70%, transparent);
	}

	header {
		display: flex;
		flex-direction: column;
		gap: var(--sp-1);
		margin-bottom: var(--sp-4);
	}

	h2 {
		font-size: var(--fs-page-title);
		font-weight: var(--fw-semibold);
	}

	h3 {
		font-size: var(--fs-caption);
		font-weight: var(--fw-semibold);
		text-transform: uppercase;
		letter-spacing: 0.04em;
		color: var(--text-muted);
		margin-bottom: var(--sp-2);
	}

	section {
		margin-bottom: var(--sp-4);
	}

	ol,
	ul {
		margin: 0;
		padding-left: var(--sp-4);
		display: flex;
		flex-direction: column;
		gap: var(--sp-1);
	}

	.warnings li {
		color: var(--warn);
	}

	.serial {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: var(--sp-3);
		padding: var(--sp-2) 0;
		border-top: 1px solid var(--border);
	}

	.serial > span {
		display: flex;
		flex-direction: column;
	}

	input {
		width: calc(var(--sp-8) * 3);
		height: var(--control-h);
		padding: 0 var(--sp-2);
		border: 1px solid var(--border);
		border-radius: var(--r-control);
		background: var(--surface-2);
		color: var(--text);
		font: inherit;
		font-variant-numeric: tabular-nums;
		text-transform: uppercase;
		letter-spacing: 0.1em;
	}

	.caption {
		font-size: var(--fs-caption);
	}

	.error {
		color: var(--danger);
		margin-bottom: var(--sp-3);
	}

	footer {
		display: flex;
		justify-content: flex-end;
		gap: var(--sp-2);
		margin-top: var(--sp-4);
	}
</style>
