import {
	api,
	type AuthStatus,
	type ComponentCategory,
	type ComponentInfo,
	type Settings,
	type SystemInfo
} from './api';

export type ToastKind = 'info' | 'success' | 'error' | 'warn';

export interface ToastItem {
	id: number;
	text: string;
	kind: ToastKind;
}

function capitalizeFirst(raw: string): string {
	const s = raw.trim();
	if (!s) return s;
	return s.charAt(0).toUpperCase() + s.slice(1);
}

export interface NavGroup {
	id: ComponentCategory;
	label: string;
	items: ComponentInfo[];
}

const categoryMeta: { id: ComponentCategory; label: string }[] = [
	{ id: 'tunnels', label: 'Туннели' },
	{ id: 'routing', label: 'Маршрутизация' },
	{ id: 'tools', label: 'Инструменты' }
];

function createAppStore() {
	let authReady = $state(false);
	let auth = $state<AuthStatus>({ authenticated: false });
	let systemInfo = $state<SystemInfo | null>(null);
	let settings = $state<Settings | null>(null);
	let components = $state<ComponentInfo[]>([]);
	let componentsLoaded = $state(false);
	let sseConnected = $state(false);
	let toasts = $state<ToastItem[]>([]);
	let coreProgress = $state<Record<string, number>>({});

	let es: EventSource | null = null;
	let toastSeq = 0;

	const activeComponents = $derived(components.filter((c) => c.installed && c.enabled));

	const navGroups = $derived.by<NavGroup[]>(() => {
		const groups: NavGroup[] = [];
		for (const meta of categoryMeta) {
			const items = activeComponents
				.filter((c) => c.nav && c.nav.group === meta.id)
				.sort((a, b) => (a.nav?.order ?? 0) - (b.nav?.order ?? 0));
			if (items.length > 0) {
				groups.push({ id: meta.id, label: meta.label, items });
			}
		}
		return groups;
	});

	function getComponent(id: string): ComponentInfo | undefined {
		return components.find((c) => c.id === id);
	}

	function isComponentActive(id: string): boolean {
		const c = getComponent(id);
		return Boolean(c && c.installed && c.enabled);
	}

	function dismissToast(id: number) {
		toasts = toasts.filter((t) => t.id !== id);
	}

	function notify(text: string, kind: ToastKind = 'info') {
		const id = ++toastSeq;
		const formatted = capitalizeFirst(text);
		toasts = [...toasts, { id, text: formatted, kind }];
		const ttl = kind === 'error' ? 5200 : 3600;
		setTimeout(() => {
			toasts = toasts.filter((t) => t.id !== id);
		}, ttl);
	}

	function notifyError(text: string) {
		notify(text, 'error');
	}

	function notifySuccess(text: string) {
		notify(text, 'success');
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
		src.addEventListener('components.changed', (e) => {
			try {
				components = JSON.parse((e as MessageEvent).data) as ComponentInfo[];
				componentsLoaded = true;
			} catch {
				void refreshComponents();
			}
		});
		const onActivity = () => {
			void refreshComponents();
		};
		src.addEventListener('instance.state', onActivity);
		src.addEventListener('account.state', onActivity);
		src.addEventListener('account.deleted', onActivity);
		src.addEventListener('exit.state', () => {
			void refreshSystemInfo();
			void refreshComponents();
		});
		src.addEventListener('core.progress', (e) => {
			try {
				const data = JSON.parse((e as MessageEvent).data) as { engine?: string; percent?: number };
				if (data.engine && typeof data.percent === 'number') {
					if (data.percent >= 100) {
						const next = { ...coreProgress };
						delete next[data.engine];
						coreProgress = next;
					} else {
						coreProgress = { ...coreProgress, [data.engine]: data.percent };
					}
				}
			} catch {
				// ignore
			}
		});
		src.onerror = () => {
			sseConnected = false;
		};
		es = src;
	}

	async function refreshComponents() {
		if (!auth.authenticated) return;
		try {
			components = await api.listComponents();
			componentsLoaded = true;
		} catch {
			// ignore background refresh errors
		}
	}

	async function loadAuthedData() {
		const [info, cfg, comps] = await Promise.all([
			api.systemInfo(),
			api.getSettings(),
			api.listComponents().catch(() => [] as ComponentInfo[])
		]);
		systemInfo = info;
		settings = cfg;
		components = comps;
		componentsLoaded = true;
		connectSSE();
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
		components = [];
		componentsLoaded = false;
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
		get components() {
			return components;
		},
		set components(v: ComponentInfo[]) {
			components = v;
			componentsLoaded = true;
		},
		get componentsLoaded() {
			return componentsLoaded;
		},
		get activeComponents() {
			return activeComponents;
		},
		get navGroups() {
			return navGroups;
		},
		get sseConnected() {
			return sseConnected;
		},
		get toasts() {
			return toasts;
		},
		get coreProgress() {
			return coreProgress;
		},
		getComponent,
		isComponentActive,
		bootstrap,
		login,
		logout,
		refreshSystemInfo,
		refreshComponents,
		refreshCounts: refreshComponents,
		notify,
		notifyError,
		notifySuccess,
		dismissToast,
		disconnectSSE
	};
}

export const app = createAppStore();
