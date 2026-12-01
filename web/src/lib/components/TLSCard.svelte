<script lang="ts">
	// The self-signed HTTPS certificate: why the browser warns, and the
	// fingerprint to check it against.
	import { api, type TLSInfo } from '#lib/api.ts';
	import Card from '#lib/ui/Card.svelte';

	let info = $state<TLSInfo | null>(null);
	$effect(() => {
		api.tls().then((t) => (info = t), () => {});
	});
</script>

{#if info?.enabled && info.certificate}
	<Card title="HTTPS">
		<div class="body caption">
			<p class="muted">관리 화면은 이 NAS 가 직접 만든 인증서로 암호화됩니다. 공인 인증서가 아니어서 브라우저가 처음에 "안전하지 않음" 경고를 보여줍니다. 아래 지문이 브라우저의 인증서 정보와 같으면 이 NAS 가 맞습니다.</p>
			<dl>
				<dt>지문 (SHA-256)</dt>
				<dd class="mono">{info.certificate.fingerprint}</dd>
				<dt>이름</dt>
				<dd>{[...info.certificate.names, ...info.certificate.ips.filter((i) => i !== '127.0.0.1' && i !== '::1')].join(', ')}</dd>
				<dt>만료</dt>
				<dd>{new Date(info.certificate.notAfter).toLocaleDateString('ko-KR')} (만료 30일 전에 자동으로 새로 만듭니다)</dd>
			</dl>
		</div>
	</Card>
{/if}

<style>
	.body {
		display: grid;
		gap: var(--sp-2);
	}

	dl {
		display: grid;
		grid-template-columns: auto 1fr;
		gap: var(--sp-1) var(--sp-3);
	}

	dt {
		color: var(--text-muted, inherit);
	}

	.mono {
		font-family: ui-monospace, monospace;
		word-break: break-all;
	}

	.caption {
		font-size: var(--fs-caption);
	}
</style>
