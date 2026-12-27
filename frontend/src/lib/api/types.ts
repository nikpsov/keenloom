/* =========================================================================
   Auth, System, Components & Updates
   ========================================================================= */

export interface AuthStatus {
	authenticated: boolean;
	login?: string;
	expiresIn?: number;
	devMode?: boolean;
	routerModel?: string;
	routerShort?: string;
	hostname?: string;
}

export interface RouterInfo {
	release: string;
	major: number;
	minor: number;
	model: string;
	displayModel?: string;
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
	gatewayIp?: string;
	remoteHost?: string;
	mtu: number;
	state: string;
}

export type ComponentCategory = 'tunnels' | 'routing' | 'tools';
export type ComponentState = 'not_installed' | 'installing' | 'active' | 'disabled' | 'error';

export interface ComponentNavItem {
	group: ComponentCategory;
	order: number;
	label: string;
	href: string;
	icon: string;
	matchPrefixes: string[];
}

export interface ComponentSummary {
	badgeText?: string;
	updateCount?: number;
	activeCount: number;
	totalCount: number;
	health: string;
	counts?: Record<string, number>;
}

export interface ComponentInfo {
	id: string;
	name: string;
	description: string;
	category: ComponentCategory;
	status: string;
	badge?: string;
	requiresOsMajor?: number;
	dependencies?: string[];
	artifactIds?: string[];
	nav?: ComponentNavItem;
	state: ComponentState;
	installed: boolean;
	enabled: boolean;
	installedAt?: string;
	lastError?: string;
	cores?: CoreStatus[];
	summary?: ComponentSummary;
}

export interface SystemInfo {
	version: string;
	commit: string;
	buildDate: string;
	buildBranch?: string;
	hostname: string;
	goArch: string;
	goOS: string;
	entwareArch?: string;
	kernelRelease?: string;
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
	updateBranch?: string;
	effectiveCoresManifestUrl?: string;
	coresManifestBranchTag?: string;
}

export interface ProcessUsage {
	pid: number;
	component: string;
	role: string;
	name: string;
	cpuPct: number;
	rssMb: number;
}

