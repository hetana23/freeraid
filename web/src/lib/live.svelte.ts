// Shared live data. Each resource is polled once no matter how many
// components use it; polling stops when the last user unmounts.
// Replace with WebSocket push once the API has it.
import { api } from './api.ts';

export interface Live<T> {
	data: T | null;
	error: string | null;
}

function shared<T>(
	fn: () => Promise<T>,
	intervalMs = 5000,
	onData?: (data: T) => void
): () => Live<T> {
	const state = $state<Live<T>>({ data: null, error: null });
	let refs = 0;
	let timer: ReturnType<typeof setInterval> | undefined;

	const tick = async () => {
		try {
			const data = await fn();
			state.data = data;
			state.error = null;
			onData?.(data);
		} catch (e) {
			state.error = e instanceof Error ? e.message : String(e);
		}
	};

	// Call from a component's <script> to subscribe for its lifetime.
	return () => {
		$effect(() => {
			if (refs++ === 0) {
				tick();
				timer = setInterval(tick, intervalMs);
			}
			return () => {
				if (--refs === 0) clearInterval(timer);
			};
		});
		return state;
	};
}

// Recent CPU / RAM samples for sparklines (last ~3 minutes at 3 s).
const HISTORY = 60;
export const history = $state<{ cpu: number[]; mem: number[] }>({ cpu: [], mem: [] });

export const useSystem = shared(api.system, 3000, (s) => {
	history.cpu = [...history.cpu, s.cpuPercent].slice(-HISTORY);
	const mem = s.memTotalBytes > 0 ? (100 * s.memUsedBytes) / s.memTotalBytes : 0;
	history.mem = [...history.mem, mem].slice(-HISTORY);
});
export const useArray = shared(api.array);
export const useDisks = shared(api.disks);
export const useShares = shared(api.shares, 30000);
export const useApps = shared(api.apps);
export const useVMs = shared(api.vms);
