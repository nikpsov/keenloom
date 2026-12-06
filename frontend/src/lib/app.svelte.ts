import { api, type AuthStatus, type Settings, type SystemInfo } from './api';

export interface ToastItem {
	id: number;
	text: string;
}

export interface NavCounts {
	clients: number | null;
	servers: number | null;
	accounts: number | null;
	coreUpdates: number | null;
}

function createAppStore() {
	let authReady = $state(false);
	let auth = $state<AuthStatus>({ authenticated: false });
	let systemInfo = $state<SystemInfo | null>(null);
	let settings = $state<Settings | null>(null);
	let sseConnected = $state(false);
	let toasts = $state<ToastItem[]>([]);
	let counts = $state<NavCounts>({
		clients: null,
		servers: null,
		accounts: null,
		coreUpdates: null
	});

	let es: EventSource | null = null;
	let toastSeq = 0;

	function notify(text: string) {
		const id = ++toastSeq;
		toasts = [...toasts, { id, text }];
		setTimeout(() => {
			toasts = toasts.filter((t) => t.id !== id);
		}, 3200);
	}

	function disconnectSSE() {
		if (es) {
			es.close();
			es = null;
		}
		sseConnected = false;
	}

	function connectSSE() {
		disconnectSSE();
		if (typeof window === 'undefined') return;
		const src = new EventSource('/api/events');
		src.addEventListener('connected', () => {
			sseConnected = true;
		});
		src.addEventListener('settings.updated', (e) => {
			try {
				settings = JSON.parse((e as MessageEvent).data) as Settings;
			} catch {
				// ignore malformed event
			}
		});
		src.addEventListener('instance.state', () => {
			void refreshCounts();
		});
		src.onerror = () => {
			sseConnected = false;
		};
		es = src;
	}

	async function refreshCounts() {
		if (!auth.authenticated) return;
		try {
			const [insts, accs, cores] = await Promise.all([
				api.listInstances().catch(() => null),
				api.listAccounts().catch(() => null),
				api.listCores().catch(() => null)
			]);
			if (insts) {
				counts.clients = insts.filter((x) => x.role === 'client').length;
				counts.servers = insts.filter((x) => x.role === 'server').length;
			}
			if (accs) {
				counts.accounts = accs.length;
			}
			if (cores) {
				counts.coreUpdates = cores.filter((c) => c.updateAvailable).length;
			}
		} catch {
			// ignore background badge refresh errors
		}
	}

	async function loadAuthedData() {
		const [info, cfg] = await Promise.all([api.systemInfo(), api.getSettings()]);
		systemInfo = info;
		settings = cfg;
		connectSSE();
		void refreshCounts();
	}

	async function bootstrap() {
		try {
			auth = await api.authStatus();
			if (auth.authenticated) {
				await loadAuthedData();
			}
		} catch {
			auth = { authenticated: false };
		} finally {
			authReady = true;
		}
	}

	async function login(loginName: string, password: string) {
		const res = await api.login(loginName, password);
		auth = { authenticated: true, login: res.login };
		await loadAuthedData();
	}

	async function logout() {
		disconnectSSE();
		try {
			await api.logout();
		} catch {
			// ignore
		}
		auth = { authenticated: false };
		systemInfo = null;
		settings = null;
		counts = { clients: null, servers: null, accounts: null, coreUpdates: null };
	}

	async function refreshSystemInfo() {
		if (!auth.authenticated) return;
		systemInfo = await api.systemInfo();
	}

	return {
		get authReady() {
			return authReady;
		},
		get auth() {
			return auth;
		},
		get systemInfo() {
			return systemInfo;
		},
		get settings() {
			return settings;
		},
		set settings(v: Settings | null) {
			settings = v;
		},
		get sseConnected() {
			return sseConnected;
		},
		get toasts() {
			return toasts;
		},
		get counts() {
			return counts;
		},
		bootstrap,
		login,
		logout,
		refreshSystemInfo,
		refreshCounts,
		notify,
		disconnectSSE
	};
}

export const app = createAppStore();
