// The VM screen (console) on the test VM: the dialog's 새 창 / 새 탭
// buttons, and the screen on a page of its own (/console?vm=…).
// Runs under Node on the Windows host (see e2e-vm-console.sh):
//   node ui-console.mjs <vm address> <folder for pictures> [local web/build] <vm name>
import { spawn } from 'node:child_process';
import fs from 'node:fs';

process.env.NODE_TLS_REJECT_UNAUTHORIZED = '0'; // the VM's own certificate
process.removeAllListeners('warning');
const [ip, out, web, vm] = process.argv.slice(2); // web: a local web/build to show instead of the VM's
const base = `https://${ip}`;
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const ok = (what, good, more = '') => console.log(good ? `   ok: ${what}` : `   FAIL: ${what} ${more}`);

// Chrome normally asks before a page opens a WebSocket to a private address;
// headless has no one to answer, so that check is off here.
const chrome = spawn('C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe', ['--headless=new', '--disable-gpu', '--disable-features=LocalNetworkAccessChecks', '--ignore-certificate-errors', '--lang=ko-KR',
	'--remote-debugging-port=9445', '--user-data-dir=C:\\freeraid-dev\\chrome-ui', '--window-size=1440,2200', 'about:blank'], { stdio: 'ignore' });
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
await send('Network.enable');
ws.addEventListener('message', (e) => {
	const m = JSON.parse(e.data);
	if (m.method === 'Network.webSocketFrameError') console.log('   websocket:', m.params.errorMessage);
});
await send('Runtime.enable');
// The test VM accepts everyone but has no account yet: skip the page that
// asks to make one.
await send('Page.addScriptToEvaluateOnNewDocument', {
	source: `{const real=fetch;window.fetch=async(u,o)=>String(u?.url??u).endsWith('/auth/status')?new Response(JSON.stringify({enabled:true,setupRequired:false,loggedIn:false,trusted:true,username:'admin'}),{headers:{'Content-Type':'application/json'}}):real(u,o)}`
});
// Serve the page files from a local build (API calls still go to the VM).
const served = { local: 0, vm: 0 };
if (web) {
	await send('Fetch.enable', { patterns: [{ urlPattern: `${base}/*` }] });
	ws.addEventListener('message', (e) => {
		const m = JSON.parse(e.data);
		if (m.method !== 'Fetch.requestPaused') return;
		const u = new URL(m.params.request.url);
		const files = [u.pathname, u.pathname + '.html', '/index.html', '/200.html'].map((p) => web + p.replaceAll('/', '\\'));
		const f = u.pathname.startsWith('/api/') ? null : files.find((p) => fs.existsSync(p) && fs.statSync(p).isFile());
		served[f ? 'local' : 'vm']++;
		if (!f) return ws.send(JSON.stringify({ id: ++id, method: 'Fetch.continueRequest', params: { requestId: m.params.requestId } }));
		const type = f.endsWith('.js') ? 'text/javascript' : f.endsWith('.css') ? 'text/css' : f.endsWith('.woff2') ? 'font/woff2' : f.endsWith('.svg') ? 'image/svg+xml' : 'text/html';
		ws.send(JSON.stringify({ id: ++id, method: 'Fetch.fulfillRequest', params: { requestId: m.params.requestId, responseCode: 200, responseHeaders: [{ name: 'Content-Type', value: type }], body: fs.readFileSync(f).toString('base64') } }));
	});
}
const open = async (path) => {
	await send('Page.navigate', { url: base + path });
	await sleep(2500);
};
const shot = async (name) => fs.writeFileSync(`${out}\\${name}.png`, Buffer.from((await send('Page.captureScreenshot', { captureBeyondViewport: true })).data, 'base64'));
const click = (sel, text) => js(`(()=>{const b=[...document.querySelectorAll('${sel}')].find(b=>b.textContent.trim()==='${text}');b?.click();return !!b})()`);
fs.mkdirSync(out, { recursive: true });

await open('/vms');
await sleep(1500);
// Record window.open instead of opening windows headless Chrome cannot show.
await js(`window.__opened=[]; window.open=(u,t,f)=>{window.__opened.push([u,t,f??'']);return null}`);
ok('화면 button', await click('button', '화면'));
await sleep(4000);
const dlg = await js(`(()=>{const d=document.querySelector('dialog[open]');return d?{buttons:[...d.querySelectorAll('button')].map(b=>b.textContent.trim()),status:d.querySelector('[role=status]')?.textContent.trim(),canvas:!!d.querySelector('canvas')}:null})()`);
ok('dialog with 새 창 / 새 탭 / 전체 화면', dlg && ['새 창', '새 탭', '전체 화면'].every((b) => dlg.buttons.includes(b)), JSON.stringify(dlg));
ok('dialog connected', dlg && dlg.status === '' && dlg.canvas, JSON.stringify(dlg));
await shot('console-dialog');
await click('dialog button', '새 창');
await sleep(500);
const opened = await js(`[window.__opened, !!document.querySelector('dialog[open]')]`);
ok('새 창 opens /console and closes the dialog', opened[0][0]?.[0] === `/console?vm=${vm}` && opened[0][0]?.[2].includes('popup') && !opened[1], JSON.stringify(opened));
await click('button', '화면');
await sleep(1500);
await click('dialog button', '새 탭');
await sleep(500);
const tab = await js(`window.__opened[1]`);
ok('새 탭 opens /console in a tab', tab?.[0] === `/console?vm=${vm}` && tab?.[1] === '_blank', JSON.stringify(tab));

await send('Emulation.setDeviceMetricsOverride', { width: 1280, height: 860, deviceScaleFactor: 1, mobile: false });
await open(`/console?vm=${encodeURIComponent(vm)}`);
await sleep(4000);
const pg = await js(`({title:document.title,status:document.querySelector('[role=status]')?.textContent.trim(),canvas:!!document.querySelector('main.standalone canvas'),buttons:[...document.querySelectorAll('button')].map(b=>b.textContent.trim()),nav:!!document.querySelector('nav')})`);
ok('own page: connected, no app shell, no 새 창/닫기', pg.canvas && pg.status === '' && !pg.nav && !pg.buttons.includes('닫기') && !pg.buttons.includes('새 창') && pg.title.startsWith(vm), JSON.stringify(pg));
await shot('console-page');
await open('/console?vm=nope');
await sleep(1500);
const none = await js(`document.querySelector('[role=status]')?.textContent.trim()`);
ok('unknown VM says so', none?.includes('없습니다'), none);
console.log('   ok: shots', JSON.stringify(served));
process.exit(0);
