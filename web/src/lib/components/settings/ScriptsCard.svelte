<script lang="ts">
	// The user's own scripts (Unraid's User Scripts): run by hand, on a
	// schedule, or when the array starts or stops — internal/scripts.
	import { api, type UserScript } from '#lib/api.ts';
	import { ago } from '#lib/format.ts';
	import Card from '#lib/ui/Card.svelte';
	import Button from '#lib/ui/Button.svelte';
	import Dialog from '#lib/ui/Dialog.svelte';
	import ScheduleInput from '#lib/components/settings/ScheduleInput.svelte';
	import Play from '@lucide/svelte/icons/play';
	import Square from '@lucide/svelte/icons/square';
	import FileText from '@lucide/svelte/icons/file-text';
	import Pencil from '@lucide/svelte/icons/pencil';
	import Trash from '@lucide/svelte/icons/trash-2';
	import Plus from '@lucide/svelte/icons/plus';

	let { writable }: { writable: boolean } = $props();
	let list = $state<UserScript[] | null>(null);
	let error = $state('');
	let notice = $state('');
	const load = () => api.scripts().then((l) => (list = l), (e) => (error = e instanceof Error ? e.message : String(e)));
	$effect(() => {
		load();
		const t = setInterval(() => list?.some((s) => s.running) && load(), 3000);
		return () => clearInterval(t);
	});
	async function act(fn: () => Promise<unknown>, done = '') {
		error = notice = '';
		try {
			await fn();
			notice = done;
			await load();
			return true;
		} catch (e) {
			error = e instanceof Error ? e.message : String(e);
			return false;
		}
	}

	type When = 'off' | 'schedule' | 'cron' | 'array-start' | 'array-stop';
	const whenOf = (s: string): When => (s === 'off' || s === 'array-start' || s === 'array-stop' ? s : /^\d+ \d+ (\*|\d+) \* (\*|[\d,]+)$/.test(s) ? 'schedule' : 'cron');
	const whenLabel = (s: string) =>
		s === 'off' ? '직접 실행만' : s === 'array-start' ? '어레이 시작 후' : s === 'array-stop' ? '어레이 정지 전' : `일정 (${s})`;

	// Editing: old is the name being edited ('' for a new one).
	let editing = $state<{ old: string; name: string; description: string; when: When; cron: string; script: string } | null>(null);
	function add() {
		editing = { old: '', name: '', description: '', when: 'off', cron: '0 3 * * *', script: '#!/bin/bash\n# 예: 공유 폴더의 30일 지난 임시 파일 지우기\n# find /mnt/user/downloads/tmp -type f -mtime +30 -delete\n' };
	}
	async function edit(name: string) {
		const s = await api.script(name);
		const w = whenOf(s.schedule);
		editing = { old: name, name, description: s.description, when: w, cron: w === 'schedule' || w === 'cron' ? s.schedule : '0 3 * * *', script: s.script ?? '' };
	}
	async function save() {
		const e = editing!;
		const schedule = e.when === 'schedule' || e.when === 'cron' ? e.cron.trim() : e.when;
		if (await act(() => api.saveScript(e.old, { name: e.name.trim(), description: e.description, schedule, script: e.script }), `스크립트 ${e.name.trim()} 을(를) 저장했습니다`)) editing = null;
	}
	async function remove(s: UserScript) {
		if (!confirm(`스크립트 "${s.name}" 을(를) 지울까요? 되돌릴 수 없습니다.`)) return;
		await act(() => api.deleteScript(s.name), `스크립트 ${s.name} 을(를) 지웠습니다`);
	}

	let log = $state<{ name: string; text: string } | null>(null);
	async function showLog(name: string) {
		log = { name, text: (await api.scriptLog(name)).log || '(출력 없음)' };
	}
	$effect(() => {
		if (!log) return;
		const name = log.name;
		const t = setInterval(() => {
			if (list?.find((s) => s.name === name)?.running) showLog(name);
		}, 2000);
		return () => clearInterval(t);
	});
	const result = (s: UserScript) =>
		s.running ? '실행 중' : s.lastExit === undefined ? '' : s.lastExit === 0 ? '성공' : s.lastExit === -1 ? '중지됨' : `실패 (코드 ${s.lastExit})`;
</script>

