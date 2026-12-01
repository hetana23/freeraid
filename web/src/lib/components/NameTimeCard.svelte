<script lang="ts">
	// Host name, time zone, NTP servers.
	import { api, type SystemSettingsStatus } from '#lib/api.ts';
	import Card from '#lib/ui/Card.svelte';
	import Button from '#lib/ui/Button.svelte';
	import StatusBadge from '#lib/ui/StatusBadge.svelte';

	let st = $state<SystemSettingsStatus | null>(null);
	let unavailable = $state(false);
	let hostname = $state('');
	let timezone = $state('');
	let ntp = $state('');
	let error = $state('');
	let notice = $state('');

	const zones: string[] = (() => {
		try {
			return (Intl as unknown as { supportedValuesOf(k: string): string[] }).supportedValuesOf('timeZone');
		} catch {
			return [];
		}
	})();
	const browserZone = Intl.DateTimeFormat().resolvedOptions().timeZone;

	function load(s: SystemSettingsStatus) {
		st = s;
		hostname = s.hostname;
		timezone = s.timezone;
		ntp = s.ntpServers.join(' ');
	}
	$effect(() => {
		api.systemSettings().then(load, () => (unavailable = true));
	});

	async function save(e: SubmitEvent) {
		e.preventDefault();
		error = notice = '';
		const zoneChanged = timezone !== st?.timezone;
		try {
			load(await api.setSystemSettings({ hostname, timezone, ntpServers: ntp.split(/[\s,]+/).filter(Boolean) }));
			notice = zoneChanged ? '저장했습니다. 예약 작업에 새 시간대를 적용하려고 잠시 다시 시작합니다.' : '저장했습니다.';
		} catch (err) {
			error = err instanceof Error ? err.message : String(err);
		}
	}

	let nasTime = $derived(st ? new Date(st.now).toLocaleString('ko-KR', { timeZone: st.timezone }) : '');
</script>

{#if !unavailable}
	<Card title="Name & time">
		<form class="form" onsubmit={save}>
			<label>
				<span class="caption muted">NAS 이름 (네트워크·탐색기에 보이는 이름)</span>
				<input bind:value={hostname} maxlength="63" autocapitalize="none" spellcheck="false" />
			</label>
			<label>
				<span class="caption muted">시간대 (예약 동기화·검사가 이 시간을 따릅니다)</span>
				<select bind:value={timezone}>
					{#if timezone && !zones.includes(timezone)}<option value={timezone}>{timezone}</option>{/if}
					{#each zones as z (z)}<option value={z}>{z}</option>{/each}
				</select>
			</label>
			{#if browserZone && timezone !== browserZone}
				<button type="button" class="link caption" onclick={() => (timezone = browserZone)}>이 PC 의 시간대로 ({browserZone})</button>
			{/if}
			<label>
				<span class="caption muted">NTP 서버 (비우면 기본 서버, 여러 개는 공백으로)</span>
				<input bind:value={ntp} placeholder="기본 (Debian pool)" spellcheck="false" />
			</label>
			{#if st}
				<div class="row caption">
					<span>NAS 시각: {nasTime}</span>
					{#if st.ntpSynced}<StatusBadge status="ok" label="시간 동기화됨" />{:else}<StatusBadge status="warn" label="동기화 안 됨" />{/if}
				</div>
			{/if}
			{#if error}<p class="caption error" role="alert">{error}</p>{/if}
			{#if notice}<p class="caption ok" role="status">{notice}</p>{/if}
			<div class="actions"><Button type="submit">저장</Button></div>
		</form>
	</Card>
{/if}

<style>
	.form {
		display: grid;
		gap: var(--sp-2);
	}

	label {
		display: grid;
		gap: var(--sp-1);
	}

	input,
	select {
		height: var(--control-h);
		padding: 0 var(--sp-2);
		border: 1px solid var(--border);
		border-radius: var(--r-control);
		background: var(--surface-2);
		color: var(--text);
		font: inherit;
	}

	.row {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: var(--sp-2);
	}

	.link {
		justify-self: start;
		background: none;
		border: none;
		padding: 0;
		color: inherit;
		text-decoration: underline;
		cursor: pointer;
	}

	.caption {
		font-size: var(--fs-caption);
	}

	.error {
		color: var(--danger);
	}

	.ok {
		color: var(--ok);
	}

	.actions {
		display: flex;
		justify-content: flex-end;
	}
</style>
