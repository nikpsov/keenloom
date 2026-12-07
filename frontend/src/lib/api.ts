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
	defaultWorkers: number;
	hooksInstalled: boolean;
	exits: ExitDescriptor[] | null;
	listenPort: number;
	updateBranch?: string;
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

export interface CoreStatus {
	engine: string;
	arch: string;
	installed: boolean;
	version?: string;
	latestVersion?: string;
	updateAvailable: boolean;
	minKeenloomVersion?: string;
	requiresKeenloomUpdate?: boolean;
	notes?: string;
	binaries: string[];
	sizeBytes?: number;
}

export interface ServerUser {
	id: string;
	name: string;
	password: string;
	enabled: boolean;
	maxWorkers: number;
	accountPin?: string;
	vkHash?: string;
}

export type AuthMode = 'server_binding' | 'local_account' | 'vk_teams';

export interface InstanceView {
	id: string;
	name: string;
	role: 'client' | 'server';
	engine: string;
	enabled: boolean;
	ifaceMode: string;
	ndmsIface?: string;
	kernelIface?: string;
	exposeInNdms?: boolean;
	policies?: string[];
	authMode: AuthMode;
	accountIds?: string[];
	provider?: string;
	config: Record<string, unknown>;
	users?: ServerUser[];
	runtime: {
		id: string;
		state: string;
		pid?: number;
		ip?: string;
		mtu?: number;
		lastError?: string;
		uptimeSec?: number;
	};
}

export interface DecodedLink {
	engine: string;
	name: string;
	host: string;
	peerPort: number;
	hasServerBinding: boolean;
	bindingProvider?: string;
	hasMdtt: boolean;
	needsLocalAccount: boolean;
	suggestedAuthMode: AuthMode;
	suggestedClientConf: Record<string, unknown>;
}

export interface UpdateInfo {
	currentVersion: string;
	currentCommit?: string;
	latestVersion: string;
	latestCommit?: string;
	builtAt?: string;
	branch: string;
	source: 'feed' | 'branch';
	arch: string;
	updateAvailable: boolean;
	filename?: string;
	size?: number;
	sha256?: string;
}

export interface BranchInfo {
	name: string;
	slug: string;
	tag?: string;
	commit?: string;
	source: 'feed' | 'branch';
	hasBuild: boolean;
	isDefault?: boolean;
	version?: string;
	publishedAt?: string;
}

export interface UpdateBranchesResponse {
	repo: string;
	activeBranch: string;
	branches: BranchInfo[];
}

export interface PolicyInfo {
	id: string;
	description: string;
	interfaces: string[];
}

export interface Settings {
	listenPort: number;
	feedUrl: string;
	coresManifestUrl: string;
	updateViaExit: string;
	updateBranch?: string;
	githubRepo?: string;
}

export interface ServerSuggestion {
	name: string;
	engine: 'mrtt' | 'qwdtt';
	udpPort: number;
	rawPort?: number;
	bindPort?: number;
	subnet: string;
	defaultWorkers: number;
	externalHost?: string;
}

export interface ExternalHostCandidate {
	value: string;
	label: string;
	source: 'wan' | 'keendns' | 'public';
}

