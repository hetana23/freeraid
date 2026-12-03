<script lang="ts">
	// UPS on USB: found by itself; the only choice is how long to stay on.
	import { api, type UPSStatus } from '#lib/api.ts';
	import Card from '#lib/ui/Card.svelte';
	import StatusBadge from '#lib/ui/StatusBadge.svelte';

	let { writable }: { writable: boolean } = $props();
	let u = $state<UPSStatus | null>(null);
	let error = $state('');
	$effect(() => {
		const load = () => api.ups().then((s) => (u = s), () => {}); // not on this system: no card
		load();
		const t = setInterval(load, 10000);
		return () => clearInterval(t);
	});
	async function save(minutes: number) {
		error = '';
		try {
			u = await api.setUPS(minutes);
		} catch (e) {
			error = e instanceof Error ? e.message : String(e);
		}
	}
	const options = [1, 2, 5, 10, 20, 30];
	let facts = $derived(
		u
			? [u.charge >= 0 ? `배터리 ${u.charge}%` : '', u.runtimeSec > 0 ? `약 ${Math.max(1, Math.round(u.runtimeSec / 60))}분 사용 가능` : '', u.load >= 0 ? `부하 ${u.load}%` : ''].filter(Boolean).join(' · ')
			: ''
	);
</script>

{#if u}
	<Card title="UPS (무정전 전원 장치)">
		<div class="form">
			{#if u.present}
				<div class="row">
					<StatusBadge status={u.problem ? 'danger' : u.onBattery ? 'warn' : 'ok'} label={u.problem ? '응답 없음' : u.onBattery ? '정전 — 배터리로 동작 중' : '정상'} />
					<span class="muted">{u.name}</span>
				</div>
				{#if facts && !u.problem}<p>{facts}</p>{/if}
				{#if u.problem}<p class="error">{u.problem}</p>{/if}
			{:else}
				<p class="muted">연결된 UPS 가 없습니다. UPS 의 USB 케이블을 이 서버에 꽂으면 자동으로 인식합니다.</p>
			{/if}
			<label>
				<span class="muted">정전이 되면</span>
				<select value={u.minutes} disabled={!writable} onchange={(e) => save(Number(e.currentTarget.value))}>
					{#each options.includes(u.minutes) || u.minutes < 0 ? options : [...options, u.minutes] as m (m)}<option value={m}>{m}분 뒤 안전하게 종료</option>{/each}
					<option value={-1}>배터리가 부족해지면 종료</option>
				</select>
			</label>
			<p class="muted">배터리가 먼저 부족해지면 바로 종료합니다. 전기가 돌아왔을 때 저절로 켜지게 하려면 BIOS 에서 "AC 전원 복구 시 켜기"를 켜세요. UPS 가 꺼지기 전에 전기가 돌아오면 직접 켜야 합니다.</p>
			{#if error}<p class="error" role="alert">{error}</p>{/if}
		</div>
	</Card>
{/if}

<style>
	.form {
		display: grid;
		gap: var(--sp-2);
		min-width: 0;
		font-size: var(--fs-caption);
	}

	.form p {
		margin: 0;
	}

	.form label {
		display: grid;
		gap: var(--sp-1);
	}

	select {
		width: 100%;
		min-width: 0;
	}

	.row {
		display: flex;
		flex-wrap: wrap;
		gap: var(--sp-2);
		align-items: center;
	}

	.error {
		color: var(--danger);
	}
</style>
