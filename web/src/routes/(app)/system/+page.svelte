<script lang="ts">
	// Settings (control panel) — docs/ko/design-settings.md §3. Sections on
	// the left (on top on narrow screens); the section is in the URL hash so
	// /system keeps working for old bookmarks.
	import AdminPasswordCard from '#lib/components/AdminPasswordCard.svelte';
	import SSHCard from '#lib/components/SSHCard.svelte';
	import NameTimeCard from '#lib/components/NameTimeCard.svelte';
	import TLSCard from '#lib/components/TLSCard.svelte';
	import DomainCard from '#lib/components/settings/DomainCard.svelte';
	import NotifyCard from '#lib/components/NotifyCard.svelte';
	import UpdateCard from '#lib/components/UpdateCard.svelte';
	import LoginsCard from '#lib/components/settings/LoginsCard.svelte';
	import LogsCard from '#lib/components/settings/LogsCard.svelte';
	import BackupCard from '#lib/components/settings/BackupCard.svelte';
	import SecuritySection from '#lib/components/settings/SecuritySection.svelte';
	import NetworkSection from '#lib/components/settings/NetworkSection.svelte';
	import StorageSettingsCard from '#lib/components/settings/StorageSettingsCard.svelte';
	import UPSCard from '#lib/components/settings/UPSCard.svelte';
	import PowerScheduleCard from '#lib/components/settings/PowerScheduleCard.svelte';
	import PowerCard from '#lib/components/settings/PowerCard.svelte';
	import ScriptsCard from '#lib/components/settings/ScriptsCard.svelte';
	import BackupJobsCard from '#lib/components/settings/BackupJobsCard.svelte';
	import FileCode from '@lucide/svelte/icons/file-code';
	import { api } from '#lib/api.ts';
	import { useSystem } from '#lib/live.svelte.ts';
	import Globe from '@lucide/svelte/icons/globe';
	import Network from '@lucide/svelte/icons/network';
	import Shield from '@lucide/svelte/icons/shield';
	import Terminal from '@lucide/svelte/icons/terminal';
	import HardDrive from '@lucide/svelte/icons/hard-drive';
	import Bell from '@lucide/svelte/icons/bell';
	import Power from '@lucide/svelte/icons/power';
	import RefreshCw from '@lucide/svelte/icons/refresh-cw';
	import FileText from '@lucide/svelte/icons/file-text';
	import Archive from '@lucide/svelte/icons/archive';

	const system = useSystem();
	let writable = $derived(!!system.data?.writable);
	let certRev = $state(0); // the certificate card reloads when the domain card changed it
	let username = $state('');
	$effect(() => {
		api.authStatus().then((s) => (username = s.username), () => {});
	});

	const sections = [
		{ id: 'general', label: '일반', icon: Globe, lead: '서버 이름과 시간.' },
		{ id: 'network', label: '네트워크', icon: Network, lead: '이 서버의 주소와 DNS. 잘못 바꿔도 90초 안에 확인하지 않으면 원래대로 돌아갑니다.' },
		{ id: 'security', label: '보안', icon: Shield, lead: '누가 이 서버에 접속할 수 있는지: 방화벽, 관리 화면 포트, 관리자 계정, HTTPS 인증서.' },
		{ id: 'terminal', label: '터미널', icon: Terminal, lead: 'SSH 로 접속하기.' },
		{ id: 'storage', label: '저장소', icon: HardDrive, lead: '패리티 동기화·검사 일정과 디스크 동작. 저장하면 바로 적용됩니다 (재시작 없음).' },
		{ id: 'notify', label: '알림', icon: Bell, lead: '문제가 생기면 알려 줄 곳.' },
		{ id: 'power', label: '전원', icon: Power, lead: '네트워크로 켜기, 예약 전원, UPS.' },
		{ id: 'scripts', label: '스크립트', icon: FileCode, lead: '내가 만든 셸 스크립트를 직접, 일정대로, 또는 어레이를 켜고 끌 때 실행합니다 (Unraid 의 User Scripts).' },
		{ id: 'update', label: '업데이트', icon: RefreshCw, lead: 'OpenRAID OS 업데이트와 되돌리기.' },
		{ id: 'backup', label: '백업·복원', icon: Archive, lead: '공유 폴더를 다른 NAS 에 정기적으로 복사해 두고 (2차 보호), 설정을 파일로 내려받고 되돌리기.' },
		{ id: 'logs', label: '로그', icon: FileText, lead: '문제가 생겼을 때 원인을 찾는 기록.' }
	] as const;
	type SectionId = (typeof sections)[number]['id'];

	const fromHash = (): SectionId => {
		const h = typeof location === 'undefined' ? '' : location.hash.slice(1);
		return (sections.find((s) => s.id === h)?.id ?? 'general') as SectionId;
	};
	let current = $state<SectionId>(fromHash());
	$effect(() => {
		const on = () => (current = fromHash());
		addEventListener('hashchange', on);
		return () => removeEventListener('hashchange', on);
	});
	let sec = $derived(sections.find((s) => s.id === current)!);
