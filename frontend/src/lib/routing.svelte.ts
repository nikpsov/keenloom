import { api, type RoutingStateResponse } from './api';
import { app } from './app.svelte';

function createRoutingStore() {
	let data = $state<RoutingStateResponse | null>(null);
	let loaded = $state(false);
	let inflight: Promise<void> | null = null;

	async function refresh(): Promise<void> {
		if (inflight) return inflight;
		inflight = (async () => {
			try {
				data = await api.routingState();
				loaded = true;
			} finally {
				inflight = null;
			}
		})();
		return inflight;
	}

	async function ensureLoaded(): Promise<void> {
		if (!loaded) {
			await refresh();
			return;
		}
		void refresh().catch(() => {});
	}

	function patchState(next: {
		status?: RoutingStateResponse['status'];
		config?: RoutingStateResponse['config'];
	}) {
		if (!data) return;
		data = {
			...data,
			status: next.status ?? data.status,
			config: next.config ?? data.config
		};
	}

	function reset() {
		data = null;
		loaded = false;
		inflight = null;
	}

	app.onLogout(reset);

	return {
		get data() {
			return data;
		},
		get loaded() {
			return loaded;
		},
		refresh,
		ensureLoaded,
		patchState,
		reset
	};
}

export const routingStore = createRoutingStore();