<Card title="스크립트">
	<div class="body">
		<p class="caption muted">내가 만든 셸 스크립트를 관리자(root) 권한으로 실행합니다. 설정 USB 의 <span class="mono">config/scripts</span> 에 저장되고, 출력은 마지막 실행 것만 메모리에 남습니다.</p>
		{#if list && list.length}
			<table>
				<thead><tr><th>이름</th><th>언제</th><th>마지막 실행</th><th></th></tr></thead>
				<tbody>
					{#each list as s (s.name)}
						<tr>
							<td><strong>{s.name}</strong>{#if s.description}<div class="caption muted">{s.description}</div>{/if}</td>
							<td class="caption">{whenLabel(s.schedule)}</td>
							<td class="caption">
								{#if s.lastStart}<span class={s.running ? 'warn' : s.lastExit === 0 ? 'ok' : 'err'}>{result(s)}</span> <span class="muted">{ago(s.lastStart)} · {s.lastBy}</span>{:else}<span class="muted">—</span>{/if}
							</td>
							<td class="acts">
								{#if s.running}
									<Button disabled={!writable} onclick={() => act(() => api.stopScript(s.name), `${s.name} 을(를) 멈췄습니다`)}><Square size={14} /> 중지</Button>
								{:else}
									<Button disabled={!writable} onclick={() => act(() => api.runScript(s.name), `${s.name} 을(를) 시작했습니다`).then((ok) => { if (ok) showLog(s.name); })}><Play size={14} /> 실행</Button>
								{/if}
								<Button onclick={() => showLog(s.name)} title="마지막 실행의 출력"><FileText size={14} /></Button>
								<Button disabled={!writable} onclick={() => edit(s.name)} title="편집"><Pencil size={14} /></Button>
								<Button variant="danger" disabled={!writable || s.running} onclick={() => remove(s)} title="지우기"><Trash size={14} /></Button>
							</td>
						</tr>
					{/each}
				</tbody>
			</table>
		{:else if list}
			<p class="muted">아직 스크립트가 없습니다.</p>
		{/if}
		<div><Button disabled={!writable} onclick={add}><Plus size={14} /> 새 스크립트</Button></div>
		{#if error}<p class="err" role="alert">{error}</p>{:else if notice}<p class="ok" role="status">{notice}</p>{/if}
	</div>
</Card>

{#if editing}
	<Dialog title={editing.old ? `스크립트 ${editing.old} 편집` : '새 스크립트'} wide onclose={() => (editing = null)}>
		<div class="form">
			<label><span class="caption muted">이름 (영문 소문자·숫자·-·_)</span><input bind:value={editing.name} maxlength="63" spellcheck="false" placeholder="clean-downloads" /></label>
			<label><span class="caption muted">설명 (선택)</span><input bind:value={editing.description} maxlength="200" /></label>
			<label><span class="caption muted">언제</span>
				<select bind:value={editing.when}>
					<option value="off">직접 실행만</option>
					<option value="schedule">일정</option>
					<option value="cron">일정 (cron 직접 입력)</option>
					<option value="array-start">어레이 시작 후 (앱이 켜질 때)</option>
					<option value="array-stop">어레이 정지 전 (끝날 때까지 최대 5분 기다림)</option>
				</select>
			</label>
			{#if editing.when === 'schedule'}
				<ScheduleInput label="스크립트 일정" bind:value={editing.cron} />
			{:else if editing.when === 'cron'}
				<label><span class="caption muted">cron (분 시 일 월 요일)</span><input class="mono" bind:value={editing.cron} placeholder="*/15 * * * *" spellcheck="false" /></label>
			{/if}
			<label><span class="caption muted">스크립트 (bash)</span><textarea class="mono" rows="16" bind:value={editing.script} spellcheck="false"></textarea></label>
			{#if error}<p class="err" role="alert">{error}</p>{/if}
		</div>
		{#snippet actions()}
			<Button onclick={() => (editing = null)}>취소</Button>
			<Button variant="primary" disabled={!editing?.name.trim() || !editing?.script.trim()} onclick={save}>저장</Button>
		{/snippet}
	</Dialog>
{/if}

{#if log}
	<Dialog title={`${log.name} 출력`} wide onclose={() => (log = null)}>
		<pre>{log.text}</pre>
		{#snippet actions()}
			<Button onclick={() => showLog(log!.name)}>새로 고침</Button>
			<Button onclick={() => (log = null)}>닫기</Button>
		{/snippet}
	</Dialog>
{/if}

<style>
	.body {
		display: grid;
		gap: var(--sp-3);
	}

	table {
		width: 100%;
		border-collapse: collapse;
	}

	th {
		text-align: left;
		font-size: var(--fs-caption);
		color: var(--text-muted);
		font-weight: var(--fw-semibold);
		padding: var(--sp-1) var(--sp-2);
	}

	td {
		padding: var(--sp-2);
		border-top: 1px solid var(--border);
		vertical-align: top;
	}

	.acts {
		display: flex;
		gap: var(--sp-1);
		justify-content: flex-end;
		flex-wrap: wrap;
	}

	.form {
		display: grid;
		gap: var(--sp-3);
	}

	.form label {
		display: grid;
		gap: var(--sp-1);
	}

	textarea {
		width: 100%;
		font-size: var(--fs-caption);
		tab-size: 4;
	}

	pre {
		max-height: 60vh;
		overflow: auto;
		white-space: pre-wrap;
		word-break: break-all;
		font-size: var(--fs-caption);
	}

	.ok {
		color: var(--ok);
	}

	.warn {
		color: var(--warn);
	}

	.err {
		color: var(--danger);
	}
</style>
