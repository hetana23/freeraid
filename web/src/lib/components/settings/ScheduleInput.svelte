<script lang="ts">
	// Easy schedule picker (매일/매주/매월/끄기 + 시각) bound to a cron string.
	import { parseCron, toCron, weekdays, type EasySchedule, type ScheduleMode } from '#lib/schedule.ts';

	let { value = $bindable(), disabled = false, label }: { value: string; disabled?: boolean; label: string } = $props();

	let s = $state<EasySchedule>(parseCron(value));
	// Follow outside changes (loaded settings), not our own.
	let last = value;
	$effect(() => {
		if (value !== last) {
			s = parseCron(value);
			last = value;
		}
	});
	function update(patch: Partial<EasySchedule>) {
		s = { ...s, ...patch };
		last = value = toCron(s);
	}
	// 24-hour selects instead of <input type="time">, whose AM/PM display
	// follows the browser's language, not the page's.
	const pad = (n: number) => String(n).padStart(2, '0');
	const hours = Array.from({ length: 24 }, (_, i) => pad(i));
	let hour = $derived(s.time.split(':')[0] ?? '03');
	let minute = $derived(s.time.split(':')[1] ?? '00');
	let minutes = $derived.by(() => {
		const list = Array.from({ length: 12 }, (_, i) => pad(i * 5));
		return list.includes(minute) ? list : [...list, minute].sort();
	});
	const modes: [ScheduleMode, string][] = [
		['daily', '매일'],
		['weekly', '매주'],
		['monthly', '매월'],
		['off', '끄기']
	];
</script>

<div class="sched" role="group" aria-label={label}>
	<div class="seg">
		{#each modes as [m, text] (m)}
			<button type="button" class:on={s.mode === m} aria-pressed={s.mode === m} {disabled} onclick={() => update({ mode: m })}>{text}</button>
		{/each}
	</div>
	{#if s.mode === 'custom'}
		<span class="caption muted">사용자 지정: <code>{s.custom}</code> (설정 파일에서 쓴 값 — 위에서 고르면 바뀝니다)</span>
	{:else if s.mode !== 'off'}
		<div class="when">
			{#if s.mode === 'weekly'}
				<select aria-label="요일" value={s.weekday} {disabled} onchange={(e) => update({ weekday: +e.currentTarget.value })}>
					{#each weekdays as w, i (i)}<option value={i}>{w}</option>{/each}
				</select>
			{:else if s.mode === 'monthly'}
				<select aria-label="날짜" value={s.day} {disabled} onchange={(e) => update({ day: +e.currentTarget.value })}>
					{#each Array.from({ length: 28 }, (_, i) => i + 1) as d (d)}<option value={d}>{d}일</option>{/each}
				</select>
			{/if}
			<select aria-label="시" value={hour} {disabled} onchange={(e) => update({ time: `${e.currentTarget.value}:${minute}` })}>
				{#each hours as h (h)}<option value={h}>{h}시</option>{/each}
			</select>
			<select aria-label="분" value={minute} {disabled} onchange={(e) => update({ time: `${hour}:${e.currentTarget.value}` })}>
				{#each minutes as m (m)}<option value={m}>{m}분</option>{/each}
			</select>
		</div>
	{/if}
</div>

<style>
	.sched {
		display: grid;
		gap: var(--sp-2);
	}

	.seg {
		display: inline-flex;
		justify-self: start;
		border: 1px solid var(--border);
		border-radius: var(--r-control);
		overflow: hidden;
	}

	.seg button {
		background: none;
		border: 0;
		border-right: 1px solid var(--border);
		padding: var(--sp-1) var(--sp-3);
		color: var(--text-muted);
		cursor: pointer;
		font: inherit;
	}

	.seg button:last-child {
		border-right: 0;
	}

	.seg button.on {
		background: var(--surface-2);
		color: var(--text);
		box-shadow: inset 0 -2px 0 var(--accent-start);
	}

	.when {
		display: flex;
		gap: var(--sp-2);
		align-items: center;
	}

	select {
		height: var(--control-h);
		padding: 0 var(--sp-2);
		border: 1px solid var(--border);
		border-radius: var(--r-control);
		background: var(--bg);
		color: var(--text);
		font: inherit;
	}

	.caption {
		font-size: var(--fs-caption);
	}
</style>
