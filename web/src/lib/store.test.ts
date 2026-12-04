import { expect, it } from 'vitest';
import type { StoreApp } from './api.ts';
import { fromStore, freePort, groupOf, iconOf, withHints } from './store.ts';

const app = (config: StoreApp['config'], category = ''): StoreApp => ({
	name: 'x', description: '', category, project_url: '', project_logo: '', monthly_pulls: 0, tags: null, config
});

it('finds a free port outside the NAS’s own', () => {
	expect(freePort('80', [8080])).toBe('8081');
	expect(freePort('443', [])).toBe('8443');
	expect(freePort('3000', [3000, 3001])).toBe('3002');
	expect(freePort('10000-10010', [])).toBe('10000-10010');
});

it('fills the form without sample passwords', () => {
	const f = fromStore(
		app({
			env_vars: [
				{ name: 'PUID', value: '1000', desc: '', optional: false },
				{ name: 'ROOT_PASSWORD', value: 'changeme', desc: '', optional: false },
				{ name: 'EXTRA', value: '1', desc: '', optional: true }
			],
			volumes: [
				{ path: '/config', host_path: '/path/to/x', desc: '', optional: false },
				{ path: '/var/run/docker.sock:ro', host_path: '/var/run/docker.sock', desc: '', optional: false }
			],
			ports: [
				{ external: '8080', internal: '8080', desc: '', optional: false },
				{ external: '6881', internal: '6881', desc: '', optional: false },
				{ external: '6881', internal: '6881/udp', desc: '', optional: false }
			]
		}),
		[8080, 6881]
	);
	expect(f.env.map((e) => e.value)).toEqual(['${PUID}', '', '']);
	expect(f.folders.map((v) => v.host)).toEqual(['./config', '/var/run/docker.sock']);
	expect(f.ports.map((p) => p.host)).toEqual(['8081', '6882', '6882']);
});

it('opens desktop apps over HTTPS', () => {
	const p = (n: string) => ({ external: n, internal: n, desc: '', optional: false });
	const f = fromStore(app({ ports: [p('3000'), p('3001')] }), []);
	expect([f.https, f.ports.map((x) => x.container)]).toEqual([true, ['3001']]);
});

it('knows groups and icons', () => {
	expect(groupOf(app(null, 'Media Servers,Music'))).toBe('미디어');
	expect(groupOf(app(null, 'Whatever'))).toBe('기타');
	expect(iconOf('jellyfin/jellyfin:latest')).toContain('jellyfin');
	expect(iconOf('ghcr.io/me/unknown-thing')).toBe('');
});

it('keeps the descriptions when the compose file was edited', () => {
	const f = fromStore(
		app({
			ports: [{ external: '8080', internal: '8080', desc: 'web', optional: false }],
			env_vars: [{ name: 'EXTRA', value: '', desc: 'more', optional: true }]
		}),
		[]
	);
	const back = withHints(f, { ...f, ports: [{ host: '9000', container: '8080', proto: 'tcp' }], env: [{ name: 'NEW', value: '1' }] }, true);
	expect(back.ports).toEqual([{ host: '9000', container: '8080', proto: 'tcp', desc: 'web', main: true, known: true }]);
	expect(back.env.map((e) => [e.name, e.value, e.desc])).toEqual([['NEW', '1', undefined], ['EXTRA', '', 'more']]);
});
