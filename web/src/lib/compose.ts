// Simple app form → compose.yaml (docs/ko/design-docker.md §4: every app is a
// Compose project; the simple form writes a one-service compose file).

export interface PortRow {
	host: string;
	container: string;
	proto: 'tcp' | 'udp';
}

export interface FolderRow {
	host: string; // "./config" (the app's appdata) or /mnt/user/<share>/...
	container: string;
	readOnly: boolean;
}

export interface SimpleApp {
	name: string;
	image: string;
	ports: PortRow[];
	folders: FolderRow[];
	env: string; // KEY=value per line
	nobodyUser: boolean; // add PUID/PGID/TZ (linuxserver.io style images)
}

// YAML double-quoted scalar: always safe for ports ("8080:80" would
// otherwise be read as a base-60 number by YAML 1.1 parsers), paths and values.
export function q(s: string): string {
	return '"' + s.replace(/\\/g, '\\\\').replace(/"/g, '\\"') + '"';
}

// envLines parses KEY=value lines (blank lines and # comments skipped).
export function envLines(text: string): [string, string][] {
	const out: [string, string][] = [];
	for (const raw of text.split('\n')) {
		const line = raw.trim();
		if (!line || line.startsWith('#')) continue;
		const i = line.indexOf('=');
		if (i <= 0) continue;
		out.push([line.slice(0, i).trim(), line.slice(i + 1).trim()]);
	}
	return out;
}

// imageName: the name in what people copy from a project's page, such as
// "docker pull ghcr.io/owner/app:latest" or "https://ghcr.io/owner/app".
export function imageName(text: string): string {
	return text.trim().replace(/^docker\s+pull\s+/, '').replace(/^https?:\/\//, '').replace(/\/+$/, '');
}

// serviceName: the compose service is named after the app.
export function toCompose(a: SimpleApp): string {
	const svc = a.name.trim() || 'app';
	const lines = ['services:', `  ${svc}:`, `    image: ${q(imageName(a.image))}`];
	const user = envLines(a.env);
	const defaults: [string, string][] = a.nobodyUser
		? [
				['PUID', '${PUID}'],
				['PGID', '${PGID}'],
				['TZ', '${TZ}']
			]
		: [];
	const env = [...defaults.filter(([k]) => !user.some(([key]) => key === k)), ...user];
	if (env.length) {
		lines.push('    environment:');
		for (const [k, v] of env) lines.push(`      - ${q(`${k}=${v}`)}`);
	}
	const ports = a.ports.filter((p) => p.host.trim() && p.container.trim());
	if (ports.length) {
		lines.push('    ports:');
		for (const p of ports) {
			const suffix = p.proto === 'udp' ? '/udp' : '';
			lines.push(`      - ${q(`${p.host.trim()}:${p.container.trim()}${suffix}`)}`);
		}
	}
	const folders = a.folders.filter((f) => f.host.trim() && f.container.trim());
	if (folders.length) {
		lines.push('    volumes:');
		for (const f of folders) {
			lines.push(`      - ${q(`${f.host.trim()}:${f.container.trim()}${f.readOnly ? ':ro' : ''}`)}`);
		}
	}
	lines.push('    restart: unless-stopped');
	return lines.join('\n') + '\n';
}
