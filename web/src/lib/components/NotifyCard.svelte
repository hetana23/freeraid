<script lang="ts">
	// Where to send alerts (disk missing, sync failed, ...): email, Telegram,
	// Discord. Secrets come back masked (********) and stay unchanged
	// unless retyped.
	import { api, type NotifyChannel, type NotifyDelivery, type NotifySettings, type NotifyType } from '#lib/api.ts';
	import Card from '#lib/ui/Card.svelte';
	import Button from '#lib/ui/Button.svelte';
	import StatusBadge from '#lib/ui/StatusBadge.svelte';

	let settings = $state<NotifySettings | null>(null);
	let deliveries = $state<NotifyDelivery[]>([]);
	let unavailable = $state(false);
	let error = $state('');
	let notice = $state('');

	async function load() {
		try {
			const r = await api.notifySettings();
			settings = r.settings;
			deliveries = r.deliveries;
		} catch {
			unavailable = true;
		}
	}
	$effect(() => {
		load();
	});

	const typeLabel: Record<NotifyType, string> = { email: '메일', telegram: '텔레그램', discord: '디스코드', pushover: 'Pushover', gotify: 'Gotify', webhook: '웹훅' };
	const levelLabel = { info: '모든 알림 (완료 소식 포함)', warning: '경고 이상 (권장)', error: '오류만' };

	// New channel form.
	let adding = $state<NotifyType | ''>('');
	let draft = $state<NotifyChannel>(blank('email'));
	let emailTo = $state('');
	function blank(type: NotifyType): NotifyChannel {
		const c: NotifyChannel = { name: typeLabel[type], type, enabled: true };
		if (type === 'email') c.email = { host: '', port: 587, security: 'starttls', username: '', password: '', from: '', to: [] };
		if (type === 'telegram') c.telegram = { token: '', chatId: '' };
		if (type === 'discord') c.discord = { webhook: '' };
		if (type === 'webhook') c.webhook = { url: '' };
		if (type === 'gotify') c.gotify = { server: '', token: '' };
		if (type === 'pushover') c.pushover = { user: '', token: '' };
		return c;
	}
	function startAdd(t: NotifyType) {
		adding = t;
		draft = blank(t);
		emailTo = '';
		error = notice = '';
	}
	function prepared(): NotifyChannel {
		const c = $state.snapshot(draft) as NotifyChannel;
		if (c.email) c.email.to = emailTo.split(/[\s,]+/).filter(Boolean);
		return c;
	}

	async function save(next: NotifySettings, done: string) {
		error = notice = '';
		try {
			await api.setNotifySettings(next);
			notice = done;
			await load();
			return true;
		} catch (e) {
			error = e instanceof Error ? e.message : String(e);
			return false;
		}
	}
	async function add() {
		if (!settings) return;
		if (await save({ ...settings, channels: [...settings.channels, prepared()] }, '알림을 추가했습니다. "테스트" 로 확인해 보세요.')) adding = '';
	}
	async function test(c: NotifyChannel) {
		error = notice = '';
		try {
			await api.testNotify(c);
			notice = `${c.name}: 테스트 알림을 보냈습니다. 도착했는지 확인하세요.`;
		} catch (e) {
			error = `${c.name}: ${e instanceof Error ? e.message : String(e)}`;
		}
		await load();
	}
	function toggle(c: NotifyChannel) {
		if (!settings) return;
		save({ ...settings, channels: settings.channels.map((x) => (x.name === c.name ? { ...x, enabled: !x.enabled } : x)) }, '저장했습니다.');
	}
	function remove(c: NotifyChannel) {
		if (!settings || !confirm(`알림 "${c.name}" 을(를) 지울까요?`)) return;
		save({ ...settings, channels: settings.channels.filter((x) => x.name !== c.name) }, '지웠습니다.');
	}
	const lastOf = (name: string) => deliveries.find((d) => d.channel === name);
</script>

