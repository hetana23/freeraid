<script lang="ts">
	// The app store: LinuxServer's list as cards, Docker Hub for the rest.
	import { api, type FoundImage, type StoreApp } from '#lib/api.ts';
	import { useApps, useSystem } from '#lib/live.svelte.ts';
	import { about, featured, groupOf, groups, title } from '#lib/store.ts';
	import { imageName } from '#lib/compose.ts';
	import Button from '#lib/ui/Button.svelte';
	import AppIcon from '#lib/components/docker/AppIcon.svelte';
	import DockerNav from '#lib/components/docker/DockerNav.svelte';
	import { goto } from '$app/navigation';
	import Search from '@lucide/svelte/icons/search';

	const apps = useApps();
	const system = useSystem();
	let list = $state<StoreApp[] | null>(null);
	let error = $state('');
	const rank = (a: StoreApp) => (featured.indexOf(a.name) + 1 || 99);
	function load() {
		error = '';
		api.appStore().then((l) => (list = l.sort((a, b) => rank(a) - rank(b) || b.monthly_pulls - a.monthly_pulls)), (e) => (error = e.message));
	}
	$effect(load);

	let query = $state('');
	let group = $state('전체');
	let count = $state(36); // cards shown; icons load as they come into view
	let text = $derived(imageName(query));
	// An address like ghcr.io/owner/app, not a word to search for.
	let address = $derived(/^[\w.-]+\.[a-z]{2,}(:\d+)?\/\S+$/i.test(text) ? text : '');
	let shown = $derived.by(() => {
		const q = query.trim().toLowerCase();
		return (list ?? []).filter((a) => (q ? `${a.name} ${title(a.name)} ${about(a)} ${groupOf(a)}`.toLowerCase().includes(q) : group === '전체' || groupOf(a) === group));
	});
	let installed = $derived(new Set((apps.data ?? []).map((a) => a.image.split('/').at(-1)!.split(':')[0])));

	// Docker Hub, once the typing stops.
	let hub = $state<FoundImage[]>([]);
	let searching = $state(false);
	let hubError = $state('');
	$effect(() => {
		const q = query.trim();
		hub = [];
		hubError = '';
		searching = q.length >= 2 && !address;
		if (!searching) return;
		let gone = false;
		const t = setTimeout(() => {
			api.searchImages(q).then((r) => !gone && (hub = r), (e) => !gone && (hubError = e.message)).finally(() => !gone && (searching = false));
		}, 500);
		return () => {
			gone = true;
			clearTimeout(t);
		};
	});
	const use = (image: string) => `/apps/new?image=${encodeURIComponent(image)}`;
	const short = (n: number) => (n >= 1e8 ? `${(n / 1e8).toFixed(1)}억` : n >= 1e4 ? `${Math.round(n / 1e4).toLocaleString()}만` : n.toLocaleString());
</script>

<h1 class="visually-hidden">앱 스토어</h1>
<DockerNav>
	<Button onclick={() => goto('/apps/new')}>직접 추가</Button>
	<Button onclick={() => goto('/apps/new?compose=1')}>compose 붙여넣기</Button>
</DockerNav>

