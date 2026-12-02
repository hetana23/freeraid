<script lang="ts">
	// Array behaviour: sync/scrub schedules, sync guard, spin down, advanced
	// pool options (docs/ko/design-settings.md §7). Saving restarts freeraidd.
	import { api, type StorageSettings } from '#lib/api.ts';
	import { useArray, useDisks } from '#lib/live.svelte.ts';
	import Card from '#lib/ui/Card.svelte';
	import Button from '#lib/ui/Button.svelte';
	import StatusBadge from '#lib/ui/StatusBadge.svelte';
	import ScheduleInput from './ScheduleInput.svelte';

	let { writable }: { writable: boolean } = $props();
	const disks = useDisks();
	const array = useArray();

	let st = $state<StorageSettings | null>(null);
	let saved = $state('');
	let unavailable = $state(false);
	let error = $state('');
	let notice = $state('');
	let busy = $state(false);
	let showAdvanced = $state(false);

	function load(s: StorageSettings) {
		st = s;
		saved = JSON.stringify(s);
	}
	$effect(() => {
		api.storageSettings().then(load, () => (unavailable = true));
	});
	let dirty = $derived(!!st && JSON.stringify(st) !== saved);
	let guardOn = $derived(!!st && st.maxDeleted < 1_000_000);

	const spindownChoices = [
		[0, '멈추지 않음'],
		[10, '10분 뒤'],
		[15, '15분 뒤'],
		[20, '20분 뒤'],
		[30, '30분 뒤 (권장)'],
		[60, '1시간 뒤'],
		[120, '2시간 뒤'],
		[180, '3시간 뒤'],
		[330, '5시간 30분 뒤']
	] as const;
	const policies: [string, string, string][] = [
		['mspmfs', '한 디스크에 모으기 (권장)', '같은 폴더는 같은 디스크에 두고, 다른 디스크는 쉬게 둡니다. 그 디스크가 차면 다른 디스크로 넘어갑니다.'],
		['epmfs', '폴더가 있는 디스크에만', '폴더가 있는 디스크에만 씁니다. 그 디스크가 차면 저장에 실패합니다.'],
		['mfs', '가장 빈 디스크에', '항상 가장 빈 디스크에 씁니다. 디스크가 골고루 깨어납니다.'],
		['lfs', '덜 빈 디스크부터 채우기', '가장 덜 빈 디스크부터 채웁니다.'],
		['pfrd', '빈 공간 비율로 무작위', '빈 공간이 많은 디스크일수록 자주 고릅니다.']
	];
	let hdds = $derived((disks.data ?? []).filter((d) => d.role !== 'unassigned' && d.role !== 'cache' && d.rotational));
	let noCache = $derived(!!array.data && !array.data.cache);

	async function save() {
		if (!st) return;
		error = notice = '';
		busy = true;
		try {
			load(await api.setStorageSettings(st));
			notice = '저장했습니다. 바로 적용됩니다.';
		} catch (e) {
			error = e instanceof Error ? e.message : String(e);
		} finally {
			busy = false;
		}
	}
</script>

