<script lang="ts">
	// A NAS folder for an app: the app's own folder, or one in the shares.
	import { api } from '#lib/api.ts';
	import { folderLabel } from '#lib/compose.ts';
	import Button from '#lib/ui/Button.svelte';
	import Dialog from '#lib/ui/Dialog.svelte';
	import Folder from '@lucide/svelte/icons/folder';
	import ChevronLeft from '@lucide/svelte/icons/chevron-left';

	let { value = $bindable(), own, label, disabled = false }: { value: string; own: string; label: string; disabled?: boolean } = $props();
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
</script>

<div class="field">
	<output class:muted={!value} title={value}>{folderLabel(value) || '고르지 않음'}</output>
	<Button {disabled} aria-label={`${label} 폴더 선택`} onclick={() => ((open = true), go(''))}>폴더 선택</Button>
</div>

{#if open}
	<Dialog title={`${label} 폴더 선택`} onclose={() => (open = false)}>
		{#if path}
			<button type="button" class="row" onclick={() => go(path.split('/').slice(0, -1).join('/'))}><ChevronLeft /> {path}</button>
		{:else}
			<p class="muted">공유 폴더에서 고릅니다.</p>
		{/if}
		{#if error}<p class="error" role="alert">{error}</p>{/if}
		<div class="list">
			{#each list ?? [] as d (d)}
				<button type="button" class="row" onclick={() => go(path ? `${path}/${d}` : d)}><Folder /> {d}</button>
			{:else}
				<p class="muted">{list ? '안에 폴더가 없습니다.' : error ? '' : '불러오는 중…'}</p>
			{/each}
		</div>
		{#snippet actions()}
			<Button onclick={() => choose(own)}>앱 폴더 쓰기</Button>
			<Button variant="primary" disabled={!path} onclick={() => choose(`/mnt/user/${path}`)}>이 폴더 쓰기</Button>
		{/snippet}
	</Dialog>
{/if}

<style>
	.field {
		display: flex;
		gap: var(--sp-2);
		min-width: 0;
	}

	output {
		flex: 1;
		min-width: 0;
		height: var(--control-h);
		padding: 0 var(--sp-3);
		border: 1px solid var(--border);
		border-radius: var(--r-control);
		background: var(--bg);
		line-height: calc(var(--control-h) - 2px);
		white-space: nowrap;
		overflow: hidden;
		text-overflow: ellipsis;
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
