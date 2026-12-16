import { describe, expect, it } from 'vitest';
import { toComposeAll } from './compose.ts';
import { appFolder, fromUnraidTemplate } from './unraid.ts';

// A Community Applications template, shaped like the real ones.
const qbit = `<?xml version="1.0"?>
<Container version="2">
  <Name>qbittorrent</Name>
  <Repository>lscr.io/linuxserver/qbittorrent</Repository>
  <Network>bridge</Network>
  <Privileged>false</Privileged>
  <WebUI>http://[IP]:[PORT:8080]</WebUI>
  <ExtraParams>--memory=2G --restart unless-stopped --log-opt max-size=10m</ExtraParams>
  <CPUset>0,1</CPUset>
  <Config Name="WebUI" Target="8080" Default="8080" Mode="tcp" Type="Port" Display="always" Required="true" Mask="false">8080</Config>
  <Config Name="Torrent UDP" Target="6881" Default="6881" Mode="udp" Type="Port" Display="always" Required="true" Mask="false">6881</Config>
  <Config Name="Appdata" Target="/config" Default="/mnt/user/appdata/qbittorrent" Mode="rw" Type="Path" Display="advanced" Required="true" Mask="false">/mnt/user/appdata/qbittorrent</Config>
  <Config Name="Downloads" Target="/downloads" Default="" Mode="rw,slave" Type="Path" Display="always" Required="true" Mask="false">/mnt/user/downloads/</Config>
  <Config Name="WEBUI_PORT" Target="WEBUI_PORT" Default="8080" Mode="" Type="Variable" Display="advanced" Required="false" Mask="false">8080</Config>
  <Config Name="PUID" Target="PUID" Default="99" Mode="" Type="Variable" Display="advanced" Required="false" Mask="false">99</Config>
  <Config Name="GPU" Target="" Default="" Mode="" Type="Device" Display="always" Required="false" Mask="false">/dev/dri</Config>
</Container>`;

describe('Unraid templates', () => {
	it('carry an app over', () => {
		const { app, name, notes } = fromUnraidTemplate(qbit);
		expect(name).toBe('qbittorrent');
		expect(app.image).toBe('lscr.io/linuxserver/qbittorrent');
		expect(app.ports).toEqual([
			{ host: '8080', container: '8080', proto: 'tcp' },
			{ host: '6881', container: '6881', proto: 'udp' }
		]);
		expect(app.folders).toEqual([
			{ host: './config', container: '/config', readOnly: false },
			{ host: '/mnt/user/downloads/', container: '/downloads', readOnly: false }
		]);
		expect(app.env.map((e) => e.name)).toEqual(['WEBUI_PORT', 'PUID']);
		expect(app.devices).toEqual(['/dev/dri']);
		expect(app).toMatchObject({ memLimit: '2G', cpuset: '0,1', webui: 'http://[IP]:[PORT:8080]' });
		expect(notes.join()).toContain('--log-opt max-size=10m');
		expect(toComposeAll([app])).toContain('"8080:8080"');
	});

	it('keeps br0 and container networks', () => {
		const br0 = fromUnraidTemplate(qbit.replace('<Network>bridge</Network>', '<Network>br0</Network><MyIP>192.168.0.241</MyIP>'));
		expect(br0.app).toMatchObject({ network: 'lan', ip: '192.168.0.241' });
		const vpn = fromUnraidTemplate(qbit.replace('<Network>bridge</Network>', '<Network>container:gluetun</Network>'));
		expect(vpn.app.network).toBe('container:gluetun');
	});

	it('reads version 1 templates', () => {
		const old = `<Container><Name>Plex</Name><Repository>plexinc/pms-docker</Repository><Networking><Mode>host</Mode><Publish><Port><HostPort>32400</HostPort><ContainerPort>32400</ContainerPort><Protocol>tcp</Protocol></Port></Publish></Networking>
		<Data><Volume><HostDir>/mnt/cache/appdata/Plex</HostDir><ContainerDir>/config</ContainerDir><Mode>rw</Mode></Volume></Data>
		<Environment><Variable><Value>Asia/Seoul</Value><Name>TZ</Name></Variable></Environment></Container>`;
		const { app } = fromUnraidTemplate(old);
		expect(app.ports[0].container).toBe('32400');
		expect(app.folders[0]).toEqual({ host: './config', container: '/config', readOnly: false });
		expect(app.env).toEqual([{ name: 'TZ', value: 'Asia/Seoul' }]);
	});

	it('refuses what is not a template', () => {
		expect(() => fromUnraidTemplate('services:\n  web: {}')).toThrow();
	});

	it('maps app folders', () => {
		expect(appFolder('/mnt/user/appdata/sonarr', 'sonarr')).toBe('./config');
		expect(appFolder('/mnt/user/appdata/sonarr/logs', 'Sonarr')).toBe('./logs');
		expect(appFolder('/mnt/cache/appdata/other/x', 'sonarr')).toBe('./other/x');
		expect(appFolder('/mnt/user/media', 'sonarr')).toBe('/mnt/user/media');
	});
});