{#if !unavailable && st}
	<div class="cards">
		<Card title="패리티 동기화">
			<div class="form">
				<ScheduleInput label="동기화 일정" bind:value={st.sync} disabled={!writable} />
				<p class="caption muted">바뀐 파일을 패리티에 반영합니다. 매일을 권장합니다 — 동기화 전에 바뀐 파일은 디스크가 고장 나면 복구되지 않습니다.</p>
				<label class="check caption">
					<input type="checkbox" checked={guardOn} disabled={!writable} onchange={(e) => st && (st.maxDeleted = e.currentTarget.checked ? 50 : 1_000_000)} />
					<span>
						한 번에
						<input class="num" type="number" min="1" max="999999" bind:value={st.maxDeleted} disabled={!writable || !guardOn} aria-label="지운 파일 한도" />
						개 넘게 지워졌으면 동기화하지 않고 알림 (실수·디스크 빠짐·랜섬웨어 보호)
					</span>
				</label>
			</div>
		</Card>

		<Card title="패리티 검사">
			<div class="form">
				<ScheduleInput label="검사 일정" bind:value={st.scrub} disabled={!writable} />
				<div class="row caption">
					<span class="keep">한 번에 <input class="num" type="number" min="1" max="100" bind:value={st.scrubPercent} disabled={!writable} aria-label="검사 비율" />%</span>
					<span class="keep"><input class="num" type="number" min="1" max="365" bind:value={st.scrubOlderThanDays} disabled={!writable} aria-label="검사 대상 일수" />일 넘게 안 본 데이터부터</span>
				</div>
				<p class="caption muted">디스크의 조용한 손상(비트 썩음)을 찾습니다. 매주 {st.scrubPercent}% 면 약 {Math.ceil(100 / Math.max(1, st.scrubPercent))}주에 한 바퀴.</p>
			</div>
		</Card>

		<Card title="디스크 대기">
			<div class="form">
				<label class="row">
					<span>사용하지 않으면</span>
					<select bind:value={st.spindownMinutes} disabled={!writable}>
						{#if !spindownChoices.some(([m]) => m === st?.spindownMinutes)}<option value={st.spindownMinutes}>{st.spindownMinutes}분 뒤</option>{/if}
						{#each spindownChoices as [m, text] (m)}<option value={m}>{text}</option>{/each}
					</select>
					<span>멈춤</span>
				</label>
				{#if hdds.length}
					<ul class="disks">
						{#each hdds as d (d.id)}
							<li><span>{d.name}</span><StatusBadge status={d.state === 'standby' ? 'unknown' : d.state === 'active' ? 'ok' : 'danger'} label={d.state === 'standby' ? '대기' : d.state === 'active' ? '동작 중' : '없음'} /></li>
						{/each}
					</ul>
				{/if}
				{#if noCache}<p class="caption warn">SSD 캐시가 없어 앱·기록이 disk1 을 자주 깨웁니다.</p>{/if}
				<p class="caption muted">HDD 만 해당합니다. 일부 USB 케이스는 이 설정을 받지 않습니다.</p>
			</div>
		</Card>

		<Card title="고급">
			{#if !showAdvanced}
				<button type="button" class="link caption" onclick={() => (showAdvanced = true)}>새 파일 위치·최소 여유 공간·새 디스크 파일 시스템·자동 시작 보기</button>
			{:else}
				<div class="form">
					<label>
						<span class="caption muted">새 파일을 어느 디스크에 둘지</span>
						<select bind:value={st.createPolicy} disabled={!writable}>
							{#if !policies.some(([p]) => p === st?.createPolicy)}<option value={st.createPolicy}>{st.createPolicy}</option>{/if}
							{#each policies as [p, text] (p)}<option value={p}>{text}</option>{/each}
						</select>
						<span class="caption muted">{policies.find(([p]) => p === st?.createPolicy)?.[2] ?? ''}</span>
					</label>
					<label>
						<span class="caption muted">디스크마다 남길 최소 여유 공간 (예: 4G, 500M)</span>
						<input bind:value={st.minFree} disabled={!writable} spellcheck="false" />
					</label>
					<label>
						<span class="caption muted">새로 포맷하는 데이터 디스크의 파일 시스템</span>
						<select bind:value={st.filesystem} disabled={!writable}>
							<option value="xfs">XFS (권장)</option>
							<option value="ext4">ext4</option>
							<option value="btrfs">Btrfs</option>
						</select>
					</label>
					<label class="check caption"><input type="checkbox" bind:checked={st.autostart} disabled={!writable} /> 켜질 때 어레이 자동 시작</label>
				</div>
			{/if}
		</Card>
	</div>
	<div class="savebar">
		{#if error}<p class="caption error" role="alert">{error}</p>{/if}
		{#if notice}<p class="caption ok" role="status">{notice}</p>{/if}
		<span class="caption muted">{dirty ? '저장하지 않은 변경이 있습니다' : ''}</span>
		<Button onclick={() => st && load(JSON.parse(saved))} disabled={!dirty || busy}>되돌리기</Button>
		<Button variant="primary" onclick={save} disabled={!writable || !dirty || busy}>저장</Button>
	</div>
{:else if unavailable}
	<p class="muted">저장소 설정은 어레이가 있을 때 바꿀 수 있습니다.</p>
{/if}

<style>
	.cards {
		display: grid;
		grid-template-columns: repeat(auto-fit, minmax(min(100%, 20rem), 1fr));
		gap: var(--sp-4);
		align-items: start;
	}

	.form {
		display: grid;
		grid-template-columns: minmax(0, 1fr);
		gap: var(--sp-3);
	}

	.form label:not(.check):not(.row) {
		display: grid;
		grid-template-columns: minmax(0, 1fr);
		gap: var(--sp-1);
	}

	.row {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: var(--sp-2);
	}

	.check {
		display: flex;
		gap: var(--sp-2);
		align-items: flex-start;
	}

	.num {
		width: 5.5em;
	}

	.keep {
		white-space: nowrap;
	}

	.disks {
		list-style: none;
		margin: 0;
		padding: 0;
		display: grid;
		gap: var(--sp-1);
	}

	.disks li {
		display: flex;
		justify-content: space-between;
		align-items: center;
	}

	.caption {
		font-size: var(--fs-caption);
		margin: 0;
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

	.link {
		background: none;
		border: 0;
		padding: 0;
		color: var(--accent-start);
		cursor: pointer;
		text-decoration: underline;
		text-align: left;
		font: inherit;
	}

	.savebar {
		position: sticky;
		bottom: 0;
		display: flex;
		flex-wrap: wrap;
		justify-content: flex-end;
		align-items: center;
		gap: var(--sp-2);
		margin-top: var(--sp-4);
		padding: var(--sp-3) 0;
		background: var(--bg);
	}

	.savebar p {
		margin-right: auto;
	}
</style>
