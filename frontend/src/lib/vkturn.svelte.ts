import { api, APIError, type AccountMeta, type InstanceView, type PolicyInfo, type WANInfo } from './api';
import { app } from './app.svelte';
import { createVisibleRefresh } from './utils/async';

function createVKTurnStore() {
	let instances = $state<InstanceView[]>([]);
	let accounts = $state<AccountMeta[]>([]);
	let policies = $state<PolicyInfo[]>([]);
	let wans = $state<WANInfo[]>([]);
	let loaded = $state(false);
	let loading = $state(false);

	let inflightLoad: Promise<void> | null = null;
	let sseBound = false;
	let generation = 0;
	const instanceEvents = createVisibleRefresh(() => refreshInstances(false));
	const accountEvents = createVisibleRefresh(() => refreshAccounts(false));

	const clients = $derived(instances.filter((x) => x.role === 'client'));
	const servers = $derived(instances.filter((x) => x.role === 'server'));

	function bindSSEOnce() {
		if (sseBound) return;
		sseBound = true;

		app.onSSE('instance.state', (raw) => {
			const st = raw as Partial<InstanceView['runtime']> | null;
			if (!st || !st.id) {
				if (loaded) instanceEvents.schedule();
				return;
			}
			const idx = instances.findIndex((x) => x.id === st.id);
			if (idx >= 0) {
				const cur = instances[idx];
				instances[idx] = {
					...cur,
					runtime: {
						...cur.runtime,
						...st,
						id: cur.id,
						state: st.state ?? cur.runtime.state
					}
				};
			} else if (loaded) {
				instanceEvents.schedule();
			}
		});

		app.onSSE('account.state', () => {
			if (loaded) accountEvents.schedule();
		});
		app.onSSE('account.deleted', () => {
			if (loaded) accountEvents.schedule();
		});
	}

	async function loadAll(force = false): Promise<void> {
		bindSSEOnce();
		if (loaded && !force) return;
		if (inflightLoad) return inflightLoad;

		const current = generation;
		if (!loaded) loading = true;
		inflightLoad = (async () => {
			try {
				const [all, accs, pols] = await Promise.all([
					api.listInstances(),
					api.listAccounts(),
					api.listPolicies()
				]);
				if (current !== generation) return;
				instances = all;
				accounts = accs;
				policies = pols.policies ?? [];
				wans = (pols.wans ?? []).filter(
					(w) =>
						w.type !== 'OpkgTun' &&
						w.type !== 'Proxy' &&
						!w.id.startsWith('OpkgTun') &&
						!w.id.startsWith('Proxy')
				);
				loaded = true;
			} catch (e) {
				app.notifyError(e instanceof APIError ? e.message : 'Ошибка загрузки данных VK TURN');
			} finally {
				if (current === generation) {
					loading = false;
					inflightLoad = null;
				}
			}
		})();
		return inflightLoad;
	}

	async function refreshInstances(refreshSummary = true): Promise<void> {
		const current = generation;
		try {
			const next = await api.listInstances();
			if (current !== generation) return;
			instances = next;
			loaded = true;
			if (refreshSummary) void app.refreshComponents();
		} catch (e) {
			app.notifyError(e instanceof APIError ? e.message : 'Ошибка обновления списка туннелей');
		}
	}

	async function refreshAccounts(refreshSummary = true): Promise<void> {
		const current = generation;
		try {
			const next = await api.listAccounts();
			if (current !== generation) return;
			accounts = next;
			loaded = true;
			if (refreshSummary) void app.refreshComponents();
		} catch (e) {
			app.notifyError(e instanceof APIError ? e.message : 'Ошибка обновления списка аккаунтов');
		}
	}

	function reset() {
		generation++;
		instanceEvents.cancel();
		accountEvents.cancel();
		inflightLoad = null;
		instances = [];
		accounts = [];
		policies = [];
		wans = [];
		loaded = false;
		loading = false;
	}

	app.onLogout(reset);

	return {
		get instances() {
			return instances;
		},
		get clients() {
			return clients;
		},
		get servers() {
			return servers;
		},
		get accounts() {
			return accounts;
		},
		get policies() {
			return policies;
		},
		get wans() {
			return wans;
		},
		get loaded() {
			return loaded;
		},
		get loading() {
			return loading;
		},
		ensureLoaded: () => loadAll(false),
		refreshAll: () => loadAll(true),
		refreshInstances: () => refreshInstances(),
		refreshAccounts: () => refreshAccounts(),
		reset
	};
}

export const vkTurn = createVKTurnStore();
