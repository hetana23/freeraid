<script lang="ts">
	// Component gallery — DESIGN_GUIDE.md §6 step 2. Lists every component in
	// every state. Dev-only page; it intentionally shows more than one primary
	// button, which R3 forbids on real screens.
	import Card from '#lib/ui/Card.svelte';
	import UsageBar from '#lib/ui/UsageBar.svelte';
	import StatusBadge from '#lib/ui/StatusBadge.svelte';
	import DataTable from '#lib/ui/DataTable.svelte';
	import Button from '#lib/ui/Button.svelte';
	import Toggle from '#lib/ui/Toggle.svelte';
	import { statusOf, tempStatus } from '#lib/status.ts';
	import Play from '@lucide/svelte/icons/play';
	import Square from '@lucide/svelte/icons/square';
	import RefreshCw from '@lucide/svelte/icons/refresh-cw';

	import { setTheme, theme } from '#lib/theme.svelte.ts';

	let light = $state(theme.value === 'light');
	$effect(() => setTheme(light ? 'light' : 'dark'));

	let toggleA = $state(true);
	let toggleB = $state(false);

	const swatches = [
		'--bg', '--surface', '--surface-2', '--border', '--text', '--text-muted',
		'--accent-start', '--accent-end', '--ok', '--warn', '--danger'
	];

	const badges = ['Running', 'Healthy', 'Paused', 'Warning', 'Stopped', 'Error', 'Unknown'];

	interface SampleDisk { name: string; state: string; temp: number | null; size: string; used: number }
	const disks: SampleDisk[] = [
		{ name: 'parity', state: 'Healthy', temp: 38, size: '8.0 TB', used: 0 },
		{ name: 'disk1', state: 'Healthy', temp: 41, size: '8.0 TB', used: 64 },
		{ name: 'disk2', state: 'Warning', temp: 56, size: '4.0 TB', used: 92 },
		{ name: 'disk3', state: 'Healthy', temp: 47, size: '6.0 TB', used: 75 },
		{ name: 'disk4', state: 'Unknown', temp: null, size: '4.0 TB', used: 31 },
		{ name: 'cache', state: 'Error', temp: 44, size: '1.0 TB', used: 21 }
	];
</script>

<svelte:head><title>컴포넌트 · freeRaid</title></svelte:head>

