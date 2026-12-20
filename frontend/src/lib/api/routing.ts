import { request, uploadFormData } from './client';

export interface RoutingSettings {
	dnsMode?: 'router' | 'custom';
	customDns?: string;
	fakeIpRange?: string;
	segments?: string[];
	includeServerTunnels?: boolean;
	excludeNtp?: boolean;
	dropAaaa?: boolean;
	blockIpv6Leaks?: boolean;
	fullSni?: boolean;
	autoRefreshHours?: number;
	memoryLimitMib?: number;
	updateViaConnectionId?: string;
	geoSiteUrl?: string;
	geoIpUrl?: string;
}

export interface RoutingGeoTagRef {
	kind: 'geosite' | 'geoip';
	tag: string;
}

export interface RoutingGeoTagInfo {
	tag: string;
	count: number;
}

export interface RoutingConnection {
	id: string;
	name: string;
	kind: string;
	protocol?: string;
	server?: string;
	serverPort?: number;
	rawSource?: string;
	detour?: string;
	createdAt?: string;
}

export interface RoutingSubInfo {
	upload: number;
	download: number;
	total: number;
	expire: number;
}

export interface RoutingSubServer {
	id: string;
	name: string;
	protocol: string;
	server: string;
	serverPort: number;
	excluded?: boolean;
}

export interface RoutingSubscription {
	id: string;
	name: string;
	url?: string;
	mode: 'manual' | 'urltest' | 'failover';
	activeServerId?: string;
	filterInclude?: string;
	filterExclude?: string;
	hwidEnabled?: boolean;
	hwid?: string;
	userAgent?: string;
	fallbackDirect?: boolean;
	refreshHours?: number;
	userInfo?: RoutingSubInfo;
	servers: RoutingSubServer[];
	lastUpdated?: string;
	lastError?: string;
}

export interface RoutingGroup {
	id: string;
	name: string;
	mode: 'selector' | 'urltest' | 'failover' | 'chain';
	activeMember?: string;
	members: string[];
	fallbackDirect?: boolean;
}

export interface RoutingRemoteList {
	id?: string;
	name?: string;
	url: string;
}

export interface RoutingRuleScope {
	kind: 'all' | 'devices' | 'policies' | 'segments';
	deviceMacs?: string[];
	policyIds?: string[];
	segments?: string[];
}

export interface RoutingRuleMatch {
	kind: 'all' | 'list';
	presets?: string[];
	entries?: string[];
	geoTags?: RoutingGeoTagRef[];
	remoteLists?: RoutingRemoteList[];
}

export interface RoutingRule {
	id: string;
	name: string;
	enabled: boolean;
	scope: RoutingRuleScope;
	match: RoutingRuleMatch;
	target: string;
}

export interface RoutingConfig {
	enabled: boolean;
	corePreference?: 'auto' | 'sing-box' | 'sing-box-lite';
	settings: RoutingSettings;
	connections: RoutingConnection[];
	subscriptions: RoutingSubscription[];
	groups: RoutingGroup[];
	rules: RoutingRule[];
}

export interface RoutingPreset {
	id: string;
	name: string;
	description: string;
	category: string;
	covers?: string[];
}

export interface RoutingDevice {
	mac: string;
	ip?: string;
	name: string;
	hostname?: string;
	active: boolean;
	registered: boolean;
	policyId?: string;
	policyName?: string;
	access?: string;
	interface?: string;
}

export interface RoutingPolicy {
	id: string;
	description: string;
	mark?: number;
	markHex?: string;
	interfaces?: string[];
}

export interface RoutingSegment {
	id: string;
	description: string;
	kernelIface: string;
	ip?: string;
	cidr?: string;
}

export interface RoutingInterfaceTarget {
	id: string;
	kind: string;
	name: string;
	kernelIface: string;
	ndmsIface?: string;
	available: boolean;
}

export interface RoutingStatus {
	enabled: boolean;
	state: 'stopped' | 'starting' | 'running' | 'error' | 'no_core';
	captureMode?: string;
	activeCore?: string;
	activeCoreVersion?: string;
	recommendedCore: string;
	routerMemMb?: number;
	pid?: number;
	dnsActive: boolean;
	firewallActive: boolean;
	conflicts?: string[];
	warnings?: string[];
	lastError?: string;
	startedAt?: string;
}

export interface RoutingStateResponse {
	status: RoutingStatus;
	config: RoutingConfig;
	presets: RoutingPreset[];
	snapshot: {
		devices: RoutingDevice[];
		policies: RoutingPolicy[];
		segments: RoutingSegment[];
		interfaces: RoutingInterfaceTarget[];
	};
}

