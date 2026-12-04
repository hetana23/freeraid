import { describe, expect, it } from 'vitest';
import { envLines, imageName, q, toCompose } from './compose.ts';

describe('simple app form', () => {
	it('takes image names from any registry, as copied', () => {
		for (const s of ['ghcr.io/owner/app:1', ' docker pull ghcr.io/owner/app:1\n', 'https://ghcr.io/owner/app:1']) {
			expect(imageName(s)).toBe('ghcr.io/owner/app:1');
		}
		expect(imageName('nginx')).toBe('nginx');
	});

	it('writes a one-service compose file', () => {
		const y = toCompose({
			name: 'web',
			image: 'nginx:1.27',
			ports: [
				{ host: '8081', container: '80', proto: 'tcp' },
				{ host: '', container: '443', proto: 'tcp' },
				{ host: '5353', container: '53', proto: 'udp' }
			],
			folders: [
				{ host: './html', container: '/usr/share/nginx/html', readOnly: true },
				{ host: '/mnt/user/media', container: '/media', readOnly: false }
			],
			env: 'A=1\n# note\nB = two words\nbad line\n',
			nobodyUser: true
		});
		expect(y).toBe(
			[
				'services:',
				'  web:',
				'    image: "nginx:1.27"',
				'    environment:',
				'      - "PUID=${PUID}"',
				'      - "PGID=${PGID}"',
				'      - "TZ=${TZ}"',
				'      - "A=1"',
				'      - "B=two words"',
				'    ports:',
				'      - "8081:80"',
				'      - "5353:53/udp"',
				'    volumes:',
				'      - "./html:/usr/share/nginx/html:ro"',
				'      - "/mnt/user/media:/media"',
				'    restart: unless-stopped',
				''
			].join('\n')
		);
	});

	it('keeps user values over the defaults and quotes safely', () => {
		expect(toCompose({ name: 'x', image: 'i', ports: [], folders: [], env: 'TZ=Asia/Seoul', nobodyUser: true })).toContain('"TZ=Asia/Seoul"');
		expect(q('a"b\\c')).toBe('"a\\"b\\\\c"');
		expect(envLines('=x\nK=v=w')).toEqual([['K', 'v=w']]);
	});
});