{#if system.data && system.data.backend !== 'snapraid'}
	<p class="muted">앱은 어레이를 만든 뒤에 설치할 수 있습니다. 먼저 <a class="link" href="/storage">디스크 화면</a>에서 어레이를 만드세요.</p>
{:else}
	<form class="find" role="search" onsubmit={(e) => { e.preventDefault(); if (address) goto(use(address)); }}>
		<Search />
		<input type="search" bind:value={query} placeholder="앱 이름으로 찾기, 또는 ghcr.io 주소 붙여넣기" aria-label="앱 찾기" spellcheck="false" autocomplete="off" />
		{#if address}<Button type="submit" variant="primary">이 앱 설치</Button>{/if}
	</form>

	<div class="cols">
		<nav aria-label="분류">
			{#each ['전체', ...groups.slice(2).map((g) => g[0]).filter((g) => g !== '기타'), '게임', '브라우저', '기타'] as g (g)}
				<button type="button" aria-pressed={!query.trim() && group === g} onclick={() => ((group = g), (query = ''), (count = 36))}>{g}</button>
			{/each}
		</nav>
		<div class="main">
			{#if error}
				<p class="error" role="alert">{error}</p>
				<div><Button onclick={load}>다시 시도</Button></div>
			{:else if !list}
				<p class="muted">앱 목록을 불러오는 중…</p>
			{:else if !address}
				<h2>{query.trim() ? '찾은 앱' : group === '전체' ? '인기 앱' : group}</h2>
				<div class="cards">
					{#each shown.slice(0, count) as a (a.name)}
						<a class="card" href={`/apps/new?app=${encodeURIComponent(a.name)}`}>
							<AppIcon image={a.name} name={title(a.name)} size={52} />
							<span>
								<strong>{title(a.name)}</strong>
								<small>{groupOf(a)}{#if installed.has(a.name)}{' · '}<span class="ok">설치됨</span>{/if}</small>
								<span class="what">{about(a)}</span>
							</span>
						</a>
					{:else}
						<p class="muted">이 목록에는 없습니다.</p>
					{/each}
				</div>
				{#if shown.length > count}<div><Button onclick={() => (count += 60)}>더 보기 ({shown.length - count}개)</Button></div>{/if}
			{/if}

			{#if query.trim().length >= 2 && !address}
				<h2>Docker Hub 에서 찾은 앱</h2>
				{#if hubError}<p class="error" role="alert">{hubError}</p>{/if}
				<div class="cards">
					{#each hub as f (f.image)}
						<a class="card" href={use(f.image)}>
							<AppIcon image={f.image} name={f.image.split('/').at(-1)!} size={52} />
							<span>
								<strong>{f.image}</strong>
								<small>{#if f.official}<span class="ok">공식</span>{' · '}{/if}다운로드 {short(f.pulls)}</small>
								<span class="what">{f.description}</span>
							</span>
						</a>
					{:else}
						<p class="muted">{searching ? '찾는 중…' : hubError ? '' : '찾은 앱이 없습니다.'}</p>
					{/each}
				</div>
			{/if}
		</div>
	</div>
{/if}

<style>
	.find {
		display: flex;
		align-items: center;
		gap: var(--sp-3);
		min-height: 2.75rem;
		margin-bottom: var(--sp-4);
		padding: 0 var(--sp-2) 0 var(--sp-4);
		border: 1px solid var(--border);
		border-radius: var(--r-card);
		background: var(--surface);
		color: var(--text-muted);
	}

	.find:focus-within {
		border-color: var(--accent);
	}

	.find input {
		flex: 1;
		height: 2.6rem;
		border: 0;
		outline: 0;
		background: none;
		color: var(--text);
		font: inherit;
		font-size: var(--fs-card-title);
	}

	.cols {
		display: grid;
		grid-template-columns: 11.5rem minmax(0, 1fr);
		align-items: start;
		gap: var(--sp-4);
	}

	nav,
	.card {
		border: 1px solid var(--border);
		border-radius: var(--r-card);
		background: var(--surface);
	}

	nav {
		display: grid;
		padding: var(--sp-2);
	}

	nav button {
		padding: var(--sp-2) var(--sp-3);
		border: 0;
		border-radius: var(--r-control);
		background: none;
		color: var(--text-muted);
		text-align: left;
		cursor: pointer;
	}

	nav button:hover {
		color: var(--text);
	}

	nav button[aria-pressed='true'] {
		background: var(--surface-2);
		color: var(--text);
		font-weight: var(--fw-semibold);
	}

	.main {
		display: grid;
		gap: var(--sp-3);
	}

	h2 {
		font-size: var(--fs-card-title);
		font-weight: var(--fw-semibold);
	}

	.cards {
		display: grid;
		grid-template-columns: repeat(auto-fill, minmax(min(100%, 19rem), 1fr));
		gap: var(--sp-3);
	}

	.card {
		display: flex;
		gap: var(--sp-3);
		padding: var(--sp-4);
		min-width: 0;
	}

	.card:hover {
		background: var(--surface-2);
		border-color: var(--text-muted);
	}

	.card > span:last-child {
		min-width: 0;
	}

	strong {
		display: block;
		font-size: var(--fs-card-title);
		font-weight: var(--fw-semibold);
		overflow-wrap: anywhere;
	}

	small {
		display: block;
		color: var(--text-muted);
		font-size: var(--fs-caption);
	}

	.what {
		display: -webkit-box;
		margin-top: var(--sp-1);
		-webkit-box-orient: vertical;
		-webkit-line-clamp: 2;
		line-clamp: 2;
		overflow: hidden;
		word-break: keep-all;
		overflow-wrap: anywhere;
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

	@media (max-width: 800px) {
		.cols {
			grid-template-columns: minmax(0, 1fr);
		}

		nav {
			display: flex;
			overflow-x: auto;
		}

		nav button {
			white-space: nowrap;
		}
	}
</style>