export interface SystemResources {
	cpuCores: number;
	loadAvg?: number[];
	routerCpuPct: number;
	keenloomCpuPct: number;
	memTotalMb: number;
	memUsedMb: number;
	memFreeMb: number;
	keenloomRssMb: number;
	keenloomRssPct: number;
	processes: ProcessUsage[];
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

export interface BackupSectionInfo {
	id: string;
	label: string;
	description: string;
	summary?: string;
	hasSecrets: boolean;
	archDependent?: boolean;
	incompatibleReason?: string;
	hasData: boolean;
	fileCount: number;
	sizeBytes: number;
	moduleId?: string;
}

export interface BackupAppMeta {
	version: string;
	commit?: string;
	branch?: string;
	arch?: string;
	routerModel?: string;
	keeneticOs?: string;
}

export interface BackupUpdateMeta {
	targetVersion?: string;
	targetBranch?: string;
	source?: string;
}

export interface BackupCoreRef {
	engine: string;
	version?: string;
}

export interface BackupManifest {
	formatVersion: number;
	createdAt: string;
	kind: string;
	app: BackupAppMeta;
	updateMeta?: BackupUpdateMeta;
	cores?: BackupCoreRef[];
	sections: BackupSectionInfo[];
}

export interface BackupInspectResult {
	stagingToken: string;
	manifest: BackupManifest;
	sections: BackupSectionInfo[];
	warnings?: string[];
}

export interface SnapshotMeta {
	id: string;
	filename: string;
	createdAt: string;
	kind: string;
	fromVersion: string;
	fromCommit?: string;
	fromBranch?: string;
	targetVersion?: string;
	targetBranch?: string;
	sizeBytes: number;
	sha256: string;
	includesBinaries?: boolean;
	note?: string;
	sections: BackupSectionInfo[];
}

export interface BackupRestoreResult {
	restored: boolean;
	restoredSections: string[];
	restartRequired: boolean;
	autoRestarted: boolean;
	newListenPort?: number;
	warnings?: string[];
	message: string;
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
	updateBranch?: string;
	githubRepo?: string;
	autoSnapshotOnUpdate?: boolean;
	updateMode?: UpdateConnectionMode;
	updateConnection?: string;
	updateDns?: string;
	updateFallbackOnly?: boolean;
	keenDnsCloudEnabled?: boolean;
	keenDnsCloudMode?: 'off' | 'auto' | 'always';
	keenDnsCloudTarget?: string;
	autoSnapshotIncludeBinaries?: boolean;
}

export type UpdateConnectionMode = 'off' | 'auto' | 'always';
export type KeenDNSCloudMode = 'off' | 'auto' | 'always';

export interface KeenDNSCloudStatus {
	mode: KeenDNSCloudMode;
	enabled: boolean;
	active: boolean;
	route: 'off' | 'direct' | 'tunnel' | 'fallback';
	directOk?: boolean;
	tunnelOk?: boolean;
	reason?: string;
	interface?: string;
	addresses: number;
	updatedAt?: number;
	error?: string;
}

export interface KeenDNSCloudConnection {
	id: string;
	label: string;
	group: string;
	available: boolean;
}

export interface KeenDNSCloudPrereqs {
	ipsetBin: boolean;
	netfilterReady: boolean;
}

export interface KeenDNSCloudData {
	mode: KeenDNSCloudMode;
	enabled: boolean;
	target: string;
	supported: boolean;
	prereqs?: KeenDNSCloudPrereqs;
	status: KeenDNSCloudStatus;
	connections: KeenDNSCloudConnection[];
}

export interface UpdateRouteStatus {
	mode: 'direct' | 'auto' | 'always';
	lastRoute?: 'direct' | 'tunnel' | 'proxy';
	detail?: string;
	directOk?: boolean;
	checkedAt?: number;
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

export interface RouterDNSInfo {
	bridgeIp?: string;
	opkgDnsOverride: boolean;
	nameServers?: string[];
	localListeners?: string[];
}

/* =========================================================================
   VK TURN Module
   ========================================================================= */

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
	wanBinding?: { supported: boolean; minimum: string };
	freeBytes?: number;
	roles?: { role: 'server' | 'client'; installed: boolean; installedBytes: number; downloadBytes?: number }[];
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

export type ActivationMode = 'always' | 'auto';

export interface WANInfo {
	id: string;
	description?: string;
	systemName: string;
	address?: string;
	gateway?: string;
	connected?: boolean;
	defaultGw?: boolean;
	type?: string;
}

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
	bindWan?: string;
	healthCheck?: boolean;
	activationMode?: ActivationMode;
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
		health?: string;
		lastProbeAt?: number;
		autoReason?: string;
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

export interface ServerSuggestion {
	name: string;
	engine: 'mrtt' | 'qwdtt';
	udpPort: number;
	wgPort?: number;
	directPort?: number;
	rawPort?: number;
	bindPort?: number;
	subnet: string;
	defaultWorkers: number;
	externalHost?: string;
}

export interface UserPresence {
	online: boolean;
	activeDevices: number;
	downBytes: number;
	upBytes: number;
}

export interface ServerPresence {
	supported: boolean;
	onlineUsers: number;
	users: Record<string, UserPresence>;
}

export interface UserLinkResponse {
	link: string;
	qrDataUrl?: string;
	iosLink?: string;
	iosQrDataUrl?: string;
	iosLinkLabel?: string;
}

/* =========================================================================
   Hub Module
   ========================================================================= */

export type HubNodeProfile = 'admin_only' | 'hub_to_spoke' | 'bidirectional';
export type HubNodeKind = 'keenloom' | 'device';
export type HubClientScope = 'internet_only' | 'hub_lan' | 'all_hub' | 'internet';
export type HubRole = '' | 'hub' | 'spoke';

export interface HubIfaceSubnet {
	name: string;
	description?: string;
	cidr: string;
}

export interface HubWGASC {
	jc?: number;
	jmin?: number;
	jmax?: number;
	s1?: number;
	s2?: number;
	h1?: number;
	h2?: number;
	h3?: number;
	h4?: number;
}

export interface HubNodeMeta {
	model?: string;
	displayModel?: string;
	osVersion?: string;
	keenloomVer?: string;
	keenloomPort?: number;
	ndmsHttpPort?: number;
	remoteAdmin: boolean;
	lastCheckin?: string;
}

export interface HubRemotePeerInfo {
	id: string;
	name: string;
	tunnelIp: string;
	model?: string;
	displayModel?: string;
	modelOverride?: string;
	osVersion?: string;
	keenloomVer?: string;
	online: boolean;
	remoteAdmin: boolean;
	keenloomPort?: number;
	ndmsHttpPort?: number;
	services?: NodeService[];
	subnets?: string[];
	subnetNames?: Record<string, string>;
	virtualSubnet?: string;
	virtualSourceBridge?: string;
	virtualSourceCidr?: string;
	minutesUp?: (number | null)[];
	observedMin?: (number | null)[];
}

export interface HubPendingTransport {
	version: string;
	listenPort: number;
	ascEnabled: boolean;
	asc?: HubWGASC;
	createdAt: string;
}

export interface NodeService {
	target?: string;
	name: string;
	port: number;
	ip?: string;
	icon?: string;
}

export interface HubNodeView {
	services?: NodeService[];
	id: string;
	name: string;
	kind?: HubNodeKind | string;
	clientScope?: HubClientScope | string;
	clientDns?: string;
	portalAccess?: boolean;
	portalAdminLinks?: boolean;
	hasPrivateKey?: boolean;
	enabled: boolean;
	transport: string;
	tunnelIp: string;
	profile: HubNodeProfile | string;
	allowSpokeToSpoke: boolean;
	approvedSubnets?: string[];
	pendingSubnets?: string[];
	subnetNames?: Record<string, string>;
	virtualSubnet?: string;
	virtualSourceBridge?: string;
	virtualSourceCidr?: string;
	modelOverride?: string;
	meta?: HubNodeMeta;
	online: boolean;
	lastHandshake?: number;
	rxBytes?: number;
	txBytes?: number;
	remoteEndpoint?: string;
	transportReady?: boolean;
	minutesUp?: (number | null)[];
	observedMin?: (number | null)[];
}

export interface HubNodeWGConfig {
	nodeId: string;
	name: string;
	kind: HubNodeKind | string;
	filename: string;
	config: string;
	qrCodeDataUrl?: string;
	portalUrl?: string;
	portalHostUrl?: string;
	ascEnabled: boolean;
	hasPrivateKey: boolean;
	allowedIps: string[];
	warnings?: string[];
}

export interface HubPortalNodeView {
	id: string;
	name: string;
	kind: HubNodeKind | string;
	tunnelIp: string;
	profile: HubNodeProfile | string;
	online: boolean;
	model?: string;
	osVersion?: string;
	keenloomVer?: string;
	remoteAdmin?: boolean;
	keenloomPort?: number;
	ndmsHttpPort?: number;
	approvedSubnets?: string[];
	subnetNames?: Record<string, string>;
	virtualSubnet?: string;
	virtualSourceBridge?: string;
	virtualSourceCidr?: string;
	services?: NodeService[];
	minutesUp?: (number | null)[];
	observedMin?: (number | null)[];
}

export interface HubPortalView {
	hubName: string;
	hubTunnelIp: string;
	hubModel?: string;
	hubOsVersion?: string;
	hubKeenloomVer?: string;
	hubKeenloomPort?: number;
	hubNdmsHttpPort?: number;
	hubLocalSubnets?: string[];
	hubSubnetNames?: Record<string, string>;
	hubVirtualSubnet?: string;
	hubServices?: NodeService[];
	portalHost?: string;
	viewerName: string;
	clientScope: HubClientScope | string;
	showAdminLinks: boolean;
	nodes: HubPortalNodeView[];
}

export interface HubPublicView {
	name: string;
	externalHost: string;
	portalHost?: string;
	hubSubnet: string;
	controlPort: number;
	localSubnets: string[];
	autoApproveSubnets: boolean;
	allowSpokeToSpoke: boolean;
	modelOverride?: string;
	wgEnabled: boolean;
	wgIface?: string;
	wgListenPort?: number;
	wgPublicKey?: string;
	wgAscEnabled?: boolean;
	hasSavedAsc?: boolean;
	wgAsc?: HubWGASC;
	wgSavedAsc?: HubWGASC;
	pendingTransport?: HubPendingTransport;
	services?: NodeService[];
	nodes: HubNodeView[];
}

export type HubViaMode = 'gateway' | 'transit' | 'custom';

export interface HubSpokeView {
	enabled: boolean;
	hubName: string;
	hubHost: string;
	hubModel?: string;
	hubDisplayModel?: string;
	hubModelOverride?: string;
	hubOsVersion?: string;
	hubKeenloomVer?: string;
	hubKeenloomPort?: number;
	hubNdmsHttpPort?: number;
	viaExitIface?: string;
	viaExitName?: string;
	viaMode?: HubViaMode | string;
	endpointOverride?: string;
	effectiveEndpoint?: string;
	transport: string;
	port: number;
	hubTunIp: string;
	nodeTunIp: string;
	profile: string;
	allowRemoteAdmin: boolean;
	allowSpokeToSpoke: boolean;
	localSubnets: string[];
	hubSubnets: string[];
	hubServices?: NodeService[];
	hubSubnetNames?: Record<string, string>;
	hubVirtualSubnet?: string;
	remoteNodeSubnets: string[];
	remotePeers?: HubRemotePeerInfo[];
	virtualSubnet?: string;
	ndmsIface?: string;
	asc?: HubWGASC;
	pendingTransport?: HubPendingTransport;
	online: boolean;
	lastCheckin?: string;
	lastError?: string;
}

export interface HubStatusView {
	role: HubRole | string;
	hasWireGuard: boolean;
	localSubnets: HubIfaceSubnet[];
	hub?: HubPublicView;
	spoke?: HubSpokeView;
}

export interface HubSuggestView {
	externalHost: string;
	hubSubnet: string;
	wgPort: number;
	controlPort: number;
	hasWireGuard: boolean;
	localSubnets: HubIfaceSubnet[];
}

export interface HubDecodedInvite {
	invite: {
		hubName: string;
		nodeName: string;
		host: string;
		hubLanIp?: string;
		transport: string;
		port: number;
		hubTunIp: string;
		nodeTunIp: string;
		hubSubnets?: string[];
		profile: string;
		asc?: HubWGASC;
	};
	localSubnets: HubIfaceSubnet[];
	conflictingCidrs?: string[];
	hasWireGuard: boolean;
	suggestedSubnets?: string[];
	suggestedVirtualSubnet?: string;
	availableExits?: ExitDescriptor[];
}
