<script lang="ts">
	// OS updates: the running slot, the spare one, check / prepare / reboot,
	// and going back to the previous version (docs/ko/design-os-image.md §6).
	import { api, type UpdateStatus } from '#lib/api.ts';
	import { bytes } from '#lib/format.ts';
	import { useJobs } from '#lib/live.svelte.ts';
	import Card from '#lib/ui/Card.svelte';
	import Button from '#lib/ui/Button.svelte';
	import PowerDialog from '#lib/components/PowerDialog.svelte';
	import StatusBadge from '#lib/ui/StatusBadge.svelte';

	const jobs = useJobs();
	let st = $state<UpdateStatus | null>(null);
	let unavailable = $state(false);
	let error = $state('');
	let notice = $state('');
	let busy = $state(false);

	async function load() {
		try {
			st = await api.updateStatus();
		} catch {
			unavailable = true;
		}
	}
	$effect(() => {
		load();
	});
	// Reload when the "update" job finishes.
	let wasRunning = false;
	$effect(() => {
		const running = (jobs.data ?? []).some((j) => j.kind === 'update' && j.state === 'running');
		if (wasRunning && !running) load();
		wasRunning = running;
	});
	let staging = $derived((jobs.data ?? []).some((j) => j.kind === 'update' && j.state === 'running'));

	async function act(fn: () => Promise<unknown>, done: string) {
		error = notice = '';
		busy = true;
		try {
			const r = await fn();
			if (r && typeof r === 'object' && 'running' in r) st = r as UpdateStatus;
			else await load();
			notice = done;
		} catch (e) {
			error = e instanceof Error ? e.message : String(e);
		} finally {
			busy = false;
		}
	}
	let rebooting = $state(false);
	const reboot = () => (rebooting = true);
	async function rollback() {
		if (!confirm(`이전 버전 ${st?.other?.version} 으로 되돌릴까요? 다시 시작해야 적용됩니다.`)) return;
		await act(() => api.rollbackUpdate(), '다시 시작하면 이전 버전으로 부팅합니다.');
	}
	const stateLabel = { good: '확정', trying: '시험 부팅', bad: '실패 — 켜지지 않아 자동으로 돌아옴', rolledback: '되돌림', none: '부팅 항목 없음' } as const;
</script>

{#if rebooting}<PowerDialog what="reboot" onclose={() => (rebooting = false)} />{/if}

{#if !unavailable && st}
	<Card title="OS 업데이트">
		<div class="body caption">
			<div class="row">
				<span>지금 버전: <strong>{st.running.version || '알 수 없음'}</strong> (슬롯 {st.running.slot.toUpperCase()})</span>
				{#if st.running.state === 'trying'}<StatusBadge status="warn" label="확인 중" />{:else}<StatusBadge status="ok" label="정상" />{/if}
			</div>
			{#if st.other}
				<div class="row muted">
					<span>다른 슬롯: {st.other.version} ({st.other.slot.toUpperCase()}, {stateLabel[st.other.state]}{st.other.state === 'trying' ? `, ${st.other.triesLeft}번 남음` : ''})</span>
				</div>
			{/if}

			{#if st.bootTotal}
				<div class="row muted"><span>부팅 USB: 여유 {bytes(st.bootFree ?? 0)} / {bytes(st.bootTotal)}</span></div>
			{/if}
			{#if st.spaceWarning}<p class="err">{st.spaceWarning}</p>{/if}
			{#if st.disabled}
				<p class="muted">업데이트를 쓸 수 없습니다: {st.disabled}</p>
			{:else}
				{#if st.available}
					<p>
						<strong>새 버전 {st.available.version}</strong>
						{#if st.available.security}<StatusBadge status="warn" label="보안 업데이트" />{/if}
						{#if st.available.notes}<br /><span class="muted">{st.available.notes}</span>{/if}
					</p>
				{:else if st.checkedAt}
					<p class="muted">최신 버전입니다 (확인: {new Date(st.checkedAt).toLocaleString('ko-KR')})</p>
				{/if}
				{#if st.checkError}<p class="err">{st.checkError}</p>{/if}
				<p class="muted">업데이트는 쓰지 않는 슬롯에 받아 두고, 다시 시작할 때 적용됩니다. 새 버전이 세 번 연속 제대로 켜지지 않으면 자동으로 이전 버전으로 돌아갑니다.</p>
				<div class="actions">
					<Button disabled={busy || staging} onclick={() => act(() => api.checkUpdate(), '')}>업데이트 확인</Button>
					{#if st.available && !st.staged}
						<Button variant="primary" disabled={busy || staging} onclick={() => act(() => api.stageUpdate(), '받는 중입니다 — 하단 상태 바에 진행 상황이 보입니다.')}>{staging ? '받는 중…' : '받아 두기'}</Button>
					{/if}
					{#if st.staged}
						<Button onclick={() => act(() => api.unstageUpdate(), '받아 둔 업데이트를 적용하지 않습니다.')}>적용 취소</Button>
						<Button variant="primary" onclick={reboot}>지금 다시 시작해 적용</Button>
					{/if}
				</div>
			{/if}
			{#if st.other && st.other.state !== 'none' && !st.staged && st.other.serial < st.running.serial}
				<div class="actions start">
					<Button onclick={rollback}>이전 버전({st.other.version})으로 되돌리기…</Button>
					<Button onclick={reboot}>다시 시작…</Button>
				</div>
			{/if}
			{#if error}<p class="err" role="alert">{error}</p>{/if}
			{#if notice}<p class="ok" role="status">{notice}</p>{/if}
		</div>
	</Card>
{/if}

<style>
	.body {
		display: grid;
		gap: var(--sp-2);
	}

	.row {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: var(--sp-2);
	}

	.actions {
		display: flex;
		flex-wrap: wrap;
		justify-content: flex-end;
		gap: var(--sp-2);
	}

	.actions.start {
		justify-content: flex-start;
	}

	.caption {
		font-size: var(--fs-caption);
	}

	.err {
		color: var(--danger);
	}

	.ok {
		color: var(--ok);
	}
</style>