export interface ExternalHostInfo {
	recommended: string;
	wanIp: string;
	publicIp: string;
	keendns: string;
	behindNat: boolean;
	candidates: ExternalHostCandidate[];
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
	detectExternalHost: () => request<ExternalHostInfo>('/api/system/external-host'),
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
		cookies?: string;
		remixsid?: string;
		record?: Record<string, unknown>;
		rawText?: string;
	}) =>
		request<AccountMeta>('/api/accounts/import', {
			method: 'POST',
			body: JSON.stringify(payload)
		}),
	vkQRStart: (payload?: { label?: string; targetId?: string }) =>
		request<{ sessionId: string; authUrl: string; authCode?: string; qrDataUrl: string; expiresAt: number }>(
			'/api/accounts/vk-qr/start',
			{ method: 'POST', body: JSON.stringify(payload ?? {}) }
		),
	vkQRPoll: (sid: string) =>
		request<{ status: string; message?: string; account?: AccountMeta }>(
			`/api/accounts/vk-qr/${encodeURIComponent(sid)}`
		),
	vkQRValidate: (sid: string, code: string) =>
		request<{ status: string; message?: string; account?: AccountMeta }>(
			`/api/accounts/vk-qr/${encodeURIComponent(sid)}/validate`,
			{ method: 'POST', body: JSON.stringify({ code }) }
		),
	testVKTeams: () =>
		request<{ ok: boolean; error?: string; urls?: string[]; expiresAt?: string }>('/api/accounts/vkteams/test', {
			method: 'POST'
		}),
	checkAccount: (id: string) =>
		request<{ account: AccountMeta; ok: boolean; error?: string; urls?: string[] }>(
			`/api/accounts/${encodeURIComponent(id)}/check`,
			{ method: 'POST' }
		),
	deleteAccount: (id: string) =>
		request<{ success: boolean }>(`/api/accounts/${encodeURIComponent(id)}`, { method: 'DELETE' }),
	listPolicies: () => request<{ policies: PolicyInfo[]; wans: { id: string; systemName: string }[] }>('/api/ndms/policies'),
	listCores: () => request<CoreStatus[]>('/api/cores'),
	refreshCores: () => request<CoreStatus[]>('/api/cores/refresh', { method: 'POST' }),
	installCore: (engine: string) => request<unknown>(`/api/cores/${encodeURIComponent(engine)}/install`, { method: 'POST' }),
	deleteCore: (engine: string) => request<{ success: boolean }>(`/api/cores/${encodeURIComponent(engine)}`, { method: 'DELETE' }),
	decodeLink: (link: string) =>
		request<DecodedLink>('/api/links/decode', { method: 'POST', body: JSON.stringify({ link }) }),
	listInstances: () => request<InstanceView[]>('/api/instances'),
	suggestServer: (engine: string) =>
		request<ServerSuggestion>(`/api/instances/suggest?engine=${encodeURIComponent(engine)}`),
	createInstance: (payload: Record<string, unknown>) =>
		request<InstanceView>('/api/instances', { method: 'POST', body: JSON.stringify(payload) }),
	updateInstance: (id: string, payload: Record<string, unknown>) =>
		request<InstanceView>(`/api/instances/${encodeURIComponent(id)}`, { method: 'PATCH', body: JSON.stringify(payload) }),
	deleteInstance: (id: string) =>
		request<{ success: boolean }>(`/api/instances/${encodeURIComponent(id)}`, { method: 'DELETE' }),
	startInstance: (id: string) =>
		request<{ success: boolean }>(`/api/instances/${encodeURIComponent(id)}/start`, { method: 'POST' }),
	stopInstance: (id: string) =>
		request<{ success: boolean }>(`/api/instances/${encodeURIComponent(id)}/stop`, { method: 'POST' }),
	restartInstance: (id: string) =>
		request<{ success: boolean }>(`/api/instances/${encodeURIComponent(id)}/restart`, { method: 'POST' }),
	instanceLogs: (id: string, tail = 200) =>
		request<{ lines: string[] | null }>(`/api/instances/${encodeURIComponent(id)}/logs?tail=${tail}`),
	addServerUser: (id: string, user: { name: string; maxWorkers?: number; accountPin?: string }) =>
		request<ServerUser>(`/api/instances/${encodeURIComponent(id)}/users`, { method: 'POST', body: JSON.stringify(user) }),
	updateServerUser: (id: string, uid: string, patch: { name?: string; maxWorkers?: number; enabled?: boolean }) =>
		request<ServerUser>(`/api/instances/${encodeURIComponent(id)}/users/${encodeURIComponent(uid)}`, {
			method: 'PATCH',
			body: JSON.stringify(patch)
		}),
	rotateServerUserKey: (id: string, uid: string) =>
		request<{ user: ServerUser; link?: string; qrDataUrl?: string }>(
			`/api/instances/${encodeURIComponent(id)}/users/${encodeURIComponent(uid)}/rotate-key`,
			{ method: 'POST' }
		),
	deleteServerUser: (id: string, uid: string) =>
		request<{ success: boolean }>(`/api/instances/${encodeURIComponent(id)}/users/${encodeURIComponent(uid)}`, { method: 'DELETE' }),
	serverUserLink: (id: string, uid: string) =>
		request<{ link: string; qrDataUrl?: string }>(
			`/api/instances/${encodeURIComponent(id)}/users/${encodeURIComponent(uid)}/link`
		),
	listUpdateBranches: () => request<UpdateBranchesResponse>('/api/system/update/branches'),
	checkSelfUpdate: (branch?: string) =>
		request<UpdateInfo>(
			branch ? `/api/system/update?branch=${encodeURIComponent(branch)}` : '/api/system/update'
		),
	applySelfUpdate: (opts?: { branch?: string; force?: boolean; saveBranch?: boolean }) =>
		request<{ updated: boolean; version?: string; branch?: string; message: string }>(
			'/api/system/update/apply',
			{
				method: 'POST',
				body: JSON.stringify(opts ?? {})
			}
		),
	restartService: () =>
		request<{ restarting: boolean; message: string }>('/api/system/restart', { method: 'POST' })
};
