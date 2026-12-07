<script lang="ts">
	// Picks an installation image already on the NAS — in the shares (HDD) or
	// on the SSD pool — and adds it to the ISO list as a link: nothing is copied.
	import { api, type ISOFolder, type ISORoot } from '#lib/api.ts';
	import { bytes } from '#lib/format.ts';
	import Button from '#lib/ui/Button.svelte';
	import Dialog from '#lib/ui/Dialog.svelte';
	import Folder from '@lucide/svelte/icons/folder';
	import Disc from '@lucide/svelte/icons/disc-3';
	import ChevronLeft from '@lucide/svelte/icons/chevron-left';

	let { onpicked, onclose }: { onpicked: (name: string) => void; onclose: () => void } = $props();
	const roots: { id: ISORoot; label: string; base: string }[] = [
		{ id: 'user', label: '공유 폴더 (HDD)', base: '/mnt/user' },
		{ id: 'cache', label: 'SSD 풀', base: '/mnt/cache' }
	];
	// freeRaid's own folders at the top of each root.
	const reserved: Record<ISORoot, string[]> = { user: ['system'], cache: ['appdata', 'system', 'domains', 'isos'] };
	let root = $state<ISORoot>('user');
	let path = $state('');
	let here = $state<ISOFolder | null>(null);
	let error = $state('');
	let busy = $state('');

	async function go(r: ISORoot, to: string) {
		root = r;
		path = to;
		here = null;
		error = '';
		try {
			here = await api.isoFiles(r, to);
		} catch (e) {
			error = e instanceof Error ? e.message : String(e);
		}
	}
	$effect(() => {
		go('user', '');
	});
	let folders = $derived((here?.folders ?? []).filter((d) => !(path === '' && reserved[root].includes(d.toLowerCase()))).sort((a, b) => a.localeCompare(b, 'ko')));
	let files = $derived([...(here?.files ?? [])].sort((a, b) => a.name.localeCompare(b.name, 'ko')));
	const join = (d: string) => (path ? `${path}/${d}` : d);

	async function pick(file: string) {
		busy = file;
		error = '';
		try {
			const { name } = await api.linkISO(root, join(file));
			onpicked(name);
		} catch (e) {
			error = e instanceof Error ? e.message : String(e);
		} finally {
			busy = '';
		}
	}
</script>

<Dialog title="NAS 에 있는 ISO 사용" {onclose}>
	<div class="roots" role="tablist">
		{#each roots as r (r.id)}
			<button type="button" role="tab" aria-selected={root === r.id} class:on={root === r.id} onclick={() => go(r.id, '')}>{r.label}</button>
		{/each}
	</div>
	<p class="caption muted">파일을 복사하지 않고 그 자리에서 씁니다. 목록에서 빼도 원래 파일은 남습니다.</p>
	{#if path}
		<button type="button" class="row" onclick={() => go(root, path.split('/').slice(0, -1).join('/'))}><ChevronLeft /> <span class="mono">{roots.find((r) => r.id === root)?.base}/{path}</span></button>
	{/if}
	{#if error}<p class="error" role="alert">{error}</p>{/if}
	<div class="list">
		{#each folders as d (d)}
			<button type="button" class="row" onclick={() => go(root, join(d))}><Folder /> {d}</button>
		{/each}
		{#each files as f (f.name)}
			<button type="button" class="row file" disabled={!!busy} onclick={() => pick(f.name)}>
				<Disc /> <span class="name">{f.name}</span> <span class="caption muted">{busy === f.name ? '추가하는 중…' : bytes(f.size)}</span>
			</button>
		{/each}
		{#if here && !folders.length && !files.length}
			<p class="muted">이 폴더에는 폴더나 ISO 파일이 없습니다.</p>
		{:else if !here && !error}
			<p class="muted">불러오는 중…</p>
		{/if}
	</div>
	{#snippet actions()}
		<Button onclick={onclose}>닫기</Button>
	{/snippet}
</Dialog>

<style>
	.roots {
		display: flex;
		gap: var(--sp-1);
		margin-bottom: var(--sp-2);
	}

	.roots button {
		flex: 1;
		padding: var(--sp-1) var(--sp-2);
		border: 1px solid var(--border);
		border-radius: var(--r-control);
		background: var(--surface-2);
		color: var(--text);
		cursor: pointer;
	}

	.roots button.on {
		border-color: var(--accent);
		font-weight: var(--fw-semibold);
	}

	.mono {
		font-family: Consolas, 'Cascadia Mono', Menlo, ui-monospace, monospace;
		font-size: var(--fs-caption);
		overflow-wrap: anywhere;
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
		color: var(--text);
		text-align: left;
		cursor: pointer;
	}

	.row:hover:not(:disabled) {
		background: var(--surface-2);
	}

	.row :global(svg) {
		flex: none;
		width: 1rem;
		height: 1rem;
	}

	.file .name {
		flex: 1;
		min-width: 0;
		overflow-wrap: anywhere;
	}

	.error {
		color: var(--danger);
	}
</style>
