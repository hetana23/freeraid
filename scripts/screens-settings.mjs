// Usage: node scripts/screens-settings.mjs docs/ko/screens/settings  (needs a local freeraidd on :8087 with the mock backend and an admin set up)
// Screenshot every settings section of a local freeraidd (mock backend) with
// Chrome DevTools Protocol. Endpoints only the installed OS serves are
// answered with sample data (labelled in the report).
import { spawn } from 'node:child_process';
import { writeFileSync, mkdirSync } from 'node:fs';

const CH = process.env.HOME + '/.cache/ms-playwright/chromium_headless_shell-1243/chrome-headless-shell-linux64/chrome-headless-shell';
const BASE = 'http://localhost:8087';
const OUT = process.argv[2];
mkdirSync(OUT, { recursive: true });

const now = new Date().toISOString();
const fakes = {
	'/api/v1/system/settings': { hostname: 'mynas', timezone: 'Asia/Seoul', ntpServers: [], ntpSynced: true, now },
	'/api/v1/system/ssh': { enabled: false, active: false, passwordLogin: false, adminUser: 'admin', keys: [], authorizedKeys: '' },
	'/api/v1/system/update': {
		running: { slot: 'a', version: '0.4.0', serial: 41, state: 'good', triesLeft: 0 },
		other: { slot: 'b', version: '0.3.2', serial: 38, state: 'good', triesLeft: 0 },
		source: 'https://updates.example/freeraid/index.json', disabled: '', checkedAt: now, checkError: '',
		available: { version: '0.4.1', serial: 42, date: now, notes: 'Samba 보안 업데이트, 디스크 화면 개선', security: true },
		staged: false
	},
	'/api/v1/system/tls': { enabled: true, certificate: { fingerprint: 'SHA256:3F:A1:9C:…:7E', names: ['mynas', 'mynas.local'], ips: ['192.168.0.23'], notAfter: '2027-12-01T00:00:00Z' } },
	'/api/v1/system/security': {
		firewall: true, allow: [], httpPort: 80, httpsPort: 443, client: '192.168.0.12',
		defaultAllow: ['10.0.0.0/8', '172.16.0.0/12', '192.168.0.0/16', '169.254.0.0/16', 'fc00::/7', 'fe80::/10'],
		services: [
			{ name: '관리 화면 (HTTPS)', reason: '항상', tcp: [443], udp: null, open: true },
			{ name: '관리 화면 → HTTPS 로 이동', reason: '항상', tcp: [80], udp: null, open: true },
			{ name: '공유 폴더 (SMB)', reason: '공유 3개', tcp: [445], udp: null, open: true },
			{ name: '네트워크에서 이 서버 찾기 (Windows·macOS)', reason: '공유가 있을 때', tcp: [5357], udp: [3702, 5353], open: true },
			{ name: '이름으로 찾기 (LLMNR)', reason: '항상', tcp: [5355], udp: [5355], open: true },
			{ name: 'SSH', reason: '설정 › 터미널에서 꺼짐', tcp: [22], udp: null, open: false },
			{ name: 'home-assistant', reason: 'host 네트워크 앱', tcp: [8123], udp: null, open: true },
			{ name: 'jellyfin', reason: '앱 포트 (컨테이너로 전달)', tcp: [8096], udp: null, open: true, forwarded: true }
		]
	},
	'/api/v1/system/github-login': { user: '' },
	'/api/v1/apps/settings': { backup: '0 4 * * 1', keep: 4 },
	'/api/v1/system/network': {
		links: [{ name: 'enp3s0', mac: '00:15:5d:01:02:03', up: true, speedMbps: 1000, addrs: ['192.168.0.23/24'], gateway: '192.168.0.1', config: { mac: '00:15:5d:01:02:03', mode: 'dhcp', address: '', gateway: '', dns: null, mtu: 0 } }],
		dns: ['192.168.0.1']
	},
	'/api/v1/system/network/pending': { deadline: now, secondsLeft: 62 }
};