{#if !unavailable && settings}
	<Card title="알림">
		<div class="body">
			<p class="caption muted">디스크가 없어지거나 동기화가 실패하면 알려줍니다. 휴대폰으로 받으려면 텔레그램이 가장 간단합니다.</p>
			<label class="row">
				<span class="caption">받을 알림</span>
				<select value={settings.minLevel} onchange={(e) => settings && save({ ...settings, minLevel: e.currentTarget.value as NotifySettings['minLevel'] }, '저장했습니다.')}>
					{#each Object.entries(levelLabel) as [v, l] (v)}<option value={v}>{l}</option>{/each}
				</select>
			</label>

			{#each settings.channels as c (c.name)}
				{@const last = lastOf(c.name)}
				<div class="channel">
					<div>
						<strong>{c.name}</strong>{#if c.name !== typeLabel[c.type]} <span class="caption muted">{typeLabel[c.type]}</span>{/if}
						{#if last}
							<div class="caption">{#if last.error}<span class="err">마지막 전송 실패: {last.error}</span>{:else}<span class="muted">마지막 전송 성공 {new Date(last.time).toLocaleString('ko-KR')}</span>{/if}</div>
						{/if}
					</div>
					<div class="actions">
						{#if c.enabled}<StatusBadge status="ok" label="켜짐" />{:else}<StatusBadge status="unknown" label="꺼짐" />{/if}
						<Button onclick={() => toggle(c)}>{c.enabled ? '끄기' : '켜기'}</Button>
						<Button onclick={() => test(c)}>테스트</Button>
						<Button variant="danger" onclick={() => remove(c)}>지우기</Button>
					</div>
				</div>
			{/each}

			{#if adding}
				<form class="form" onsubmit={(e) => { e.preventDefault(); add(); }}>
					<strong class="caption">{typeLabel[adding]} 알림 추가</strong>
					<input bind:value={draft.name} placeholder="이름" aria-label="알림 이름" maxlength="40" />
					{#if draft.telegram}
						<input bind:value={draft.telegram.token} placeholder="봇 토큰 (BotFather 가 알려준 123456:ABC…)" aria-label="봇 토큰" />
						<input bind:value={draft.telegram.chatId} placeholder="채팅 ID (봇에게 말을 건 뒤 확인)" aria-label="채팅 ID" />
					{:else if draft.discord}
						<input bind:value={draft.discord.webhook} placeholder="웹훅 주소 (채널 설정 → 연동 → 웹후크)" aria-label="웹훅 주소" />
					{:else if draft.webhook}
						<input bind:value={draft.webhook.url} placeholder="주소 (Home Assistant·n8n 등) — JSON 으로 보냅니다" aria-label="웹훅 주소" spellcheck="false" />
						<p class="caption muted">보내는 내용: {'{"host", "title", "message", "level", "time", "id"}'}</p>
					{:else if draft.gotify}
						<input bind:value={draft.gotify.server} placeholder="Gotify 서버 주소 (https://gotify.example.com)" aria-label="Gotify 서버" spellcheck="false" />
						<input bind:value={draft.gotify.token} placeholder="앱 토큰 (Gotify → Apps → 만들기)" aria-label="앱 토큰" autocomplete="off" />
					{:else if draft.pushover}
						<input bind:value={draft.pushover.user} placeholder="사용자 키 (Pushover 첫 화면의 Your User Key)" aria-label="사용자 키" autocomplete="off" />
						<input bind:value={draft.pushover.token} placeholder="앱 토큰 (Create an Application 으로 만든 것)" aria-label="앱 토큰" autocomplete="off" />
					{:else if draft.email}
						<div class="grid2">
							<input bind:value={draft.email.host} placeholder="SMTP 서버 (smtp.gmail.com)" aria-label="SMTP 서버" />
							<select bind:value={draft.email.security} aria-label="보안">
								<option value="starttls">STARTTLS (587)</option>
								<option value="tls">TLS (465)</option>
								<option value="none">없음 (25, 내부망 전용)</option>
							</select>
						</div>
						<input bind:value={draft.email.username} placeholder="로그인 아이디" aria-label="SMTP 아이디" autocomplete="off" />
						<input type="password" bind:value={draft.email.password} placeholder="비밀번호 (Gmail 은 앱 비밀번호)" aria-label="SMTP 비밀번호" autocomplete="new-password" />
						<input bind:value={draft.email.from} placeholder="보내는 주소" aria-label="보내는 주소" />
						<input bind:value={emailTo} placeholder="받는 주소 (여러 개는 쉼표)" aria-label="받는 주소" />
					{/if}
					<div class="actions">
						<Button onclick={() => test(prepared())}>저장 전 테스트</Button>
						<Button onclick={() => (adding = '')}>취소</Button>
						<Button variant="primary" type="submit">추가</Button>
					</div>
				</form>
			{:else}
				<div class="actions start">
					{#each Object.entries(typeLabel) as [t, l] (t)}<Button onclick={() => startAdd(t as NotifyType)}>+ {l}</Button>{/each}
				</div>
			{/if}
			{#if error}<p class="caption err" role="alert">{error}</p>{/if}
			{#if notice}<p class="caption ok" role="status">{notice}</p>{/if}
		</div>
	</Card>
{/if}

<style>
	.body,
	.form {
		display: grid;
		gap: var(--sp-2);
	}

	.row {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: var(--sp-2);
	}

	.channel {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: var(--sp-2);
		padding: var(--sp-2) 0;
		border-top: 1px solid var(--border);
	}

	.grid2 {
		display: grid;
		grid-template-columns: 1fr auto;
		gap: var(--sp-2);
	}

	.actions {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		justify-content: flex-end;
		gap: var(--sp-2);
	}

	.actions.start {
		justify-content: flex-start;
	}

	input,
	select {
		height: var(--control-h);
		padding: 0 var(--sp-2);
		border: 1px solid var(--border);
		border-radius: var(--r-control);
		background: var(--surface-2);
		color: var(--text);
		font: inherit;
		min-width: 0;
	}

	.caption {
		font-size: var(--fs-caption);
	}

	.err {
		color: var(--danger);
	}

	.ok {
		color: var(--ok);
	}
</style>
