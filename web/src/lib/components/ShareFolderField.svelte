<script lang="ts">
	// The folder a share serves: "" is the folder named like the share,
	// otherwise a folder inside the shares such as data/movie. Synology's
	// internal folders (@appstore, #recycle) and freeRaid's system/ are hidden.
	import { api } from '#lib/api.ts';
	import Button from '#lib/ui/Button.svelte';
	import Dialog from '#lib/ui/Dialog.svelte';
	import Folder from '@lucide/svelte/icons/folder';
	import ChevronLeft from '@lucide/svelte/icons/chevron-left';

	let { value = $bindable(), name, disabled = false }: { value: string; name: string; disabled?: boolean } = $props();
	let open = $state(false);
	let path = $state(''); // inside the shares, "" lists them
	let list = $state<string[] | null>(null);
	let error = $state('');

	async function go(to: string) {
		path = to;
		list = null;
		error = '';
		try {
			list = (await api.folders(to)).sort((a, b) => a.localeCompare(b, 'ko'));
		} catch (e) {
			error = e instanceof Error ? e.message : String(e);
		}
	}
	function choose(v: string) {
		value = v;
		open = false;
	}
	let shown = $derived(`/mnt/user/${value || name.trim() || '이름'}`);
</script>

<div class="field">
	<output class="mono" title={shown}>{shown}</output>
	<Button {disabled} onclick={() => ((open = true), go(''))}>폴더 선택</Button>
	{#if value}<Button {disabled} onclick={() => (value = '')}>이름과 같게</Button>{/if}
</div>

{#if open}
	<Dialog title="공유할 폴더 선택" onclose={() => (open = false)}>
		{#if path}
			<button type="button" class="row" onclick={() => go(path.split('/').slice(0, -1).join('/'))}><ChevronLeft /> {path}</button>
		{:else}
			<p class="muted">공유 폴더(/mnt/user) 안에서 고릅니다. 안으로 들어가 하위 폴더도 고를 수 있습니다.</p>
		{/if}
		{#if error}<p class="error" role="alert">{error}</p>{/if}
		<div class="list">
			{#each list ?? [] as d (d)}
				{#if !d.startsWith('@') && !d.startsWith('#') && !(path === '' && d.toLowerCase() === 'system')}
					<button type="button" class="row" onclick={() => go(path ? `${path}/${d}` : d)}><Folder /> {d}</button>
				{/if}
			{:else}
				<p class="muted">{list ? '안에 폴더가 없습니다.' : error ? '' : '불러오는 중…'}</p>
			{/each}
		</div>
		{#snippet actions()}
			<Button onclick={() => choose('')}>이름과 같은 폴더</Button>
			<Button variant="primary" disabled={!path} onclick={() => choose(path)}>이 폴더 공유</Button>
		{/snippet}
	</Dialog>
{/if}

<style>
	.field {
		display: flex;
		flex-wrap: wrap;
		gap: var(--sp-2);
		min-width: 0;
	}

	output {
		flex: 1 1 12rem;
		min-width: 0;
		min-height: var(--control-h);
		padding: var(--sp-1) var(--sp-3);
		border: 1px solid var(--border);
		border-radius: var(--r-control);
		background: var(--bg);
		/* the whole path stays visible: long ones wrap */
		overflow-wrap: anywhere;
		display: flex;
		align-items: center;
	}

	.mono {
		font-family: Consolas, 'Cascadia Mono', Menlo, ui-monospace, monospace; /* Korean Windows fonts draw \ as ₩ */
		font-size: var(--fs-caption);
	}

	.list {
		display: grid;
		align-content: start;
		min-height: 10rem;
		max-height: 45vh;
		overflow: auto;
	}

	.row {
		display: flex;
		align-items: center;
		gap: var(--sp-2);
		padding: var(--sp-2);
		border: 0;
		border-radius: var(--r-control);
		background: none;
		text-align: left;
		cursor: pointer;
	}

	.row:hover {
		background: var(--surface-2);
	}

	.error {
		color: var(--danger);
	}
</style>