const shots = [
	['01-general', 'general'],
	['02-network', 'network'],
	['02b-network-static', 'network', `[...document.querySelectorAll('.seg button')].find(b=>b.textContent==='고정 IP')?.click()`],
	['02c-network-apply', 'network', `(async()=>{[...document.querySelectorAll('.seg button')].find(b=>b.textContent==='고정 IP')?.click(); await new Promise(r=>setTimeout(r,200)); const i=document.querySelector('input[inputmode=decimal]'); i.value='192.168.0.50'; i.dispatchEvent(new Event('input',{bubbles:true})); await new Promise(r=>setTimeout(r,200)); [...document.querySelectorAll('button')].find(b=>b.textContent.includes('적용…'))?.click();})()`],
	['02d-confirm-page', '__confirm'],
	['03-security', 'security'],
	['03b-security-upload', 'security', `[...document.querySelectorAll('button')].find(b=>b.textContent.includes('내 인증서 올리기'))?.click()`],
	['04-terminal', 'terminal'],
	['05-storage', 'storage'],
	['06-storage-advanced', 'storage', `[...document.querySelectorAll('button.link')].find(b=>b.textContent.includes('새 파일 위치'))?.click()`],
	['07-storage-edited', 'storage', `(()=>{const b=[...document.querySelectorAll('.seg button')].find(b=>b.textContent==='매주'); b?.click();})()`],
	['08-apps', 'apps'],
	['09-notify', 'notify'],
	['10-power', 'power'],
	['11-power-confirm', 'power', `document.querySelector('[aria-controls=power-menu]').click(); setTimeout(() => [...document.querySelectorAll('.menu button')].find(b=>b.textContent.trim()==='종료')?.click(), 200)`],
	['12-update', 'update'],
	['13-backup', 'backup'],
	['14-mobile-storage', 'storage', null, 390],
	['15-mobile-network', 'network', null, 390]
];

const proc = spawn(CH, ['--no-sandbox', '--hide-scrollbars', '--lang=ko-KR', '--remote-debugging-port=9333', 'about:blank'], { stdio: 'ignore' });
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
let ws;
for (let i = 0; i < 50; i++) {
	try {
		const list = await (await fetch('http://127.0.0.1:9333/json')).json();
		const page = list.find((t) => t.type === 'page');
		ws = new WebSocket(page.webSocketDebuggerUrl);
		break;
	} catch {
		await sleep(200);
	}
}
await new Promise((r) => (ws.onopen = r));
let id = 0;
const pending = new Map();
ws.onmessage = async (ev) => {
	const m = JSON.parse(ev.data);
	if (m.id && pending.has(m.id)) {
		pending.get(m.id)(m.result);
		pending.delete(m.id);
	} else if (m.method === 'Fetch.requestPaused' && m.params.responseStatusCode !== undefined) {
		// Response stage: /api/v1/system — sample host name instead of this PC's.
		const got = await send('Fetch.getResponseBody', { requestId: m.params.requestId });
		const j = JSON.parse(got.base64Encoded ? Buffer.from(got.body, 'base64').toString() : got.body);
		j.hostname = 'mynas';
		send('Fetch.fulfillRequest', {
			requestId: m.params.requestId, responseCode: 200,
			responseHeaders: [{ name: 'Content-Type', value: 'application/json' }],
			body: Buffer.from(JSON.stringify(j)).toString('base64')
		});
	} else if (m.method === 'Fetch.requestPaused') {
		const path = new URL(m.params.request.url).pathname;
		const body = fakes[path];
		if (body && m.params.request.method === 'GET') {
			send('Fetch.fulfillRequest', {
				requestId: m.params.requestId, responseCode: 200,
				responseHeaders: [{ name: 'Content-Type', value: 'application/json' }],
				body: Buffer.from(JSON.stringify(body)).toString('base64')
			});
		} else send('Fetch.continueRequest', { requestId: m.params.requestId });
	}
};
const send = (method, params = {}) => new Promise((r) => { const i = ++id; pending.set(i, r); ws.send(JSON.stringify({ id: i, method, params })); });

await send('Page.enable');
await send('Runtime.enable');
await send('Fetch.enable', { patterns: [{ urlPattern: '*/api/v1/system', requestStage: 'Response' }, { urlPattern: '*/api/v1/*' }] });
await send('Emulation.setLocaleOverride', { locale: 'ko-KR' });
for (const [name, sec, click, width = 1280] of shots) {
	await send('Emulation.setDeviceMetricsOverride', { width, height: 900, deviceScaleFactor: 1, mobile: width < 500 });
	await send('Page.navigate', { url: sec === '__confirm' ? `${BASE}/confirm?token=abc` : `${BASE}/system#${sec}` });
	await sleep(400);
	await send('Page.reload', {}); // hash-only navigation keeps the old page
	await sleep(2500);
	if (click) {
		await send('Runtime.evaluate', { expression: click });
		await sleep(800);
	}
	const h = (await send('Runtime.evaluate', { expression: 'document.documentElement.scrollHeight', returnByValue: true })).result.value;
	await send('Emulation.setDeviceMetricsOverride', { width, height: Math.max(700, Math.min(h, 2400)), deviceScaleFactor: 1, mobile: width < 500 });
	await sleep(500);
	const shot = await send('Page.captureScreenshot', { format: 'png' });
	writeFileSync(`${OUT}/${name}.png`, Buffer.from(shot.data, 'base64'));
	console.log(name, h);
}
ws.close();
proc.kill();
