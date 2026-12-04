// Usage: node scripts/check-overflow.mjs  (local freeraidd on :8087, mock backend, admin set up)
// Reports elements that stick out of their card, and pages that scroll sideways.
// Usage: node scripts/screens-settings.mjs docs/ko/screens/settings  (needs a local freeraidd on :8087 with the mock backend and an admin set up)
// Screenshot every settings section of a local freeraidd (mock backend) with
// Chrome DevTools Protocol. Endpoints only the installed OS serves are
// answered with sample data (labelled in the report).
import { spawn } from 'node:child_process';
import { writeFileSync, mkdirSync } from 'node:fs';

const CH = process.env.HOME + '/.cache/ms-playwright/chromium_headless_shell-1243/chrome-headless-shell-linux64/chrome-headless-shell';
const BASE = 'http://localhost:8087';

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
	'/api/v1/system/network': {
		links: [{ name: 'enp3s0', mac: '00:15:5d:01:02:03', up: true, speedMbps: 1000, addrs: ['192.168.0.23/24'], gateway: '192.168.0.1', config: { mac: '00:15:5d:01:02:03', mode: 'dhcp', address: '', gateway: '', dns: null, mtu: 0 } },
			{ name: 'enp4s0', mac: '00:15:5d:01:02:04', up: true, speedMbps: 2500, addrs: ['192.168.0.23/24'], gateway: '192.168.0.1', config: { mac: '00:15:5d:01:02:04', mode: 'dhcp', address: '', gateway: '', dns: null, mtu: 0 } }],
		dns: ['192.168.0.1']
	},
	'/api/v1/system/network/pending': { deadline: now, secondsLeft: 62 },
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
	'/api/v1/system/domain': { provider: '', domain: '', busy: false },
	'/api/v1/system/ups': { present: true, name: 'American Power Conversion Back-UPS ES 700G FW:871.O4 .I', onBattery: true, charge: 87, runtimeSec: 1800, load: 21, minutes: 5 },
	'/api/v1/system/power-schedule': { supported: true, now: '2026-12-04T18:00:00', off: '23:30', offDays: '', offPaused: false, on: '07:00', onDays: '', onPaused: false, missed: ['패리티 동기화 02:15', '패리티 검사 05:00', '앱 백업 04:00'] },
	'/api/v1/system/wake': { enabled: true, macs: ['00:15:5d:01:02:03', '00:15:5d:01:02:04'] },
	'/api/v1/system/logs': { log: ('2026-12-03T14:26:15+09:00 freeraidd[830]: ' + 'a very long line '.repeat(20) + '\n').repeat(50) },
	'/api/v1/system/github-login': { user: '' },
	'/api/v1/apps/settings': { backup: '0 4 * * 1', keep: 4 }
};


const pages = [
	['/', null], ['/storage', null], ['/shares', null], ['/apps', null], ['/vms', null],
	...['general', 'network', 'security', 'terminal', 'storage', 'apps', 'notify', 'power', 'update', 'backup', 'logs'].map((s) => [`/system#${s}`, null]),
	['/system#storage', `[...document.querySelectorAll('button.link')].find(b=>b.textContent.includes('새 파일 위치'))?.click()`],
	['/system#security', `[...document.querySelectorAll('button')].find(b=>b.textContent.includes('내 인증서 올리기'))?.click()`],
	['/system#security', `[...document.querySelectorAll('button')].find(b=>b.textContent.includes('도메인 연결…'))?.click()`],
	['/system#network', `[...document.querySelectorAll('.seg button')].find(b=>b.textContent==='고정 IP')?.click()`],
	['/system#power', `document.querySelector('[aria-controls=power-menu]').click(); setTimeout(() => [...document.querySelectorAll('.menu button')].find(b=>b.textContent.trim()==='종료')?.click(), 200)`],
	['/apps', `[...document.querySelectorAll('[role=tab]')].find(b=>b.textContent.includes('간단 폼'))?.click()`],
	['/shares', null]
];
const probe = `(() => {
	const out = [];
	if (document.documentElement.scrollWidth > innerWidth + 1) out.push('page scrolls sideways: ' + document.documentElement.scrollWidth + ' > ' + innerWidth);
	for (const card of document.querySelectorAll('.card')) {
		const c = card.getBoundingClientRect();
		if (c.width === 0) continue;
		for (const el of card.querySelectorAll('*')) {
			const r = el.getBoundingClientRect();
			if (r.width === 0 || r.height === 0) continue;
			const st = getComputedStyle(el);
			if (st.position === 'fixed' || st.visibility === 'hidden') continue;
			// inside a scrolling box (tables, logs) is fine
			let p = el.parentElement, scrolls = false;
			while (p && p !== card) { const o = getComputedStyle(p).overflowX; if (o === 'auto' || o === 'scroll' || o === 'hidden') { scrolls = true; break; } p = p.parentElement; }
			if (scrolls) continue;
			if (r.right > c.right + 1 || r.left < c.left - 1) {
				const t = card.querySelector('.card__title')?.textContent.trim();
				out.push((t || 'card') + ': <' + el.tagName.toLowerCase() + (el.className && typeof el.className === 'string' ? '.' + el.className.split(' ')[0] : '') + '> ' + Math.round(r.left) + '..' + Math.round(r.right) + ' vs card ' + Math.round(c.left) + '..' + Math.round(c.right) + ' "' + (el.textContent || el.value || '').trim().slice(0, 30) + '"');
			}
		}
	}
	return [...new Set(out)].slice(0, 12);
})()`;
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

let problems = 0;
for (const width of [1280, 390]) {
	for (const [path, click] of pages) {
		await send('Emulation.setDeviceMetricsOverride', { width, height: 900, deviceScaleFactor: 1, mobile: width < 500 });
		await send('Page.navigate', { url: BASE + path });
		await sleep(300);
		await send('Page.reload', {});
		await sleep(2200);
		if (click) { await send('Runtime.evaluate', { expression: click }); await sleep(700); }
		const res = (await send('Runtime.evaluate', { expression: probe, returnByValue: true })).result.value;
		if (res.length) { problems += res.length; console.log(`✗ ${width} ${path}${click ? ' (+click)' : ''}`); for (const p of res) console.log('    ' + p); }
		else console.log(`✓ ${width} ${path}${click ? ' (+click)' : ''}`);
	}
}
console.log(problems ? `${problems} overflow(s)` : 'no overflow');
ws.close();
proc.kill();
