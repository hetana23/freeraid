// Typed client for the freeraidd REST API. Types mirror internal/storage and
// internal/api in the Go code; keep them in sync when the API changes.

export type DiskRole = 'parity' | 'data' | 'cache' | 'unassigned';
export type DiskState = 'active' | 'standby' | 'missing' | 'failed';
export type ArrayState = 'stopped' | 'started' | 'degraded' | 'syncing';
export type ParityMode = 'realtime' | 'snapshot' | 'none';

export interface Disk {
	id: string;
	name: string;
	device: string;
	model: string;
	serial: string;
	sizeBytes: number;
	usedBytes: number;
	role: DiskRole;
	state: DiskState;
	tempC: number | null;
	smartOk: boolean;
	warnings: string[] | null;
}

export interface ArrayStatus {
	state: ArrayState;
	parityMode: ParityMode;
	protected: boolean;
	sizeBytes: number;
	usedBytes: number;
	parityDisks: number;
	dataDisks: number;
}

export interface SystemInfo {
	name: string;
	version: string;
	commit: string;
	hostname: string;
	os: string;
	arch: string;
	daemonUptimeSeconds: number;
	backend: string;
	cpuPercent: number;
	cpuCores: number;
	memTotalBytes: number;
	memUsedBytes: number;
	uptimeSeconds: number; // host uptime
	load1: number;
}

export interface Share {
	name: string;
	comment: string;
	usedBytes: number;
	smb: boolean;
	nfs: boolean;
	useCache: boolean;
}

export interface App {
	name: string;
	image: string;
	webUrl: string;
	state: 'running' | 'stopped';
	cpuPercent: number;
	memBytes: number;
	updateAvailable: boolean;
}

export interface VM {
	name: string;
	os: string;
	state: 'running' | 'stopped' | 'paused';
	vcpus: number;
	memBytes: number;
}

async function get<T>(path: string): Promise<T> {
	const res = await fetch(`/api/v1${path}`);
	if (!res.ok) throw new Error(`${path}: ${res.status} ${res.statusText}`);
	return res.json() as Promise<T>;
}

export const api = {
	system: () => get<SystemInfo>('/system'),
	array: () => get<ArrayStatus>('/array'),
	disks: () => get<Disk[]>('/disks'),
	shares: () => get<Share[]>('/shares'),
	apps: () => get<App[]>('/apps'),
	vms: () => get<VM[]>('/vms')
};
