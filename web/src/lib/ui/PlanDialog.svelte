<script lang="ts">
	// Preview → confirm → apply (design-snapraid-backend.md §6.1).
	// Shows what an operation will do before anything changes. If disks
	// would be erased, they are listed and the user must tick an explicit
	// acknowledgement before the button enables.
	import { api, type Job, type Plan } from '#lib/api.ts';
	import { bytes } from '#lib/format.ts';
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
	let acknowledged = $state(false);
	let error = $state('');
	let stale = $state(false);
	let busy = $state(false);

	let destructive = $derived(
		!!plan && ((plan.destroys?.length ?? 0) > 0 || (plan.steps ?? []).some((s) => s.destructive))
	);
	let erases = $derived((plan?.destroys ?? []).length > 0);
	let confirmed = $derived((!erases && !plan?.confirm) || acknowledged);

	async function preview(o: string) {
		plan = null;
		error = '';
		stale = false;
		busy = true;
		try {
			plan = await api.createPlan(o, params);
			acknowledged = false;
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
			const job = await api.applyPlan(plan.id, acknowledged);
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

		{#if erases}
			<section>
				<h3>데이터가 지워지는 디스크</h3>
				<ul class="erase">
					{#each plan.destroys ?? [] as d (d.id)}
						<li>
							<strong>{d.slot || d.device}</strong>
							<span>{bytes(d.sizeBytes)} · {d.model}</span>
							<span class="muted">{d.device}</span>
							{#if d.contents}<span class="lost">지금 들어 있음: {d.contents}</span>{/if}
						</li>
					{/each}
				</ul>
				<label class="ack">
					<input type="checkbox" bind:checked={acknowledged} />
					<span>위 디스크 {plan.destroys?.length}개의 데이터가 모두 지워지고 되돌릴 수 없다는 것을 이해했습니다</span>
				</label>
			</section>
		{/if}

		{#if plan.confirm && !erases}
			<label class="ack">
				<input type="checkbox" bind:checked={acknowledged} />
				<span>{plan.confirm}</span>
			</label>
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

	.erase {
		list-style: none;
		padding: 0;
	}

	.erase li {
		display: flex;
		flex-wrap: wrap;
		gap: var(--sp-1) var(--sp-3);
		padding: var(--sp-2) 0;
		border-top: 1px solid var(--border);
	}

	.lost {
		flex-basis: 100%;
		color: var(--danger);
		font-weight: 600;
	}

	.ack {
		display: flex;
		align-items: flex-start;
		gap: var(--sp-2);
		margin-top: var(--sp-3);
		padding: var(--sp-3);
		border: 1px solid var(--danger);
		border-radius: var(--r-control);
		cursor: pointer;
	}

	.ack input {
		margin-top: var(--sp-1);
		accent-color: var(--danger);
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
