<script lang="ts">
	// Docker settings. Every change is saved at once.
	import { api, type AppSettings, type DockerSpace } from '#lib/api.ts';
	import { useSystem } from '#lib/live.svelte.ts';
	import { bytes } from '#lib/format.ts';
	import Button from '#lib/ui/Button.svelte';
	import Card from '#lib/ui/Card.svelte';
	import Dialog from '#lib/ui/Dialog.svelte';
	import Switch from '#lib/ui/Switch.svelte';
	import DockerNav from '#lib/components/docker/DockerNav.svelte';
	import GitHubLoginCard from '#lib/components/docker/GitHubLoginCard.svelte';
	import ScheduleInput from '#lib/components/settings/ScheduleInput.svelte';

	const system = useSystem();
	let can = $derived(!!system.data?.writable);
	let st = $state<AppSettings | null>(null);
	let saved = $state('');
	let missing = $state(false);
	let space = $state<DockerSpace | null>(null);
	let error = $state('');
	let notice = $state('');
	const measure = () => api.dockerSpace().then((s) => (space = s), () => {});
	$effect(() => {
		api.appSettings().then((s) => ((saved = JSON.stringify(s)), (st = s)), () => (missing = true));
		measure();
	});

	// Saved half a second after the last change. Switching Docker off asks.
	let ask = $state(false);
	$effect(() => {
		const now = JSON.stringify(st);
		if (!st || !saved || now === saved) return;
		if (!st.enabled && JSON.parse(saved).enabled) {
			ask = true;
			return;
		}
		const t = setTimeout(() => save(now), 500);
		return () => clearTimeout(t);
	});
	async function save(now: string) {
		error = notice = '';
		try {
			await api.setAppSettings(JSON.parse(now));
			notice = '저장했습니다';
		} catch (e) {
			error = e instanceof Error ? e.message : String(e);
			st = JSON.parse(saved);
			return;
		}
		saved = now;
	}
	async function turnOff() {
		ask = false;
		await save(JSON.stringify(st));
	}
	function keepOn() {
		ask = false;
		if (st && JSON.parse(saved).enabled) st.enabled = true;
	}

	let cleaning = $state(false);
	async function clean() {
		cleaning = true;
		error = notice = '';
		try {
			await api.pruneImages();
			notice = '안 쓰는 이미지를 정리했습니다';
			await measure();
		} catch (e) {
			error = e instanceof Error ? e.message : String(e);
		}
		cleaning = false;
	}
	let total = $derived(space ? Math.max(space.images + space.appData + space.logs, 1) : 1);
	let place = $derived(space?.where.startsWith('/mnt/cache') ? 'SSD 캐시' : '데이터 디스크');
</script>