</script>

<div class="settings">
	<nav class="snav" aria-label="설정 섹션">
		{#each sections as s (s.id)}
			<a href={`#${s.id}`} class:on={current === s.id} aria-current={current === s.id ? 'page' : undefined}>
				<s.icon size={16} />
				<span>{s.label}</span>
			</a>
		{/each}
	</nav>

	<section class="content">
		<h1 class="page-title">{sec.label}</h1>
		<p class="lead muted">{sec.lead}</p>

		{#if current === 'general'}
			<div class="grid"><NameTimeCard /></div>
		{:else if current === 'network'}
			<NetworkSection {writable} />
		{:else if current === 'security'}
			<div class="grid"><SecuritySection {writable} /><LoginsCard /><AdminPasswordCard {username} /><DomainCard {writable} onchange={() => certRev++} />{#key certRev}<TLSCard {writable} />{/key}</div>
		{:else if current === 'terminal'}
			<div class="grid"><SSHCard /></div>
		{:else if current === 'storage'}
			<StorageSettingsCard {writable} />
		{:else if current === 'notify'}
			<div class="grid"><NotifyCard /></div>
		{:else if current === 'power'}
			<div class="grid"><PowerCard {writable} /><PowerScheduleCard {writable} /><UPSCard {writable} /></div>
		{:else if current === 'scripts'}
			<ScriptsCard {writable} />
		{:else if current === 'update'}
			<div class="grid"><UpdateCard /></div>
		{:else if current === 'logs'}
			<LogsCard />
		{:else if current === 'backup'}
			<div class="stack">
				<BackupJobsCard {writable} />
				<div class="grid">
					<BackupCard {writable} />
				</div>
			</div>
		{/if}
	</section>
</div>

<style>
	.settings {
		display: grid;
		grid-template-columns: 13rem 1fr;
		gap: var(--sp-6);
		align-items: start;
	}

	.snav {
		position: sticky;
		top: var(--sp-4);
		display: grid;
		gap: 2px;
	}

	.snav a {
		display: flex;
		align-items: center;
		gap: var(--sp-3);
		padding: var(--sp-2) var(--sp-3);
		border-radius: var(--r-control);
		color: var(--text-muted);
		text-decoration: none;
	}

	.snav a:hover {
		color: var(--text);
	}

	.snav a.on {
		background: var(--surface-2);
		color: var(--text);
	}

	.page-title {
		font-size: var(--fs-page-title);
		font-weight: var(--fw-semibold);
		margin: 0 0 var(--sp-1);
	}

	.lead {
		margin: 0 0 var(--sp-4);
	}

	.stack {
		display: grid;
		gap: var(--sp-4);
	}

	.grid {
		display: grid;
		grid-template-columns: repeat(auto-fill, minmax(min(100%, 24rem), 1fr));
		gap: var(--sp-4);
		align-items: start;
	}

	@media (max-width: 760px) {
		.settings {
			grid-template-columns: 1fr;
			gap: var(--sp-3);
		}

		.snav {
			position: static;
			display: flex;
			overflow-x: auto;
			gap: var(--sp-2);
			padding-bottom: var(--sp-1);
		}

		.snav a {
			flex: none;
			padding: var(--sp-1) var(--sp-3);
			border: 1px solid var(--border);
			border-radius: var(--r-pill);
			font-size: var(--fs-caption);
		}

		.snav a :global(svg) {
			display: none;
		}
	}
</style>
