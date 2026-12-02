<script lang="ts">
	// Network interfaces (read-only until the network settings of
	// docs/ko/design-settings.md §5 land).
	import { useNetwork } from '#lib/live.svelte.ts';
	import Card from '#lib/ui/Card.svelte';
	import StatusBadge from '#lib/ui/StatusBadge.svelte';

	const net = useNetwork();
	let ifs = $derived((net.data ?? []).filter((i) => i.name !== 'lo'));
</script>

<Card title="Network interfaces">
	{#each ifs as i (i.name)}
		<div class="iface">
			<div class="row">
				<strong>{i.name}</strong>
				<StatusBadge status={i.up ? 'ok' : 'danger'} label={i.up ? (i.speedMbps > 0 ? `연결됨 · ${i.speedMbps >= 1000 ? `${i.speedMbps / 1000} Gbps` : `${i.speedMbps} Mbps`}` : '연결됨') : '연결 안 됨'} />
			</div>
			<dl>
				<dt>주소</dt>
				<dd class="mono">{(i.addrs ?? []).join(', ') || '—'}</dd>
				{#if i.mac}
					<dt>MAC</dt>
					<dd class="mono">{i.mac}</dd>
				{/if}
				<dt>방식</dt>
				<dd>자동 (DHCP)</dd>
			</dl>
		</div>
	{:else}
		<p class="muted">{net.data ? '네트워크 인터페이스가 없습니다' : '네트워크 정보를 불러오는 중…'}</p>
	{/each}
	<p class="caption muted">고정 IP·DNS 설정은 다음 단계에서 추가됩니다 (잘못 바꾸면 90초 뒤 자동으로 되돌리는 방식).</p>
</Card>

<style>
	.iface + .iface {
		margin-top: var(--sp-3);
		padding-top: var(--sp-3);
		border-top: 1px solid var(--border);
	}

	.row {
		display: flex;
		align-items: center;
		gap: var(--sp-2);
	}

	dl {
		display: grid;
		grid-template-columns: 4rem 1fr;
		gap: var(--sp-1) var(--sp-3);
		margin: var(--sp-2) 0 0;
	}

	dt {
		color: var(--text-muted);
	}

	dd {
		margin: 0;
	}

	.mono {
		font-family: ui-monospace, monospace;
		font-size: var(--fs-caption);
		word-break: break-all;
	}

	.caption {
		font-size: var(--fs-caption);
		margin: var(--sp-3) 0 0;
	}
</style>
