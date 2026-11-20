<script lang="ts">
	import '../app.css';
	import favicon from '#lib/assets/favicon.svg';
	import { page } from '$app/state';
	import { useArray, useDisks, useSystem } from '#lib/live.svelte.ts';
	import { stateLabel } from '#lib/format.ts';
	import LayoutDashboard from '@lucide/svelte/icons/layout-dashboard';
	import HardDrive from '@lucide/svelte/icons/hard-drive';
	import FolderOpen from '@lucide/svelte/icons/folder-open';
	import Boxes from '@lucide/svelte/icons/boxes';
	import Monitor from '@lucide/svelte/icons/monitor';
	import Settings from '@lucide/svelte/icons/settings';
	import ShieldCheck from '@lucide/svelte/icons/shield-check';
	import ShieldAlert from '@lucide/svelte/icons/shield-alert';
	import TriangleAlert from '@lucide/svelte/icons/triangle-alert';
	import Cpu from '@lucide/svelte/icons/cpu';
	import Thermometer from '@lucide/svelte/icons/thermometer';
	import type { LayoutProps } from './$types';

	let { children }: LayoutProps = $props();

	const system = useSystem();
	const array = useArray();
	const disks = useDisks();

	const tabs = [
		{ href: '/', label: '대시보드', icon: LayoutDashboard },
		{ href: '/storage', label: '스토리지', icon: HardDrive },
		{ href: '/shares', label: '공유', icon: FolderOpen },
		{ href: '/apps', label: '앱', icon: Boxes },
		{ href: '/vms', label: 'VM', icon: Monitor },
		{ href: '/system', label: '시스템', icon: Settings }
	];

	const isActive = (href: string) =>
		href === '/' ? page.url.pathname === '/' : page.url.pathname.startsWith(href);

	let warnings = $derived((disks.data ?? []).filter((d) => !d.smartOk).length);
	let maxTemp = $derived(
		Math.max(-Infinity, ...(disks.data ?? []).map((d) => d.tempC ?? -Infinity))
	);
	let healthy = $derived(array.data?.state === 'started' && !array.error);
</script>

<svelte:head>
	<link rel="icon" href={favicon} />
	<title>{system.data?.hostname ?? 'freeRaid'} · freeRaid</title>
</svelte:head>

<header class="top">
	<a href="/" class="brand">
		<span class="logo">fR</span>
		<span class="brand-text">
			<span class="name">freeRaid</span>
			<span class="host">{system.data?.hostname ?? ''}</span>
		</span>
	</a>

	<nav>
		{#each tabs as t (t.href)}
			{@const Icon = t.icon}
			<a href={t.href} class:active={isActive(t.href)}>
				<Icon size={15} strokeWidth={2.1} />
				<span>{t.label}</span>
			</a>
		{/each}
	</nav>

	<div class="status">
		<span class="tag {array.error ? 'danger' : healthy ? 'ok' : 'warn'}">
			{#if healthy}<ShieldCheck size={13} />{:else}<ShieldAlert size={13} />{/if}
			{array.error ? '연결 끊김' : array.data ? `어레이 ${stateLabel[array.data.state]}` : '…'}
		</span>
		{#if warnings > 0}
			<a href="/storage" class="tag warn"><TriangleAlert size={13} /> 경고 {warnings}</a>
		{/if}
		{#if system.data}
			<span class="stat"><Cpu size={14} /> <b>{Math.round(system.data.cpuPercent)}%</b></span>
		{/if}
		{#if Number.isFinite(maxTemp)}
			<span class="stat" class:hot={maxTemp >= 45}><Thermometer size={14} /> <b>{maxTemp}°</b></span>
		{/if}
	</div>
</header>

<main>
	{@render children()}
</main>

<style>
	.top {
		position: sticky;
		top: 0;
		z-index: 10;
		display: flex;
		align-items: center;
		gap: 24px;
		height: 60px;
		padding: 0 20px;
		background: var(--header-bg);
		backdrop-filter: saturate(160%) blur(16px);
		border-bottom: 1px solid var(--border);
	}

	.brand {
		display: flex;
		align-items: center;
		gap: 10px;
		flex: none;
	}

	.logo {
		display: grid;
		place-items: center;
		width: 32px;
		height: 32px;
		border-radius: 10px;
		background: linear-gradient(135deg, var(--accent), var(--accent-2));
		box-shadow: 0 4px 14px -4px color-mix(in srgb, var(--accent) 70%, transparent);
		color: #fff;
		font-weight: 800;
		font-size: 13px;
		letter-spacing: -0.03em;
	}

	.brand-text {
		display: flex;
		flex-direction: column;
		line-height: 1.15;
	}

	.name {
		font-weight: 700;
		font-size: 15px;
		letter-spacing: -0.02em;
	}

	.host {
		font-size: 11.5px;
		color: var(--muted);
	}

	nav {
		display: flex;
		gap: 2px;
		padding: 4px;
		border-radius: 12px;
		background: var(--surface);
		border: 1px solid var(--border);
		overflow-x: auto;
		scrollbar-width: none;
	}

	nav a {
		display: flex;
		align-items: center;
		gap: 7px;
		height: 32px;
		padding: 0 13px;
		border-radius: 9px;
		color: var(--muted);
		font-weight: 550;
		white-space: nowrap;
		transition:
			color 0.15s ease,
			background 0.15s ease;
	}

	nav a:hover {
		color: var(--text);
		background: var(--surface-hover);
	}

	nav a.active {
		color: var(--text);
		background: var(--surface-strong);
		box-shadow:
			0 1px 0 var(--highlight) inset,
			0 1px 3px rgb(0 0 0 / 0.25);
	}

	nav a.active :global(svg) {
		color: var(--accent);
	}

	.status {
		display: flex;
		align-items: center;
		gap: 10px;
		margin-left: auto;
		flex: none;
	}

	.stat {
		display: inline-flex;
		align-items: center;
		gap: 4px;
		color: var(--muted);
		font-size: 12.5px;
	}

	.stat b {
		color: var(--text);
		font-weight: 650;
	}

	.stat.hot,
	.stat.hot b {
		color: var(--warn);
	}

	main {
		padding: 20px;
		max-width: 1640px;
		margin: 0 auto;
	}

	@media (max-width: 1100px) {
		nav a span {
			display: none;
		}

		nav a {
			padding: 0 10px;
		}
	}

	@media (max-width: 760px) {
		.top {
			flex-wrap: wrap;
			height: auto;
			gap: 10px 12px;
			padding: 10px 12px;
		}

		.stat {
			display: none;
		}

		nav {
			order: 3;
			width: 100%;
			justify-content: space-between;
		}

		nav a {
			flex: 1;
			justify-content: center;
		}

		main {
			padding: 12px;
		}
	}
</style>
