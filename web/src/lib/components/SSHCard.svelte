<script lang="ts">
	// SSH server: off by default, key-only (docs/ko/design-auth.md §5).
	import { api, type SSHStatus } from '#lib/api.ts';
	import Card from '#lib/ui/Card.svelte';
	import Button from '#lib/ui/Button.svelte';
	import StatusBadge from '#lib/ui/StatusBadge.svelte';

	let st = $state<SSHStatus | null>(null);
	let unavailable = $state(false);
	let keys = $state('');
	let enabled = $state(false);
	let passwordLogin = $state(false);
	let error = $state('');
	let saved = $state(false);

	$effect(() => {
		api.ssh().then(
			(s) => {
				st = s;
				keys = s.authorizedKeys.trim();
				enabled = s.enabled;
				passwordLogin = s.passwordLogin;
			},
			() => (unavailable = true)
		);
	});

	async function save() {
		error = '';
		saved = false;
		try {
			st = await api.setSSH(enabled, passwordLogin, keys);
			saved = true;
		} catch (e) {
			error = e instanceof Error ? e.message : String(e);
		}
	}

	let host = $derived(typeof location === 'undefined' ? 'freeraid' : location.hostname);
</script>

{#if !unavailable}
	<Card title="SSH">
		<div class="form">
			<div class="row">
				<label class="toggle"><input type="checkbox" bind:checked={enabled} /> SSH 켜기</label>
				{#if st}{#if st.active}<StatusBadge status="ok" label="실행 중" />{:else}<StatusBadge status="unknown" label="꺼짐" />{/if}{/if}
			</div>
			<label class="toggle">
				<input type="checkbox" bind:checked={passwordLogin} disabled={!st?.adminUser} />
				관리자 비밀번호로 SSH 허용
			</label>
			<p class="caption muted">
				{#if st?.adminUser}
					켜면 <code>ssh {st.adminUser}@{host}</code> 로 웹 관리 화면과 같은 비밀번호로 접속하고, 관리 명령은 <code>sudo</code> 로 실행합니다. 같은 내부망에서만 허용됩니다.
				{:else}
					관리자 계정을 만든 뒤에 쓸 수 있습니다.
				{/if}
			</p>
			<p class="caption muted">공개키 (고급): 아래에 넣은 키로는 <code>root</code> 로도 접속됩니다. 보통 내 PC 의 <code>~/.ssh/id_ed25519.pub</code> 내용입니다.</p>
			<textarea bind:value={keys} rows="4" spellcheck="false" placeholder="ssh-ed25519 AAAA… me@laptop" aria-label="공개키 (한 줄에 하나)"></textarea>
			{#if st && st.keys.length}
				<ul class="keys caption">
					{#each st.keys as k (k.fingerprint)}<li><span class="mono">{k.fingerprint}</span> {k.type} {k.comment}</li>{/each}
				</ul>
			{/if}
			{#if error}<p class="caption error" role="alert">{error}</p>{/if}
			{#if saved}<p class="caption ok" role="status">저장했습니다.</p>{/if}
			<div class="actions"><Button onclick={save}>저장</Button></div>
		</div>
	</Card>
{/if}

<style>
	.form {
		display: grid;
		gap: var(--sp-2);
	}

	.row {
		display: flex;
		align-items: center;
		justify-content: space-between;
	}

	.toggle {
		display: flex;
		align-items: center;
		gap: var(--sp-2);
	}

	textarea {
		padding: var(--sp-2);
		border: 1px solid var(--border);
		border-radius: var(--r-control);
		background: var(--surface-2);
		color: var(--text);
		font-family: Consolas, 'Cascadia Mono', Menlo, ui-monospace, monospace; /* Korean Windows fonts draw \ as ₩ */
		font-size: var(--fs-caption);
		resize: vertical;
	}

	.keys {
		display: grid;
		gap: var(--sp-1);
		list-style: none;
		padding: 0;
	}

	.mono,
	code {
		font-family: Consolas, 'Cascadia Mono', Menlo, ui-monospace, monospace; /* Korean Windows fonts draw \ as ₩ */
	}

	.caption {
		font-size: var(--fs-caption);
	}

	.error {
		color: var(--danger);
	}

	.ok {
		color: var(--ok);
	}

	.actions {
		display: flex;
		justify-content: flex-end;
	}
</style>