<div class="page">
	<header class="head">
		<h1>컴포넌트 모음</h1>
		<Toggle bind:checked={light} label="라이트 테마" />
	</header>
	<p class="muted intro">
		hover는 마우스를 올려서, focus-visible은 Tab 키로 이동해서 확인하세요. 카드 제목이나 화살표를 누르면 접힙니다.
	</p>

	<section>
		<h2>토큰 · 색상</h2>
		<div class="swatches">
			{#each swatches as v (v)}
				<div class="swatch">
					<span class="chip" style:background="var({v})"></span>
					<code>{v}</code>
				</div>
			{/each}
		</div>
	</section>

	<section>
		<h2>Card</h2>
		<div class="grid">
			<Card title="System">
				<p>펼친 상태 (기본)</p>
			</Card>
			<Card title="Collapsed" defaultCollapsed>
				<p>접힌 상태로 시작</p>
			</Card>
			<Card title="With action">
				{#snippet actions()}
					<Button variant="icon" aria-label="새로고침"><RefreshCw /></Button>
				{/snippet}
				<p>헤더에 추가 아이콘 버튼</p>
			</Card>
		</div>
	</section>

	<section>
		<h2>Usage Bar</h2>
		<div class="grid">
			<Card title="Thresholds">
				<div class="stack">
					<UsageBar label="CPU" value={32} />
					<UsageBar label="RAM" value={61} detail="19.5 / 32 GB" />
					<UsageBar label="disk3" value={75} />
					<UsageBar label="disk2" value={92} />
				</div>
			</Card>
			<Card title="Edges">
				<div class="stack">
					<UsageBar label="0%" value={0} />
					<UsageBar label="100%" value={100} />
					<UsageBar label="custom 50/80" value={60} warnAt={50} dangerAt={80} />
				</div>
			</Card>
			<Card title="Bare / thin">
				<div class="stack">
					<UsageBar value={42} />
					<UsageBar value={42} thin />
				</div>
			</Card>
		</div>
	</section>

	<section>
		<h2>Status Badge</h2>
		<Card title="All states">
			<div class="row">
				{#each badges as b (b)}<StatusBadge status={statusOf(b)} label={b} />{/each}
			</div>
		</Card>
	</section>

	<section>
		<h2>Data Table</h2>
		<Card title="Array">
			<DataTable
				caption="디스크 목록"
				columns={[
					{ label: '상태' },
					{ label: '이름' },
					{ label: '온도', numeric: true },
					{ label: '용량', numeric: true },
					{ label: '사용량' }
				]}
				rows={disks}
				key={(d) => d.name}
			>
				{#snippet row(d)}
					{@const t = tempStatus(d.temp)}
					<td><StatusBadge status={statusOf(d.state)} label={d.state} /></td>
					<td>{d.name}</td>
					<td class="num temp {t}">{d.temp == null ? '—' : `${d.temp}°C`}</td>
					<td class="num">{d.size}</td>
					<td class="usage-cell">
						{#if d.name === 'parity'}<span class="muted">패리티</span>{:else}<div class="usage-inline"><UsageBar value={d.used} /><span class="num">{d.used}%</span></div>{/if}
					</td>
				{/snippet}
			</DataTable>
		</Card>
	</section>

	<section>
		<h2>Button</h2>
		<Card title="Variants">
			<div class="stack">
				<div class="row">
					<Button variant="primary">어레이 시작</Button>
					<Button>설정</Button>
					<Button variant="danger">정지</Button>
					<Button variant="icon" aria-label="시작"><Play /></Button>
					<Button variant="icon" aria-label="정지"><Square /></Button>
				</div>
				<div class="row">
					<Button variant="primary" disabled>어레이 시작</Button>
					<Button disabled>설정</Button>
					<Button variant="danger" disabled>정지</Button>
					<Button variant="icon" aria-label="시작" disabled><Play /></Button>
					<span class="muted caption">← disabled</span>
				</div>
			</div>
		</Card>
	</section>

	<section>
		<h2>Toggle</h2>
		<Card title="States">
			<div class="toggles">
				<Toggle bind:checked={toggleA} label="켜짐" />
				<Toggle bind:checked={toggleB} label="꺼짐" />
				<Toggle checked label="켜짐 (disabled)" disabled />
				<Toggle label="꺼짐 (disabled)" disabled />
			</div>
		</Card>
	</section>
</div>

<style>
	.page {
		max-width: var(--content-max);
		margin: 0 auto;
		padding: var(--sp-6);
		display: flex;
		flex-direction: column;
		gap: var(--sp-6);
	}

	.head {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: var(--sp-4);
	}

	h1 {
		font-size: var(--fs-page-title);
		font-weight: var(--fw-semibold);
	}

	.intro {
		margin-top: calc(-1 * var(--sp-4));
	}

	section {
		display: flex;
		flex-direction: column;
		gap: var(--sp-3);
	}

	h2 {
		font-size: var(--fs-card-title);
		font-weight: var(--fw-semibold);
	}

	.grid {
		display: grid;
		grid-template-columns: repeat(auto-fit, minmax(var(--sidebar-min), 1fr));
		gap: var(--sp-4);
	}

	.stack {
		display: flex;
		flex-direction: column;
		gap: var(--sp-3);
	}

	.row {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: var(--sp-2);
	}

	.toggles {
		display: grid;
		grid-template-columns: repeat(auto-fit, minmax(var(--sidebar-min), 1fr));
		gap: var(--sp-2) var(--sp-6);
	}

	.swatches {
		display: grid;
		grid-template-columns: repeat(auto-fill, minmax(var(--sidebar-min), 1fr));
		gap: var(--sp-2);
	}

	.swatch {
		display: flex;
		align-items: center;
		gap: var(--sp-2);
	}

	.chip {
		width: var(--sp-8);
		height: var(--sp-6);
		border: 1px solid var(--border);
		border-radius: var(--r-control);
	}

	code {
		font-size: var(--fs-caption);
		color: var(--text-muted);
	}

	.caption {
		font-size: var(--fs-caption);
	}

	.temp.warn {
		color: var(--warn);
	}

	.temp.danger {
		color: var(--danger);
	}

	.usage-cell {
		min-width: calc(var(--sidebar-min) / 2);
	}

	.usage-inline {
		display: grid;
		grid-template-columns: 1fr auto;
		align-items: center;
		gap: var(--sp-2);
	}

	@media (max-width: 640px) {
		.page {
			padding: var(--sp-3);
		}
	}
</style>
