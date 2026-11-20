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
	smartKnown: boolean; // false: SMART unreadable, smartOk is meaningless
	smartOk: boolean;
	warnings: string[] | null;
	rotational: boolean;
	transport: string;
	system: boolean; // holds the running OS — never assign to the array
}

export interface ArrayStatus {
	state: ArrayState;
	parityMode: ParityMode;
	protected: boolean;
	sizeBytes: number;
	usedBytes: number;
	parityDisks: number;
	dataDisks: number;
	parityCheck: ParityCheck | null;
	snapshot: SnapshotInfo | null; // snapshot parity (SnapRAID)
	problems: string[] | null;
}

export interface SnapshotInfo {
	lastSync: string | null; // RFC 3339
	checkedAt: string | null;
	pendingChanges: number;
	added: number;
	removed: number;
	updated: number;
	moved: number;
	neverScrubbedPct: number;
	oldestScrubDays: number;
	errors: number;
	syncInProgress: boolean;
	warnings: string[] | null;
}

export interface ParityCheck {
	running: boolean;
	progressPct: number;
	speedBytesPerSec: number;
	etaSeconds: number;
	errors: number;
}

export interface SystemInfo {
	name: string;
	version: string;
	commit: string;
	hostname: string;
	os: string;
	arch: string;
	daemonUptimeSeconds: number;
	configSource: 'file' | 'backup' | 'builtin' | 'defaults';
	backend: string;
	cpuPercent: number;
	cpuCores: number;
	memTotalBytes: number;
	memUsedBytes: number;
	uptimeSeconds: number; // host uptime
	load1: number;
	cpuTempC: number | null;
}

export interface NetInterface {
	name: string;
	up: boolean;
	speedMbps: number;
	rxBytesPerSec: number;
	txBytesPerSec: number;
}

export interface Notification {
	id: string;
	level: 'ok' | 'warn' | 'danger';
	message: string;
	time: string; // RFC 3339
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

async function post(path: string): Promise<void> {
	const res = await fetch(`/api/v1${path}`, { method: 'POST' });
	if (!res.ok) throw new Error(`${path}: ${res.status} ${res.statusText}`);
}

export const api = {
	system: () => get<SystemInfo>('/system'),
	array: () => get<ArrayStatus>('/array'),
	disks: () => get<Disk[]>('/disks'),
	shares: () => get<Share[]>('/shares'),
	apps: () => get<App[]>('/apps'),
	vms: () => get<VM[]>('/vms'),
	network: () => get<NetInterface[]>('/network'),
	notifications: () => get<Notification[]>('/notifications'),
	startApp: (name: string) => post(`/apps/${encodeURIComponent(name)}/start`),
	stopApp: (name: string) => post(`/apps/${encodeURIComponent(name)}/stop`)
};
