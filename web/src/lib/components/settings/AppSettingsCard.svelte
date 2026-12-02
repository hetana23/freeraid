<script lang="ts">
	// App data backup schedule and how many copies to keep.
	import { api, type AppSettings } from '#lib/api.ts';
	import Card from '#lib/ui/Card.svelte';
	import Button from '#lib/ui/Button.svelte';
	import ScheduleInput from './ScheduleInput.svelte';

	let { writable }: { writable: boolean } = $props();
	let st = $state<AppSettings | null>(null);
	let saved = '';
	let unavailable = $state(false);
	let error = $state('');
	let notice = $state('');
	$effect(() => {
		api.appSettings().then((s) => ((st = s), (saved = JSON.stringify(s))), () => (unavailable = true));
	});
	let dirty = $derived(!!st && JSON.stringify(st) !== saved);

	async function save() {
		if (!st) return;
		error = notice = '';
		try {
			await api.setAppSettings(st);
			saved = JSON.stringify(st);
			notice = '저장했습니다. 새 일정을 적용하려고 freeraidd 가 잠시 다시 시작합니다.';
		} catch (e) {
			error = e instanceof Error ? e.message : String(e);
		}
	}
</script>

{#if st}
	<Card title="App data backup">
		<div class="form">
			<ScheduleInput label="앱 데이터 백업 일정" bind:value={st.backup} disabled={!writable} />
			<label class="row caption">앱마다 최근 <input class="num" type="number" min="1" max="100" bind:value={st.keep} disabled={!writable} aria-label="보관 개수" />개 보관</label>
			<p class="caption muted">실행 중인 앱을 잠깐 멈추고 appdata 를 어레이의 /mnt/user/backups/appdata 로 복사합니다 (패리티로 보호됨). Docker 화면의 "지금 백업"으로 바로 실행할 수도 있습니다.</p>
			{#if error}<p class="caption error" role="alert">{error}</p>{/if}
			{#if notice}<p class="caption ok" role="status">{notice}</p>{/if}
			<div class="actions"><Button variant="primary" onclick={save} disabled={!writable || !dirty}>저장 (재시작)</Button></div>
		</div>
	</Card>
{:else if unavailable}
	<p class="muted">앱 설정은 어레이가 있을 때 바꿀 수 있습니다.</p>
{/if}

<style>
	.form {
		display: grid;
		gap: var(--sp-3);
	}

	.row {
		display: flex;
		align-items: center;
		gap: var(--sp-2);
	}

	.num {
		width: 5em;
	}

	.caption {
		font-size: var(--fs-caption);
		margin: 0;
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