<h1 class="visually-hidden">Docker 설정</h1>
<DockerNav>
	{#if error}<span class="error" role="alert">{error}</span>{:else if notice}<span class="ok" role="status">{notice}</span>{/if}
</DockerNav>

{#if missing}
	<p class="muted">Docker 설정은 어레이를 만든 뒤에 바꿀 수 있습니다. 먼저 <a class="link" href="/storage">디스크 화면</a>에서 어레이를 만드세요.</p>
{:else if st}
	<div class="cols">
		<div>
			<Card title="기본">
				<div class="rows">
					<div><div class="pair"><span>Docker 사용<small>끄면 모든 앱이 멈춥니다. 앱과 설정은 남습니다.</small></span><Switch label="Docker 사용" checked={st.enabled} disabled={!can} onclick={() => (st!.enabled = !st!.enabled)} /></div></div>
					<div>
						<div class="pair"><span>새 앱이 NAS 네트워크 쓰기<small>보통 꺼 둡니다. 앱을 설치할 때 따로 바꿀 수 있습니다.</small></span><Switch label="새 앱이 NAS 네트워크 쓰기" checked={st.hostNetwork} disabled={!can} onclick={() => (st!.hostNetwork = !st!.hostNetwork)} /></div>
					</div>
					<div class="pair"><span>앱 폴더 위치</span><span>{space ? place : '—'}</span></div>
				</div>
			</Card>
			<Card title="업데이트">
				<div class="rows">
					<div><span>새 버전 확인</span><ScheduleInput label="새 버전 확인 일정" bind:value={st.updateCheck} disabled={!can} /></div>
					<div><div class="pair"><span>자동으로 업데이트<small>확인할 때 새 버전이 있으면 바로 적용합니다. 시작되지 않으면 이전 버전으로 되돌립니다.</small></span><Switch label="자동으로 업데이트" checked={st.autoUpdate} disabled={!can} onclick={() => (st!.autoUpdate = !st!.autoUpdate)} /></div></div>
				</div>
			</Card>
			<GitHubLoginCard writable={can} />
		</div>
		<div>
			<Card title="저장 공간">
				{#if space}
					<div class="bar" aria-hidden="true">
						<i style:width="{(space.images / total) * 100}%"></i><i style:width="{(space.appData / total) * 100}%"></i><i style:width="{(space.logs / total) * 100}%"></i>
					</div>
					<div class="rows tight">
						<div class="pair"><span><i class="key"></i>앱 이미지</span><span>{bytes(space.images)}</span></div>
						<div class="pair"><span><i class="key two"></i>앱 폴더</span><span>{bytes(space.appData)}</span></div>
						<div class="pair"><span><i class="key three"></i>로그</span><span>{bytes(space.logs)}</span></div>
						<div class="pair"><span>안 쓰는 이미지</span><span class="act">{bytes(space.unused)} <Button disabled={!can || cleaning || !space.unused} onclick={clean}>{cleaning ? '정리 중…' : '정리'}</Button></span></div>
					</div>
				{:else}<p class="muted">재는 중…</p>{/if}
			</Card>
			<Card title="백업">
				<div class="rows">
					<div><span>자동 백업</span><ScheduleInput label="자동 백업 일정" bind:value={st.backup} disabled={!can} /><p>앱을 잠깐 멈추고 앱 폴더를 디스크로 복사합니다.</p></div>
					<div class="pair">
						<label for="keep">보관 개수</label>
						<select id="keep" bind:value={st.keep} disabled={!can}>
							{#each [...new Set([1, 2, 3, 4, 7, 14, 30, st.keep])].sort((a, b) => a - b) as n (n)}<option value={n}>{n}개</option>{/each}
						</select>
					</div>
				</div>
			</Card>
		</div>
	</div>
{/if}

{#if ask}
	<Dialog title="Docker 끄기" onclose={keepOn}>
		<p>실행 중인 앱이 모두 멈춥니다. 앱과 설정은 남아 있고, 다시 켜면 앱도 다시 시작합니다.</p>
		{#snippet actions()}
			<Button onclick={keepOn}>취소</Button>
			<Button variant="danger" onclick={turnOff}>끄기</Button>
		{/snippet}
	</Dialog>
{/if}

<style>
	.cols {
		display: grid;
		grid-template-columns: repeat(auto-fit, minmax(min(100%, 26rem), 1fr));
		align-items: start;
		gap: var(--sp-4);
	}

	.cols > div {
		display: grid;
		gap: var(--sp-4);
		min-width: 0;
	}

	.rows {
		display: grid;
	}

	.rows > div:not(.pair) {
		display: grid;
	}

	.rows > div {
		gap: var(--sp-2);
		padding: var(--sp-3) 0;
		border-top: 1px solid var(--border);
	}

	.rows > div:first-child {
		border-top: 0;
		padding-top: 0;
	}

	.rows > div:last-child {
		padding-bottom: 0;
	}

	.rows.tight > div {
		border: 0;
		padding: var(--sp-1) 0;
	}

	.pair {
		display: flex;
		gap: var(--sp-3);
		align-items: center;
		justify-content: space-between;
		min-height: var(--control-h);
	}

	.act {
		display: flex;
		align-items: center;
		gap: var(--sp-3);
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

	small {
		display: block;
	}

	p,
	small {
		color: var(--text-muted);
		font-size: var(--fs-caption);
		word-break: keep-all;
	}

	.bar {
		display: flex;
		gap: 2px;
		height: var(--sp-2);
		margin-bottom: var(--sp-3);
		border-radius: var(--r-pill);
		overflow: hidden;
	}

	.bar i,
	.key {
		background: var(--ok);
	}

	.bar i:nth-child(2),
	.two {
		opacity: 0.6;
	}

	.bar i:nth-child(3),
	.three {
		opacity: 0.35;
	}

	.key {
		display: inline-block;
		width: var(--sp-2);
		height: var(--sp-2);
		margin-right: var(--sp-2);
		border-radius: var(--r-pill);
	}

	.ok {
		color: var(--ok);
	}

	.error {
		color: var(--danger);
	}

	.link {
		text-decoration: underline;
	}
</style>
