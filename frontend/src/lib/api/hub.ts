import { request } from './client';
import type {
	HubDecodedInvite,
	HubNodeView,
	HubNodeWGConfig,
	HubPortalView,
	HubStatusView,
	HubSuggestView
} from './types';

export const hubApi = {
	hubPortal: () => request<HubPortalView>('/api/portal/hub/data'),
	hubStatus: () => request<HubStatusView>('/api/modules/hub/status'),
	hubLogs: (tail = 200) => request<{ lines: string[] | null }>(`/api/modules/hub/logs?tail=${tail}`),
	hubSuggest: () => request<HubSuggestView>('/api/modules/hub/suggest'),

	hubCreate: (payload: Record<string, unknown>) =>
		request<HubStatusView>('/api/modules/hub/hub', {
			method: 'POST',
			body: JSON.stringify(payload)
		}),
	hubUpdate: (payload: Record<string, unknown>) =>
		request<HubStatusView>('/api/modules/hub/hub', {
			method: 'PATCH',
			body: JSON.stringify(payload)
		}),
	hubDelete: () => request<{ ok: boolean }>('/api/modules/hub/hub', { method: 'DELETE' }),
	hubApplyPendingTransport: () =>
		request<HubStatusView>('/api/modules/hub/hub/transport/apply', { method: 'POST' }),
	hubCancelPendingTransport: () =>
		request<HubStatusView>('/api/modules/hub/hub/transport/cancel', { method: 'POST' }),

	hubAddNode: (payload: {
		services?: HubNodeView['services'];
		name: string;
		kind?: string;
		clientScope?: string;
		clientDns?: string;
		portalAccess?: boolean;
		portalAdminLinks?: boolean;
		approvedSubnets?: string[];
		wgPublicKey?: string;
		modelOverride?: string;
		transport?: string;
		profile?: string;
		allowSpokeToSpoke?: boolean;
	}) =>
		request<{ node: HubNodeView; invite: string }>('/api/modules/hub/hub/nodes', {
			method: 'POST',
			body: JSON.stringify(payload)
		}),
	hubUpdateNode: (id: string, payload: Record<string, unknown>) =>
		request<HubNodeView>(`/api/modules/hub/hub/nodes/${encodeURIComponent(id)}`, {
			method: 'PATCH',
			body: JSON.stringify(payload)
		}),
	hubApproveNodeSubnets: (id: string, approve: boolean) =>
		request<{ approvedSubnets?: string[]; pendingSubnets?: string[] }>(
			`/api/modules/hub/hub/nodes/${encodeURIComponent(id)}/approve-subnets`,
			{
				method: 'POST',
				body: JSON.stringify({ approve })
			}
		),
	hubDeleteNode: (id: string) =>
		request<{ ok: boolean }>(`/api/modules/hub/hub/nodes/${encodeURIComponent(id)}`, {
			method: 'DELETE'
		}),
	hubNodeInvite: (id: string) =>
		request<{ invite: string }>(`/api/modules/hub/hub/nodes/${encodeURIComponent(id)}/invite`),
	hubNodeWGConfig: (id: string, iface?: string) => {
		const qs = iface ? `?iface=${encodeURIComponent(iface)}` : '';
		return request<HubNodeWGConfig>(`/api/modules/hub/hub/nodes/${encodeURIComponent(id)}/wg-config${qs}`);
	},
	hubRotateNodeKey: (id: string) =>
		request<{ id: string; hasPrivateKey: boolean }>(
			`/api/modules/hub/hub/nodes/${encodeURIComponent(id)}/rotate-key`,
			{ method: 'POST' }
		),

	hubDecodeInvite: (invite: string) =>
		request<HubDecodedInvite>('/api/modules/hub/invite/decode', {
			method: 'POST',
			body: JSON.stringify({ invite })
		}),
	hubConnectSpoke: (payload: {
		invite: string;
		localSubnets?: string[];
		allowRemoteAdmin?: boolean;
		virtualSubnet?: string;
		viaExitIface?: string;
		viaExitName?: string;
		viaMode?: string;
		endpointOverride?: string;
	}) =>
		request<HubStatusView>('/api/modules/hub/spoke/connect', {
			method: 'POST',
			body: JSON.stringify(payload)
		}),
	hubUpdateSpoke: (payload: Record<string, unknown>) =>
		request<HubStatusView>('/api/modules/hub/spoke', {
			method: 'PATCH',
			body: JSON.stringify(payload)
		}),
	hubToggleSpoke: (enabled: boolean) =>
		request<HubStatusView>('/api/modules/hub/spoke/toggle', {
			method: 'POST',
			body: JSON.stringify({ enabled })
		}),
	hubDisconnectSpoke: () => request<{ ok: boolean }>('/api/modules/hub/spoke', { method: 'DELETE' }),
	hubTriggerCheckin: () => request<HubStatusView>('/api/modules/hub/spoke/checkin', { method: 'POST' })
};
