<script lang="ts">
	// Off at night, on in the morning.
	import { api, type PowerSchedule } from '#lib/api.ts';
	import Card from '#lib/ui/Card.svelte';
	import Button from '#lib/ui/Button.svelte';

	let { writable }: { writable: boolean } = $props();
	let p = $state<PowerSchedule | null>(null);
	let enabled = $state(false);
	let off = $state('00:30');
	let on = $state('07:00');
	let error = $state('');
	let notice = $state('');
	function show(s: PowerSchedule) {
		p = s;
		enabled = !!s.off;
		if (s.off) [off, on] = [s.off, s.on];
	}
	$effect(() => {
		api.powerSchedule().then(show, () => {}); // not on this system: no card
	});
	let changed = $derived(!!p && (enabled !== !!p.off || (enabled && (off !== p.off || on !== p.on))));
	async function save() {
		error = notice = '';
		try {
			show(await api.setPowerSchedule(enabled ? off : '', enabled ? on : ''));
			notice = '저장했습니다.';
		} catch (e) {
			error = e instanceof Error ? e.message : String(e);
		}
	}
	const pad = (n: number) => String(n).padStart(2, '0');
	const hours = Array.from({ length: 24 }, (_, i) => pad(i));
	const mins = Array.from({ length: 12 }, (_, i) => pad(i * 5));
</script>

{#snippet clock(label: string, value: string, set: (v: string) => void)}
	<div class="row">
		<span class="muted">{label}</span>
		<select aria-label={`${label} 시`} value={value.slice(0, 2)} disabled={!writable} onchange={(e) => set(e.currentTarget.value + value.slice(2))}>
			{#each hours as h (h)}<option value={h}>{h}시</option>{/each}
		</select>
		<select aria-label={`${label} 분`} value={value.slice(3)} disabled={!writable} onchange={(e) => set(value.slice(0, 3) + e.currentTarget.value)}>
			{#each mins.includes(value.slice(3)) ? mins : [...mins, value.slice(3)] as m (m)}<option value={m}>{m}분</option>{/each}
		</select>
	</div>
{/snippet}

{#if p}
	<Card title="예약 전원">
		<div class="form">
			{#if !p.supported}
				<p class="muted">이 PC 는 정해진 시각에 켜는 기능이 없습니다.</p>
			{:else}
				<label class="check"><input type="checkbox" bind:checked={enabled} disabled={!writable} /> 매일 정해진 시각에 끄고 켜기</label>
				{#if enabled}
					{@render clock('끄기', off, (v) => (off = v))}
					{@render clock('켜기', on, (v) => (on = v))}
					<p class="muted">동기화 같은 작업이 돌고 있으면 끝난 뒤에 끕니다. 공유 폴더나 앱을 쓰는 중이어도 꺼집니다. 화면에서 직접 종료해도 켜는 시각에 다시 켜집니다. 처음 한 번은 아침에 켜지는지 확인하세요 — BIOS 에서 "RTC 알람"을 켜야 하는 PC 가 있습니다.</p>
				{/if}
				{#if p.missed?.length}<p class="warn">꺼져 있는 시간이라 실행되지 않는 작업: {p.missed.join(', ')}</p>{/if}
				<div class="row end"><Button variant="primary" disabled={!writable || !changed} onclick={save}>저장</Button></div>
			{/if}
			{#if error}<p class="error" role="alert">{error}</p>{/if}
			{#if notice}<p class="ok" role="status">{notice}</p>{/if}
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

	.row {
		display: flex;
		flex-wrap: wrap;
		gap: var(--sp-2);
		align-items: center;
	}

	.row.end {
		justify-content: flex-end;
	}

	.check {
		display: flex;
		gap: var(--sp-2);
		align-items: flex-start;
	}

	.warn {
		color: var(--warn);
	}

	.error {
		color: var(--danger);
	}

	.ok {
		color: var(--ok);
	}
</style>