export interface RoutingConnectionPreview {
	name: string;
	kind: string;
	protocol: string;
	server: string;
	serverPort: number;
}

export interface RoutingDiagnoseResult {
	input: string;
	normalizedHost: string;
	isIp: boolean;
	deviceName?: string;
	matchedRule?: {
		id: string;
		name: string;
		priority: number;
		reason: string;
	};
	target: string;
	targetLabel: string;
	bypassKernel: boolean;
	explanation: string;
	delayMs?: number;
	exitIp?: string;
	probeError?: string;
}

export interface RoutingLiveConnection {
	id: string;
	network: string;
	sourceIp: string;
	host: string;
	destIp: string;
	destPort: string;
	rule: string;
	chains: string[];
	upload: number;
	download: number;
	start: string;
}

const BASE = '/api/modules/routing';

export const routingApi = {
	routingState: () => request<RoutingStateResponse>(`${BASE}/state`),

	routingToggle: (enabled: boolean) =>
		request<{ status: RoutingStatus; config: RoutingConfig }>(`${BASE}/toggle`, {
			method: 'POST',
			body: JSON.stringify({ enabled })
		}),

	routingUpdateSettings: (payload: { corePreference?: string; settings?: RoutingSettings }) =>
		request<{ status: RoutingStatus; config: RoutingConfig }>(`${BASE}/settings`, {
			method: 'PATCH',
			body: JSON.stringify(payload)
		}),

	routingParseConnection: (source: string) =>
		request<{ items: RoutingConnectionPreview[] }>(`${BASE}/connections/parse`, {
			method: 'POST',
			body: JSON.stringify({ source })
		}),

	routingAddConnection: (payload: { name?: string; source: string; detour?: string }) =>
		request<{ created: RoutingConnection[]; config: RoutingConfig; status: RoutingStatus }>(
			`${BASE}/connections`,
			{
				method: 'POST',
				body: JSON.stringify(payload)
			}
		),

	routingUpdateConnection: (
		id: string,
		payload: { name?: string; source?: string; detour?: string }
	) =>
		request<{ config: RoutingConfig; status: RoutingStatus }>(
			`${BASE}/connections/${encodeURIComponent(id)}`,
			{
				method: 'PATCH',
				body: JSON.stringify(payload)
			}
		),

	routingDeleteConnection: (id: string, force = false) =>
		request<{ config: RoutingConfig; status: RoutingStatus }>(
			`${BASE}/connections/${encodeURIComponent(id)}${force ? '?force=1' : ''}`,
			{ method: 'DELETE' }
		),

	routingCheckConnectionDeps: (id: string) =>
		request<{ dependencies: string[] }>(`${BASE}/connections/${encodeURIComponent(id)}?dryRun=1`, {
			method: 'DELETE'
		}),

	routingAddSubscription: (payload: {
		name: string;
		url: string;
		mode: 'manual' | 'urltest' | 'failover';
		filterInclude?: string;
		filterExclude?: string;
		hwidEnabled?: boolean;
		hwid?: string;
		userAgent?: string;
		fallbackDirect?: boolean;
		refreshHours?: number;
	}) =>
		request<{ subscription: RoutingSubscription; config: RoutingConfig; status: RoutingStatus }>(
			`${BASE}/subscriptions`,
			{
				method: 'POST',
				body: JSON.stringify(payload)
			}
		),

	routingUpdateSubscription: (
		id: string,
		payload: Partial<Omit<RoutingSubscription, 'id' | 'servers' | 'userInfo'>>
	) =>
		request<{ config: RoutingConfig; status: RoutingStatus }>(
			`${BASE}/subscriptions/${encodeURIComponent(id)}`,
			{
				method: 'PATCH',
				body: JSON.stringify(payload)
			}
		),

	routingDeleteSubscription: (id: string, force = false) =>
		request<{ config: RoutingConfig; status: RoutingStatus }>(
			`${BASE}/subscriptions/${encodeURIComponent(id)}${force ? '?force=1' : ''}`,
			{ method: 'DELETE' }
		),

	routingCheckSubscriptionDeps: (id: string) =>
		request<{ dependencies: string[] }>(`${BASE}/subscriptions/${encodeURIComponent(id)}?dryRun=1`, {
			method: 'DELETE'
		}),

	routingAddGroup: (group: Omit<RoutingGroup, 'id'>) =>
		request<{ group: RoutingGroup; config: RoutingConfig; status: RoutingStatus }>(
			`${BASE}/groups`,
			{
				method: 'POST',
				body: JSON.stringify(group)
			}
		),

	routingUpdateGroup: (id: string, group: Partial<Omit<RoutingGroup, 'id'>>) =>
		request<{ config: RoutingConfig; status: RoutingStatus }>(
			`${BASE}/groups/${encodeURIComponent(id)}`,
			{
				method: 'PATCH',
				body: JSON.stringify(group)
			}
		),

	routingDeleteGroup: (id: string, force = false) =>
		request<{ config: RoutingConfig; status: RoutingStatus }>(
			`${BASE}/groups/${encodeURIComponent(id)}${force ? '?force=1' : ''}`,
			{ method: 'DELETE' }
		),

	routingCheckGroupDeps: (id: string) =>
		request<{ dependencies: string[] }>(`${BASE}/groups/${encodeURIComponent(id)}?dryRun=1`, {
			method: 'DELETE'
		}),

	routingGeoTags: () =>
		request<{ geosite: RoutingGeoTagInfo[] | null; geoip: RoutingGeoTagInfo[] | null }>(
			`${BASE}/geodata/tags`
		),

	routingRefreshGeo: (kind: 'geosite' | 'geoip' | 'both' = 'both', tags?: string[]) =>
		request<{
			errors?: string[];
			geosite: RoutingGeoTagInfo[] | null;
			geoip: RoutingGeoTagInfo[] | null;
			status: RoutingStatus;
		}>(`${BASE}/geodata/refresh`, {
			method: 'POST',
			body: JSON.stringify({ kind, tags })
		}),

	routingUploadGeo: (kind: 'geosite' | 'geoip', file: File) => {
		const fd = new FormData();
		fd.append('file', file);
		return uploadFormData<{
			kind: string;
			tagCount: number;
			sliced: number;
			tags: RoutingGeoTagInfo[];
			status: RoutingStatus;
		}>(`${BASE}/geodata/upload?kind=${kind}`, fd);
	},

	routingRefreshSubscription: (id: string) =>
		request<{ subscription: RoutingSubscription; config: RoutingConfig; status: RoutingStatus }>(
			`${BASE}/subscriptions/${encodeURIComponent(id)}/refresh`,
			{ method: 'POST' }
		),

	routingSelectSubServer: (id: string, serverId: string) =>
		request<{ config: RoutingConfig; status: RoutingStatus }>(
			`${BASE}/subscriptions/${encodeURIComponent(id)}/select`,
			{
				method: 'POST',
				body: JSON.stringify({ serverId })
			}
		),

	routingAddRule: (rule: Omit<RoutingRule, 'id'>) =>
		request<{ rule: RoutingRule; config: RoutingConfig; status: RoutingStatus }>(`${BASE}/rules`, {
			method: 'POST',
			body: JSON.stringify(rule)
		}),

	routingUpdateRule: (id: string, rule: Omit<RoutingRule, 'id'>) =>
		request<{ config: RoutingConfig; status: RoutingStatus }>(
			`${BASE}/rules/${encodeURIComponent(id)}`,
			{
				method: 'PATCH',
				body: JSON.stringify(rule)
			}
		),

	routingDeleteRule: (id: string) =>
		request<{ config: RoutingConfig; status: RoutingStatus }>(
			`${BASE}/rules/${encodeURIComponent(id)}`,
			{ method: 'DELETE' }
		),

	routingReorderRules: (ids: string[]) =>
		request<{ config: RoutingConfig; status: RoutingStatus }>(`${BASE}/rules/reorder`, {
			method: 'POST',
			body: JSON.stringify({ ids })
		}),

	routingRefreshLists: () =>
		request<{ updated: number; errors: string[]; status: RoutingStatus }>(`${BASE}/lists/refresh`, {
			method: 'POST'
		}),

	routingLogs: (lines = 200) => request<{ lines: string[] }>(`${BASE}/logs?lines=${lines}`),

	routingClearLogs: () => request<{ success: boolean }>(`${BASE}/logs`, { method: 'DELETE' }),

	routingDiagnose: (payload: { host: string; deviceMac?: string; checkExit?: boolean }) =>
		request<RoutingDiagnoseResult>(`${BASE}/diagnose`, {
			method: 'POST',
			body: JSON.stringify(payload)
		}),

	routingLiveConnections: () =>
		request<{ connections: RoutingLiveConnection[] }>(`${BASE}/connections/live`)
};
