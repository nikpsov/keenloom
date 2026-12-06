export interface AuthStatus {
	authenticated: boolean;
	login?: string;
	expiresIn?: number;
	devMode?: boolean;
}

export interface RouterInfo {
	release: string;
	major: number;
	minor: number;
	model: string;
	normalizedModel: string;
	arch: string;
	supportsOpkgTun: boolean;
	supportsRCIToken: boolean;
	transportMode: string;
}

export interface ExitDescriptor {
	instanceId: string;
	name: string;
	engine: string;
	kind: string;
	kernelIface: string;
	ndmsIface: string;
	localAddr: string;
	mtu: number;
	state: string;
}

export interface SystemInfo {
	version: string;
	commit: string;
	buildDate: string;
	hostname: string;
	goArch: string;
	goOS: string;
	uptimeSec: number;
	memTotalMB: number;
	memFreeMB: number;
	appAllocMB: number;
	ndmsReady: boolean;
	osSupported: boolean;
	router: RouterInfo;
	opkgTunMax: number;
	hooksInstalled: boolean;
	exits: ExitDescriptor[] | null;
	listenPort: number;
}

export interface AccountMeta {
	id: string;
	provider: 'vk' | 'max';
	label: string;
	status: 'ok' | 'expired' | 'error' | 'unchecked';
	lastError?: string;
	lastChecked?: string;
	createdAt: string;
}

export interface Settings {
	listenPort: number;
	feedUrl: string;
	coresManifestUrl: string;
	updateViaExit: string;
}

export class APIError extends Error {
	status: number;
	code: string;
	retryAfter?: number;

	constructor(status: number, message: string, code = 'ERROR', retryAfter?: number) {
		super(message);
		this.status = status;
		this.code = code;
		this.retryAfter = retryAfter;
	}
}

async function request<T>(path: string, init?: RequestInit): Promise<T> {
	const res = await fetch(path, {
		credentials: 'same-origin',
		headers: {
			'Content-Type': 'application/json',
			'X-Requested-With': 'keenloom',
			...(init?.headers ?? {})
		},
		...init
	});
	const body = await res.json().catch(() => ({}));
	if (!res.ok) {
		throw new APIError(
			res.status,
			typeof body.error === 'string' ? body.error : `HTTP ${res.status}`,
			typeof body.code === 'string' ? body.code : 'ERROR',
			typeof body.retryAfter === 'number' ? body.retryAfter : undefined
		);
	}
	return body as T;
}

export const api = {
	authStatus: () => request<AuthStatus>('/api/auth/status'),
	login: (login: string, password: string) =>
		request<{ success: boolean; login: string }>('/api/auth/login', {
			method: 'POST',
			body: JSON.stringify({ login, password })
		}),
	logout: () => request<{ success: boolean }>('/api/auth/logout', { method: 'POST' }),
	systemInfo: () => request<SystemInfo>('/api/system/info'),
	getSettings: () => request<Settings>('/api/settings'),
	patchSettings: (patch: Partial<Settings>) =>
		request<{ settings: Settings; restartRequired: boolean }>('/api/settings', {
			method: 'PATCH',
			body: JSON.stringify(patch)
		}),
	listAccounts: () => request<AccountMeta[]>('/api/accounts'),
	importAccount: (payload: {
		id?: string;
		label?: string;
		token?: string;
		remixsid?: string;
		record?: Record<string, unknown>;
		rawText?: string;
	}) =>
		request<AccountMeta>('/api/accounts/import', {
			method: 'POST',
			body: JSON.stringify(payload)
		}),
	checkAccount: (id: string) =>
		request<{ account: AccountMeta; ok: boolean; error?: string; urls?: string[] }>(
			`/api/accounts/${encodeURIComponent(id)}/check`,
			{ method: 'POST' }
		),
	deleteAccount: (id: string) =>
		request<{ success: boolean }>(`/api/accounts/${encodeURIComponent(id)}`, { method: 'DELETE' })
};
