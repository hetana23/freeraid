// Clicks through the Docker pages of the test VM in a real browser: installs
// apps from the store with the defaults, opens them, edits and deletes them.
// Runs under Node on the Windows host (see e2e-docker-ui.sh):
//   node ui-docker.mjs <vm address> <folder for pictures> <app> [app...]
import { spawn } from 'node:child_process';
import fs from 'node:fs';

process.env.NODE_TLS_REJECT_UNAUTHORIZED = '0'; // the VM's own certificate
process.removeAllListeners('warning');
const [ip, out, ...names] = process.argv.slice(2);
const base = `https://${ip}`;
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const ok = (what, good, more = '') => console.log(good ? `   ok: ${what}` : `   FAIL: ${what} ${more}`);

const chrome = spawn('C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe', ['--headless=new', '--disable-gpu', '--ignore-certificate-errors', '--lang=ko-KR',
	'--remote-debugging-port=9445', '--user-data-dir=C:\\freeraid-dev\\chrome-ui', '--window-size=1440,900', 'about:blank'], { stdio: 'ignore' });
process.on('exit', () => chrome.kill());
let page;
for (let i = 0; i < 100 && !page; i++) {
	await sleep(200);
	page = await fetch('http://127.0.0.1:9445/json').then((r) => r.json()).then((l) => l.find((t) => t.type === 'page'), () => null);
}
const ws = new WebSocket(page.webSocketDebuggerUrl);
await new Promise((r) => (ws.onopen = r));
let id = 0;
const waiting = {};
ws.onmessage = (e) => {
	const m = JSON.parse(e.data);
	waiting[m.id]?.(m.result);
	if (m.method === 'Runtime.exceptionThrown') console.log('   FAIL: page error', m.params.exceptionDetails.exception?.description ?? m.params.exceptionDetails.text);
};
const send = (method, params = {}) => new Promise((r) => {
	waiting[++id] = r;
	ws.send(JSON.stringify({ id, method, params }));
});
const js = async (expression) => (await send('Runtime.evaluate', { expression, awaitPromise: true, returnByValue: true })).result?.value;
await send('Page.enable');
await send('Runtime.enable');
// The test VM accepts everyone but has no account yet: skip the page that
// asks to make one.
await send('Page.addScriptToEvaluateOnNewDocument', {
	source: `{const real=fetch;window.fetch=async(u,o)=>String(u?.url??u).endsWith('/auth/status')?new Response(JSON.stringify({enabled:true,setupRequired:false,loggedIn:false,trusted:true,username:'admin'}),{headers:{'Content-Type':'application/json'}}):real(u,o)}`
});
const open = async (path) => {
	await send('Page.navigate', { url: base + path });
	await sleep(2500);
};
const shot = async (name) => fs.writeFileSync(`${out}\\${name}.png`, Buffer.from((await send('Page.captureScreenshot')).data, 'base64'));
// until: wait for a JS condition on the page.
const until = async (cond, seconds = 20) => {
	for (let i = 0; i < seconds * 2; i++) {
		if (await js(`!!(${cond})`)) return true;
		await sleep(500);
	}
	return false;
};
const button = (text) => `[...(document.querySelector('dialog[open]')??document.querySelector('main')).querySelectorAll('button')].find(b=>b.textContent.trim()==='${text}'&&!b.disabled)`;
const press = async (text) => (await until(button(text), 15)) && (await js(`${button(text)}.click(),true`));
const menu = async (app, text) => {
	await js(`[...document.querySelectorAll('.id')].find(b=>b.querySelector('strong').textContent==='${app}').click()`);
	await sleep(300);
	return js(`(()=>{const b=[...document.querySelectorAll('.menu button')].find(b=>b.textContent.trim()==='${text}'&&!b.disabled);b?.click();return !!b})()`);
};
const list = () => fetch(`${base}/api/v1/apps`).then((r) => r.json());
const state = async (name, want, minutes = 12) => {
	let a;
	for (let i = 0; i < minutes * 20; i++) {
		a = (await list().catch(() => [])).find((x) => x.name === name);
		if (want === 'gone' ? !a : a?.state === want && !a.op) return a ?? true;
		if (a?.state === 'error') break;
		await sleep(3000);
	}
	console.log(`   FAIL: ${name} is not ${want}: ${a?.state} ${a?.op ?? ''} ${a?.error ?? ''}`);
	return null;
};
// The app's web page, as 열기 opens it.
const answers = async (a) => {
	let last = '';
	for (let i = 0; i < 40; i++) {
		try {
			const r = await fetch(`${a.webTls ? 'https' : 'http'}://${ip}:${a.webPort}/`, { redirect: 'manual', signal: AbortSignal.timeout(5000) });
			last = `${a.webTls ? 'https' : 'http'} ${a.webPort}: ${r.status}`;
			if (r.status < 400) return [true, last];
		} catch (e) {
			last = `${a.webPort}: ${e.cause?.code ?? e.message}`;
		}
		await sleep(3000);
	}
	return [false, last];
};
// Submit the form, agreeing to warnings when there are any.
const submit = async (text) => {
	await press(text);
	if (!(await until(`location.pathname==='/apps'||document.querySelector('.warnbox,.error')`, 30))) return 'no answer';
	if (await js(`!!document.querySelector('.warnbox')`)) {
		console.log('   asks:', await js(`document.querySelector('.warnbox ul').textContent`));
		await js(`document.querySelector('.warnbox input').click()`);
		await press(text);
		await until(`location.pathname==='/apps'||document.querySelector('.error')`, 30);
	}
	return (await js(`location.pathname`)) === '/apps' ? '' : (await js(`document.querySelector('.error')?.textContent`)) ?? 'still on the form';
};

