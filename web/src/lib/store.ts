// The app store: LinuxServer's list in Korean, its groups, its icons, and how
// an entry becomes the app form.
import type { StoreApp } from './api.ts';
import { emptyApp, type EnvRow, type FolderRow, type PortRow, type SimpleApp } from './compose.ts';
import names from './store-names.json' with { type: 'json' }; // name → [title, what it does, icon]

const known = names as unknown as Record<string, [string, string, string]>;
const icons = 'https://raw.githubusercontent.com/linuxserver/docker-templates/master/linuxserver.io/img/';

// What most people look for, before the list's own order.
export const featured = ['jellyfin', 'plex', 'nextcloud', 'homeassistant', 'syncthing', 'qbittorrent', 'transmission', 'obsidian', 'calibre-web', 'duplicati', 'wireguard', 'speedtest-tracker', 'heimdall', 'code-server', 'firefox', 'mariadb'];

export const title = (name: string) => known[name]?.[0] ?? name;
// New apps in the list have no Korean text yet: the list's own first sentence.
export const about = (a: StoreApp) => known[a.name]?.[1] ?? plain(a.description).split(/(?<=\.)\s/)[0];
export const plain = (s: string) => s.replace(/\[([^\]]+)\](\([^)]*\))?/g, '$1').replace(/[`*]/g, '');

// iconOf: the icon for an image, "" when there is none.
export function iconOf(image: string): string {
	const name = image.split('@')[0].split('/').at(-1)!.split(':')[0];
	const f = known[name]?.[2];
	return !f ? '' : f.startsWith('https:') ? f : icons + f;
}

export const groups: [string, string[]][] = [
	['게임', ['Games']],
	['브라우저', ['Web Browser']],
	['미디어', ['Media Servers', 'Media Management', 'Media Tools', 'Media Requesters', 'Music', 'Audiobooks', 'Audio Processing', 'Video Editor']],
	['다운로드', ['Downloaders', 'Indexers']],
	['클라우드, 백업', ['Cloud', 'Backup', 'File Sharing', 'Storage', 'FTP']],
	['사진, 그림', ['Photos', 'Image Editor', '3D Modeling', '3D Printing']],
	['문서, 책', ['Books', 'Documents', 'Content Management', 'RSS']],
	['스마트홈, 생활', ['Home Automation', 'Family', 'Recipes', 'Finance']],
	['네트워크, 보안', ['Network', 'DNS', 'VPN', 'Reverse Proxy', 'Security', 'Password Manager', 'Monitoring']],
	['채팅, 메일', ['Chat', 'IRC', 'Social', 'Email']],
	['개발, 관리', ['Programming', 'Databases', 'Administration', 'Docker', 'Remote Desktop', 'Web Tools']],
	['기타', []]
];

// groupOf: by the list's first category that has a group.
export function groupOf(a: StoreApp): string {
	for (const c of (a.category ?? '').split(',').map((s) => s.trim())) {
		const g = groups.find(([, l]) => l.includes(c));
		if (g) return g[0];
	}
	return '기타';
}

// What the form shows about a row besides its values.
export interface Hint {
	desc?: string;
	main?: boolean; // shown without 고급 보기
	known?: boolean; // the container side is given
}
export interface FormApp extends SimpleApp {
	ports: (PortRow & Hint)[];
	folders: (FolderRow & Hint)[];
	env: (EnvRow & Hint & { need?: boolean })[];
}

// freePort: the wanted port, or the next one no app uses. The low ports
// belong to the NAS itself.
export function freePort(want: string, used: number[]): string {
	let n = Number(want);
	if (!Number.isInteger(n)) return want; // a range
	if (n < 1024) n = n === 443 ? 8443 : 8000 + n;
	while (used.includes(n)) n++;
	return String(n);
}

// Folders with the user's own files: without one they would stay inside the
// container and vanish with the next update.
const files = /^\/(downloads|data|media|movies|tv|music|books|comics|photos|pictures|files|sync|recordings)\b/;
const secret = /PASS|SECRET|TOKEN|KEY/;
// Words a user does not need to see: freeRaid fills these in.
export const auto: Record<string, string> = { PUID: '${PUID}', PGID: '${PGID}', TZ: '${TZ}' };

// fromStore fills the form for an app of the list.
export function fromStore(a: StoreApp, used: number[]): FormApp {
	const c = a.config ?? {};
	const taken = [...used];
	const f: FormApp = { ...emptyApp(), image: `lscr.io/linuxserver/${a.name}:latest`, ports: [], folders: [], env: [] };
	f.network = c.networking === 'host' ? 'host' : '';
	f.privileged = !!c.privileged;
	f.capAdd = (c.caps ?? []).filter((x) => !x.optional).map((x) => x.cap_add);
	f.security = (c.security_opt ?? []).filter((x) => !x.optional).map((x) => x.compose_var);
	f.devices = (c.devices ?? []).filter((x) => !x.optional).map((x) => `${x.host_path}:${x.path}`);
	f.shmSize = (c.custom ?? []).find((x) => x.name_compose === 'shm_size')?.value ?? '';
	if (c.hostname && !c.hostname.optional) f.hostname = c.hostname.hostname;

	let ports = c.ports ?? [];
	// Desktop apps answer plain HTTP only behind a proxy: their HTTPS port is
	// the web page.
	const direct = ports.find((p) => p.internal === '3001' && ports.some((x) => x.internal === '3000'));
	if (direct) {
		ports = [direct, ...ports.filter((p) => p.internal !== '3000' && p !== direct)];
		f.https = true;
	}
	if (c.networking === 'host' && ports.every((p) => p.optional)) ports = ports.map((p, i) => ({ ...p, optional: i > 0 }));
	for (const p of ports) {
		const [container, proto = 'tcp'] = p.internal.split('/');
		let host = p.optional ? '' : freePort(p.external, proto === 'udp' ? [] : taken);
		// The same port for TCP and UDP must stay the same number.
		const twin = f.ports.find((x) => x.container === container);
		if (twin && !p.optional) host = twin.host;
		if (host && proto !== 'udp') taken.push(Number(host));
		f.ports.push({ host, container, proto: proto as 'tcp' | 'udp', desc: p.desc, main: !p.optional, known: true });
	}
	for (const v of c.volumes ?? []) {
		const [container, mode] = v.path.split(':');
		const own = './' + (container.split('/').filter(Boolean).join('-') || 'data');
		const skip = v.optional && !files.test(container);
		const host = skip ? '' : v.host_path.startsWith('/path/to') ? own : v.host_path;
		f.folders.push({ host, container, readOnly: mode === 'ro', desc: v.desc, main: !skip, known: true });
	}
	for (const e of c.env_vars ?? []) {
		// The list's sample passwords must never be used.
		const value = auto[e.name] ?? (e.optional || secret.test(e.name) ? '' : e.value);
		const need = !e.optional && !value; // only the user knows it
		f.env.push({ name: e.name, value, desc: e.desc, main: need, known: true, need });
	}
	return f;
}

// withHints puts an app read from a compose file into the form. Rows the form
// already had keep their descriptions; for a store app, so do the empty ones.
export function withHints(old: FormApp, a: SimpleApp, store: boolean): FormApp {
	const main = { main: true, known: true };
	const left = { ports: [...old.ports], folders: [...old.folders], env: [...old.env] };
	const take = <T>(rows: T[], ...same: ((r: T) => boolean)[]): T | undefined => {
		const i = same.map((s) => rows.findIndex(s)).find((n) => n >= 0) ?? -1;
		return i < 0 ? undefined : rows.splice(i, 1)[0];
	};
	const f: FormApp = {
		...a,
		ports: a.ports.map((p) => ({
			...(take(left.ports, (r) => r.proto === p.proto && r.container === p.container, (r) => r.proto === p.proto && !!r.host && r.host === p.host) ?? main), ...p
		})),
		folders: a.folders.map((v) => ({ ...(take(left.folders, (r) => r.container === v.container) ?? main), ...v })),
		env: a.env.map((e) => ({ ...(take(left.env, (r) => r.name === e.name) ?? { known: true, main: !auto[e.name] }), ...e }))
	};
	if (store) {
		f.ports.push(...left.ports.filter((r) => r.known).map((r) => ({ ...r, host: '' })));
		f.folders.push(...left.folders.filter((r) => r.known).map((r) => ({ ...r, host: '' })));
		f.env.push(...left.env.filter((r) => r.known).map((r) => ({ ...r, value: '' })));
	}
	return f;
}

// Containers people often add to an app (docs/ko/design-docker.md §4.2).
// how: 'vpn' sends all of the app's traffic through it, 'name' lets the app
// reach it by its name (a database).
export interface Addon {
	id: string;
	title: string;
	about: string;
	how: 'vpn' | 'name';
	make: () => FormApp;
}
const row = (name: string, value = '', desc = '', need = false) => ({ name, value, desc, need, known: true, main: true });
const own = (dir: string, container: string) => ({ host: `./${dir}`, container, readOnly: false, known: true, main: true });
export const addons: Addon[] = [
	{
		id: 'gluetun', title: 'gluetun', about: 'VPN · 앱의 통신을 VPN 으로만', how: 'vpn',
		make: () => ({
			...emptyApp(), image: 'qmcgaw/gluetun:latest', capAdd: ['NET_ADMIN'], devices: ['/dev/net/tun:/dev/net/tun'], ports: [], folders: [own('gluetun', '/gluetun')],
			env: [
				row('VPN_SERVICE_PROVIDER', '', 'VPN 업체 이름 (예: mullvad, nordvpn, protonvpn, surfshark)', true),
				row('VPN_TYPE', 'wireguard', 'wireguard 또는 openvpn'),
				row('WIREGUARD_PRIVATE_KEY', '', '업체 웹사이트의 WireGuard 설정에서 복사합니다'),
				row('WIREGUARD_ADDRESSES', '', '같은 곳에 있는 주소 (예: 10.64.222.21/32). 업체에 따라 필요합니다'),
				row('SERVER_COUNTRIES', '', '접속할 나라 (예: Sweden). 비우면 업체가 정합니다'),
				{ ...row('TZ', '${TZ}'), main: false }
			]
		})
	},
	{
		id: 'mariadb', title: 'MariaDB', about: '데이터베이스', how: 'name',
		make: () => ({
			...emptyApp(), image: 'mariadb:11', ports: [], folders: [own('mariadb', '/var/lib/mysql')],
			env: [row('MARIADB_ROOT_PASSWORD', '', '관리자 비밀번호', true), row('MARIADB_DATABASE', 'app', '만들 데이터베이스 이름'), row('MARIADB_USER', 'app', '앱이 쓸 계정'), row('MARIADB_PASSWORD', '', '그 계정의 비밀번호', true)]
		})
	},
	{
		id: 'postgres', title: 'PostgreSQL', about: '데이터베이스', how: 'name',
		make: () => ({
			...emptyApp(), image: 'postgres:17', ports: [], folders: [own('postgres', '/var/lib/postgresql/data')],
			env: [row('POSTGRES_PASSWORD', '', '비밀번호', true), row('POSTGRES_USER', 'app', '계정'), row('POSTGRES_DB', 'app', '데이터베이스 이름')]
		})
	},
	{ id: 'redis', title: 'Redis', about: '캐시', how: 'name', make: () => ({ ...emptyApp(), image: 'redis:7-alpine', ports: [], folders: [own('redis', '/data')], env: [] }) },
	{ id: 'other', title: '직접 입력', about: '이미지 이름 (예: ghcr.io/주인/이름)', how: 'name', make: () => ({ ...emptyApp(), ports: [], folders: [], env: [] }) }
];
