import { APIError, request, uploadFormData } from './client';
import type {
	AuthStatus,
	BackupInspectResult,
	BackupRestoreResult,
	BackupSectionInfo,
	ComponentInfo,
	ExternalHostInfo,
	KeenDNSCloudData,
	KeenDNSCloudMode,
	PolicyInfo,
	RouterDNSInfo,
	Settings,
	SnapshotMeta,
	SystemInfo,
	SystemResources,
	UpdateBranchesResponse,
	UpdateInfo,
	UpdateRouteStatus,
	WANInfo
} from './types';

export interface ResourceRecording {
	active: boolean;
	started: number;
	samples: number;
	truncated: boolean;
	points: { at: number; cpu: number; rss: number; routerCpu: number; available: number; heap: number }[] | null;
	processes: {
		pid: number; role: string; samples: number; cpuSamples: number;
		meanCpu: number; peakCpu: number; meanRss: number; peakRss: number;
	}[] | null;
	storage: { writes: number; skipped: number; bytes: number; errors: number };
	runtime: { heapBytes: number; releasedBytes: number; goroutines: number; gc: number; gcSeconds: number };
}

export const systemApi = {
	recording: (action?: 'start' | 'stop' | 'clear') =>
		action
			? request<ResourceRecording>(`/api/system/recording/${action}`, { method: 'POST' })
			: request<ResourceRecording>('/api/system/recording'),
	authStatus: () => request<AuthStatus>('/api/auth/status'),
	login: (login: string, password: string) =>
		request<{ success: boolean; login: string }>('/api/auth/login', {
			method: 'POST',
			body: JSON.stringify({ login, password })
		}),
	logout: () => request<{ success: boolean }>('/api/auth/logout', { method: 'POST' }),

	systemInfo: () => request<SystemInfo>('/api/system/info'),
	systemResources: () => request<SystemResources>('/api/system/resources'),
	systemLogs: (tail = 200) => request<{ lines: string[] }>(`/api/system/logs?tail=${tail}`),
	detectExternalHost: () => request<ExternalHostInfo>('/api/system/external-host'),
	dnsInfo: () => request<RouterDNSInfo>('/api/system/dns-info'),
	listPolicies: () => request<{ policies: PolicyInfo[]; wans: WANInfo[] }>('/api/ndms/policies'),
	restartService: () =>
		request<{ restarting: boolean; message: string }>('/api/system/restart', { method: 'POST' }),

	getSettings: () => request<Settings>('/api/settings'),
	getKeenDNSCloud: () => request<KeenDNSCloudData>('/api/system/keendns-cloud'),
	putKeenDNSCloud: (payload: { mode: KeenDNSCloudMode; target: string }) =>
		request<KeenDNSCloudData>('/api/system/keendns-cloud', {
			method: 'PUT',
			body: JSON.stringify(payload)
		}),
	getUpdateRouteStatus: () => request<UpdateRouteStatus>('/api/system/update/route-status'),
	listUpdateConnections: () =>
		request<{ id: string; label: string; group: string; available: boolean }[]>('/api/system/update/connections'),
	patchSettings: (patch: Partial<Settings>) =>
		request<{ settings: Settings; restartRequired: boolean }>('/api/settings', {
			method: 'PATCH',
			body: JSON.stringify(patch)
		}),

	listComponents: () => request<ComponentInfo[]>('/api/components'),
	refreshComponents: () => request<ComponentInfo[]>('/api/components/refresh', { method: 'POST' }),
	installComponent: (id: string, artifacts?: string[]) =>
		request<ComponentInfo>(`/api/components/${encodeURIComponent(id)}/install`, {
			method: 'POST',
			body: JSON.stringify(artifacts ? { artifacts } : {})
		}),
	uninstallComponent: (id: string, purgeData = false) =>
		request<ComponentInfo>(`/api/components/${encodeURIComponent(id)}/uninstall`, {
			method: 'POST',
			body: JSON.stringify({ purgeData })
		}),
	enableComponent: (id: string) =>
		request<ComponentInfo>(`/api/components/${encodeURIComponent(id)}/enable`, { method: 'POST' }),
	disableComponent: (id: string) =>
		request<ComponentInfo>(`/api/components/${encodeURIComponent(id)}/disable`, { method: 'POST' }),
	installComponentArtifact: (id: string, engine: string, role = '') =>
		request<unknown>(
			`/api/components/${encodeURIComponent(id)}/artifacts/${encodeURIComponent(engine)}/install${role ? `?role=${role}` : ''}`,
			{ method: 'POST' }
		),
	uploadComponentArtifact: (id: string, engine: string, file: File) => {
		const fd = new FormData();
		fd.append('file', file);
		return uploadFormData<unknown>(
			`/api/components/${encodeURIComponent(id)}/artifacts/${encodeURIComponent(engine)}/upload`,
			fd
		);
	},
	deleteComponentArtifact: (id: string, engine: string, role = '') =>
		request<{ success: boolean }>(
			`/api/components/${encodeURIComponent(id)}/artifacts/${encodeURIComponent(engine)}${role ? `?role=${role}` : ''}`,
			{ method: 'DELETE' }
		),

	listUpdateBranches: () => request<UpdateBranchesResponse>('/api/system/update/branches'),
	checkSelfUpdate: (branch?: string, cached = false) => {
		const params = new URLSearchParams();
		if (branch) params.set('branch', branch);
		if (cached) params.set('cached', '1');
		const qs = params.toString();
		return request<UpdateInfo>(qs ? `/api/system/update?${qs}` : '/api/system/update');
	},
	updateChangelog: (branch?: string) =>
		request<{ branch: string; markdown: string }>(
			branch
				? `/api/system/update/changelog?branch=${encodeURIComponent(branch)}`
				: '/api/system/update/changelog'
		),
	applySelfUpdate: (opts?: { branch?: string; force?: boolean; saveBranch?: boolean }) =>
		request<{
			updated: boolean;
			attempt?: string;
			started?: string;
			commit?: string;
			route?: UpdateRouteStatus['lastRoute'];
			version?: string;
			branch?: string;
			snapshotId?: string;
			snapshotWarning?: string;
			message: string;
		}>('/api/system/update/apply', {
			method: 'POST',
			body: JSON.stringify(opts ?? {})
		}),

	backupSections: () => request<{ sections: BackupSectionInfo[] }>('/api/system/backups/sections'),
	exportBackup: async (sections: string[]): Promise<{ blob: Blob; filename: string }> => {
		const res = await fetch('/api/system/backups/export', {
			method: 'POST',
			credentials: 'same-origin',
			headers: {
				'Content-Type': 'application/json',
				'X-Requested-With': 'keenloom'
			},
			body: JSON.stringify({ sections })
		});
		if (!res.ok) {
			const body: Record<string, unknown> = await res.json().catch(() => ({}));
			throw new APIError(
				res.status,
				typeof body.error === 'string' ? body.error : `HTTP ${res.status}`,
				typeof body.code === 'string' ? body.code : 'EXPORT_FAILED'
			);
		}
		const cd = res.headers.get('Content-Disposition') ?? '';
		const match = /filename="([^"]+)"/.exec(cd);
		const filename = match?.[1] ?? 'keenloom-backup.tar.gz';
		const blob = await res.blob();
		return { blob, filename };
	},
	inspectBackup: (file: File) => {
		const fd = new FormData();
		fd.append('file', file);
		return uploadFormData<BackupInspectResult>('/api/system/backups/inspect', fd);
	},
	restoreBackup: (payload: { stagingToken?: string; snapshotId?: string; sections: string[] }) =>
		request<BackupRestoreResult>('/api/system/backups/restore', {
			method: 'POST',
			body: JSON.stringify(payload)
		}),
	listSnapshots: () => request<{ snapshots: SnapshotMeta[]; retention: number }>('/api/system/snapshots'),
	deleteSnapshot: (id: string) =>
		request<{ deleted: boolean }>(`/api/system/snapshots/${encodeURIComponent(id)}`, {
			method: 'DELETE'
		})
};
