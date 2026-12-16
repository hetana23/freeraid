// Unraid Docker templates (the XML files of Community Applications and
// /boot/config/plugins/dockerMan/templates-user) into the app form, so an
// app set up on Unraid installs the same way here.
import { emptyApp, type SimpleApp } from './compose.ts';

export interface Imported {
	app: SimpleApp;
	name: string; // the template's Name
	notes: string[]; // what could not be carried over
}

const decode = (s: string) =>
	s.replace(/<!\[CDATA\[([\s\S]*?)\]\]>/g, '$1')
		.replace(/&lt;/g, '<').replace(/&gt;/g, '>').replace(/&quot;/g, '"').replace(/&apos;/g, "'").replace(/&#(\d+);/g, (_, n) => String.fromCharCode(Number(n)))
		.replace(/&amp;/g, '&');

function attrs(text: string): Record<string, string> {
	const out: Record<string, string> = {};
	for (const m of text.matchAll(/([\w:-]+)\s*=\s*"([^"]*)"/g)) out[m[1]] = decode(m[2]);
	return out;
}

// appFolder: Unraid keeps app folders in /mnt/user/appdata/<app>; here each
// app has its own folder, written ./ in the compose file.
export function appFolder(host: string, name: string): string {
	const m = host.match(/^\/mnt\/(?:user|cache|[\w-]+)\/appdata\/([^/]+)(\/.*)?$/);
	if (!m) return host;
	const rest = (m[2] ?? '').replace(/^\//, '');
	return m[1].toLowerCase() === name.toLowerCase() || !rest ? `./${rest || 'config'}`.replace(/\/$/, '') : `./${m[1]}/${rest}`;
}

export function fromUnraidTemplate(xml: string): Imported {
	if (!/<Container[\s>]/.test(xml)) throw new Error('Unraid 템플릿(XML)이 아닙니다. <Container> 로 시작하는 파일을 고르세요.');
	const tag = (t: string) => {
		const m = xml.match(new RegExp(`<${t}(?:\\s[^>]*)?>([\\s\\S]*?)</${t}>`));
		return m ? decode(m[1]).trim() : '';
	};
	const name = tag('Name');
	const notes: string[] = [];
	const a: SimpleApp = { ...emptyApp(), name: name.toLowerCase().replace(/[^a-z0-9-]+/g, '-').replace(/^-+|-+$/g, '') || 'app', image: tag('Repository') };
	if (!a.image) throw new Error('템플릿에 이미지(Repository)가 없습니다.');
	const net = (tag('Network') || tag('Mode')).toLowerCase(); // version 1: <Networking><Mode>
	if (net === 'host') a.network = 'host';
	else if (net.startsWith('container:')) a.network = net;
	else if (net === 'br0' || net === 'eth0' || net.startsWith('br0.')) {
		a.network = 'lan';
		a.ip = tag('MyIP');
	} else if (net && net !== 'bridge') notes.push(`네트워크 ${tag('Network')} 는 앱 전용 네트워크로 바꿨습니다`);
	a.privileged = tag('Privileged') === 'true';
	const web = tag('WebUI');
	if (web) a.webui = web;
	if (a.webui) a.https = /^https:/i.test(a.webui);
	if (tag('CPUset')) a.cpuset = tag('CPUset');
	const extra = tag('ExtraParams');
	const mem = extra.match(/--memory(?:=|\s+)(\S+)/);
	if (mem) a.memLimit = mem[1];
	const shm = extra.match(/--shm-size(?:=|\s+)(\S+)/);
	if (shm) a.shmSize = shm[1];
	const host = extra.match(/--hostname(?:=|\s+)(\S+)/);
	if (host) a.hostname = host[1];
	for (const m of extra.matchAll(/--cap-add(?:=|\s+)(\S+)/g)) a.capAdd.push(m[1]);
	for (const m of extra.matchAll(/--security-opt(?:=|\s+)(\S+)/g)) a.security.push(m[1]);
	for (const m of extra.matchAll(/--device(?:=|\s+)(\S+)/g)) a.devices.push(m[1]);
	const left = extra.replace(/--(memory|shm-size|hostname|cap-add|security-opt|device)(?:=|\s+)\S+/g, '').replace(/--restart(?:=|\s+)\S+/g, '').trim();
	if (left) notes.push(`추가 매개변수 "${left}" 는 옮기지 못했습니다 — 필요하면 compose 로 편집하세요`);

	for (const m of xml.matchAll(/<Config\b([^>]*?)(?:\/>|>([\s\S]*?)<\/Config>)/g)) {
		const at = attrs(m[1]);
		const value = decode(m[2] ?? '').trim() || at.Default?.split('|')[0] || '';
		const target = at.Target ?? '';
		switch (at.Type) {
			case 'Port':
				if (!target) break;
				a.ports.push({ host: value || target, container: target, proto: at.Mode === 'udp' ? 'udp' : 'tcp' });
				break;
			case 'Path':
				if (!target) break;
				if (!value) {
					notes.push(`폴더 ${at.Name || target} 는 NAS 쪽 경로가 비어 있어 뺐습니다`);
					break;
				}
				a.folders.push({ host: appFolder(value, name), container: target, readOnly: /^ro/.test(at.Mode ?? '') });
				break;
			case 'Variable':
				if (target) a.env.push({ name: target, value });
				break;
			case 'Device':
				if (value || target) a.devices.push(value || target);
				break;
		}
	}
	// Older templates (version 1): <Networking><Publish><Port>, <Data><Volume>, <Environment><Variable>.
	for (const m of xml.matchAll(/<Port>([\s\S]*?)<\/Port>/g)) {
		const p = (t: string) => decode(m[1].match(new RegExp(`<${t}>([\\s\\S]*?)</${t}>`))?.[1] ?? '').trim();
		if (p('ContainerPort')) a.ports.push({ host: p('HostPort') || p('ContainerPort'), container: p('ContainerPort'), proto: p('Protocol') === 'udp' ? 'udp' : 'tcp' });
	}
	for (const m of xml.matchAll(/<Volume>([\s\S]*?)<\/Volume>/g)) {
		const p = (t: string) => decode(m[1].match(new RegExp(`<${t}>([\\s\\S]*?)</${t}>`))?.[1] ?? '').trim();
		if (p('ContainerDir') && p('HostDir')) a.folders.push({ host: appFolder(p('HostDir'), name), container: p('ContainerDir'), readOnly: p('Mode') === 'ro' });
	}
	for (const m of xml.matchAll(/<Variable>([\s\S]*?)<\/Variable>/g)) {
		const p = (t: string) => decode(m[1].match(new RegExp(`<${t}>([\\s\\S]*?)</${t}>`))?.[1] ?? '').trim();
		if (p('Name') && !a.env.some((e) => e.name === p('Name'))) a.env.push({ name: p('Name'), value: p('Value') });
	}
	if (a.network === 'host' || a.network === 'lan') for (const p of a.ports) p.host = p.container;
	return { app: a, name, notes };
}