const first = names[0];
for (const name of names) {
	console.log(`== ${name}`);
	await open('/apps/store');
	await until(`document.querySelector('.card')`, 40);
	if (name === first) await shot('store');
	// As a user: type the name, click the card.
	await js(`(()=>{const i=document.querySelector('input[type=search]');i.value=${JSON.stringify(name)};i.dispatchEvent(new Event('input',{bubbles:true}))})()`);
	const card = `document.querySelector('.card[href="/apps/new?app=${name}"]')`;
	ok('found in the store', await until(card));
	await js(`${card}?.click()`);
	ok('its page opens', await until(`document.querySelector('#name')?.value`));
	await js(`document.querySelectorAll('input[placeholder="꼭 채워야 합니다"]').forEach(i=>{i.value='Test-'+Math.random().toString(36).slice(2);i.dispatchEvent(new Event('input',{bubbles:true}))})`);
	await shot(`install-${name}`);
	if (name === 'jellyfin') {
		await press('Compose');
		await until(`document.querySelector('textarea')?.value.includes(':8096"')`);
		await js(`(()=>{const t=document.querySelector('textarea');t.value=t.value.replace(/\\d+:8096/,'8196:8096');t.dispatchEvent(new Event('input',{bubbles:true}))})()`);
		await press('UI 설정');
		ok('compose and back: the port is in the form', await until(`[...document.querySelectorAll('input')].some(i=>i.value==='8196')`));
	}
	const problem = await submit('설치');
	ok('install starts', !problem, problem);
	const a = !problem && (await state(name, 'running'));
	if (a) {
		if (a.webPort) {
			const [good, what] = await answers(a);
			ok(`its web page answers (${what})`, good);
		}
		const again = await state(name, 'running', 1);
		ok('keeps running', !!again);
	}
	if (name === first && a) {
		await open('/apps');
		await until(`document.querySelector('.id')`);
		ok('terminal opens', (await menu(name, '터미널')) && (await until(`document.querySelector('.xterm-rows')?.textContent.includes('#')`)));
		await shot('terminal');
		await press('닫기');
		ok('logs open', (await menu(name, '로그')) && (await until(`document.querySelector('dialog pre')?.textContent.length>50`)));
		await press('닫기');
	}
	if (name === 'syncthing' && a) {
		for (const [label, value] of [['the NAS network', 'host'], ['its own network', '']]) {
			await open(`/apps/new?edit=${name}`);
			await until(`document.querySelector('#net')`);
			await js(`(()=>{const s=document.querySelector('#net');s.value='${value}';s.dispatchEvent(new Event('change',{bubbles:true}))})()`);
			const p = await submit('저장');
			const b = !p && (await state(name, 'running', 4));
			const [good, what] = b ? await answers(b) : [false, p];
			ok(`switched to ${label} (${what})`, good && !!b.host === !!value);
		}
	}
	if (name !== first) {
		await open('/apps');
		await until(`document.querySelector('.id')`);
		if (name === names[1]) await shot('apps');
		await menu(name, '지우기');
		await until(`document.querySelector('dialog input')`);
		await js(`document.querySelector('dialog input').click()`);
		await press('지우기');
		ok('deleted', await state(name, 'gone', 3));
		await fetch(`${base}/api/v1/system/docker-prune`, { method: 'POST' });
	}
}
console.log('== Docker settings');
await open('/apps/settings');
await until(`document.querySelector('[role=switch]')`);
await js(`document.querySelector('[aria-label="Docker 사용"]').click()`);
await until(`document.querySelector('dialog[open]')`);
await press('끄기');
ok('off: the app stops', await state(first, 'stopped', 2));
await open('/apps');
ok('the list says why', await until(`document.querySelector('main').textContent.includes('Docker 가 꺼져')`));
await open('/apps/settings');
await until(`document.querySelector('[role=switch]')`);
await js(`document.querySelector('[aria-label="Docker 사용"]').click()`);
ok('on: the app is back', await state(first, 'running', 3));
await until(`document.querySelector('.bar')`);
await shot('settings');
process.exit();
