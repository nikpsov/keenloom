<script lang="ts">
	import { onDestroy, onMount } from 'svelte';
	import {
		api,
		type HubNodeView,
		type HubPortalView,
		type HubRemotePeerInfo,
		type HubStatusView,
		type NodeService
	} from '$lib/api';
	import { app } from '$lib/app.svelte';
	import { copyText } from '$lib/clipboard';
	import { hubStore } from '$lib/hub.svelte';
	import { theme } from '$lib/theme.svelte';
	import { ui } from '$lib/ui.svelte';
	import ComponentGuard from '$lib/components/ComponentGuard.svelte';
	import InfoTip from '$lib/components/InfoTip.svelte';
	import CopyButton from '$lib/components/ui/CopyButton.svelte';
	import Icon from '$lib/components/ui/Icon.svelte';
	import LiveLogModal from '$lib/components/ui/LiveLogModal.svelte';
	import MoreMenu from '$lib/components/ui/MoreMenu.svelte';
	import HubFormModal from '$lib/features/hub/HubFormModal.svelte';
	import HubNodeModal from '$lib/features/hub/HubNodeModal.svelte';
	import InviteModal from '$lib/features/hub/InviteModal.svelte';
	import WGConfigModal from '$lib/features/hub/WGConfigModal.svelte';
	import ServiceIcon from '$lib/features/hub/ServiceIcon.svelte';
	import Uptime from '$lib/features/hub/Uptime.svelte';
	import { detectedModel, serviceLink, virtualSource } from '$lib/features/hub/services';
	import SpokeFormModal from '$lib/features/hub/SpokeFormModal.svelte';
	import { isAscActive, profileLabel } from '$lib/features/hub/asc';
	import { createPoller, createVisibleRefresh } from '$lib/utils/async';
	import { getErrorMessage } from '$lib/utils/errors';
	import { formatBytes, stripMask } from '$lib/utils/format';

	let { portal = false }: { portal?: boolean } = $props();

	let busy = $state(false);
	let portalData = $state<HubPortalView | null>(null);
	let portalLoading = $state(true);
	let portalRefreshing = $state(false);
	let portalError = $state('');

	function portalToStatus(p: HubPortalView): HubStatusView {
		return {
			role: 'hub',
			hasWireGuard: true,
			localSubnets: [],
			hub: {
				name: p.hubName,
				externalHost: '',
				portalHost: p.portalHost,
				hubSubnet: `${p.hubTunnelIp}/24`,
				controlPort: 0,
				localSubnets: p.hubLocalSubnets ?? [],
				services: p.hubServices ?? [],
				autoApproveSubnets: false,
				allowSpokeToSpoke: false,
				wgEnabled: true,
				wgAscEnabled: false,
				hasSavedAsc: false,
				nodes: (p.nodes ?? []).map((n) => ({
					id: n.id,
					name: n.name,
					kind: n.kind,
					enabled: true,
					online: n.online,
					transport: 'ndms-wg',
					tunnelIp: n.tunnelIp,
					profile: n.profile,
					allowSpokeToSpoke: false,
					approvedSubnets: n.approvedSubnets,
					subnetNames: n.subnetNames,
					virtualSubnet: n.virtualSubnet,
					virtualSourceBridge: n.virtualSourceBridge,
					virtualSourceCidr: n.virtualSourceCidr,
					services: n.services ?? [],
					minutesUp: n.minutesUp,
					observedMin: n.observedMin,
					meta: {
						displayModel: n.model,
						osVersion: n.osVersion,
						keenloomVer: n.keenloomVer,
						remoteAdmin: Boolean(p.showAdminLinks && n.remoteAdmin),
						keenloomPort: n.keenloomPort,
						ndmsHttpPort: n.ndmsHttpPort
					}
				}))
			}
		};
	}

	async function loadPortal(silent = false) {
		if (!silent) portalLoading = true;
		portalRefreshing = true;
		portalError = '';
		try {
			const res = await api.hubPortal();
			if (!res || !res.hubName) {
				throw new Error('Сервер вернул пустой ответ страницы быстрого доступа. Обновите страницу.');
			}
			portalData = res;
		} catch (err) {
			portalError = getErrorMessage(err);
		} finally {
			portalLoading = false;
			portalRefreshing = false;
		}
	}

	const status = $derived<HubStatusView | null>(portal ? (portalData ? portalToStatus(portalData) : null) : hubStore.status);
	const suggest = $derived(portal ? null : hubStore.suggest);
	const initialLoading = $derived(portal ? portalLoading : !hubStore.loaded);

	// Навигация и фильтры нового рабочего пространства
	const tabs = $derived(portal ? ['Моя сеть', 'Ссылки'] : ['Моя сеть', 'Ссылки', 'Управление']);
	let tab = $state(0);
	let selectedId = $state('');
	let expandedId = $state('');
	let query = $state('');
	let nodeFilter = $state('all');
	let groupLinksByNode = $state(loadGroupLinks());
	let attentionOnly = $state(false);
	let favorites = $state<string[]>(loadFavorites());

	function loadGroupLinks(): boolean {
		try {
			const raw = localStorage.getItem('kl_hub_links_grouped');
			return raw === null ? true : raw === '1';
		} catch {
			return true;
		}
	}

	function toggleGroupLinks() {
		groupLinksByNode = !groupLinksByNode;
		try {
			localStorage.setItem('kl_hub_links_grouped', groupLinksByNode ? '1' : '0');
		} catch {
			// игнорируем ошибки storage
		}
	}

	function loadFavorites(): string[] {
		try {
			const raw = localStorage.getItem('kl_hub_fav_links');
			return raw ? JSON.parse(raw) : [];
		} catch {
			return [];
		}
	}

	function toggleFavorite(key: string) {
		favorites = favorites.includes(key) ? favorites.filter((k) => k !== key) : [...favorites, key];
		try {
			localStorage.setItem('kl_hub_fav_links', JSON.stringify(favorites));
		} catch {
			// игнорируем ошибки storage
		}
	}

	// Состояние модалок (логика форм вынесена в lib/features/hub/*)
	let hubModalOpen = $state(false);
	let hubModalMode = $state<'create' | 'edit'>('create');
	let hubModalTab = $state<'main' | 'net' | 'links'>('main');
	let hubModalAddLink = $state(false);
	let hubModalEditServiceIdx = $state<number | null>(null);

	let spokeModalOpen = $state(false);
	let spokeModalMode = $state<'join' | 'edit'>('join');

	let nodeModalOpen = $state(false);
	let editingNode = $state<HubNodeView | null>(null);
	let nodeModalTab = $state<0 | 1>(0);
	let nodeModalAddOnOpen = $state(false);
	let nodeModalEditServiceIdx = $state<number | null>(null);

	let inviteOpen = $state(false);
	let inviteTitle = $state('');
	let inviteText = $state('');

	let wgConfigOpen = $state(false);
	let wgConfigNodeId = $state('');
	let wgConfigTitle = $state('');

	function isDeviceNode(n: HubNodeView): boolean {
		return n.kind === 'device';
	}

	function isManagedNode(n: HubNodeView): boolean {
		return !n.kind || n.kind === 'keenloom';
	}

	function derivePortalIP(hubSubnet?: string): string {
		const raw = (hubSubnet || '').trim();
		const [ipPart, maskPart] = raw.split('/');
		const octets = (ipPart || '').split('.').map((p) => Number(p));
		if (octets.length !== 4 || octets.some((n) => !Number.isInteger(n) || n < 0 || n > 255)) {
			return '10.100.0.254';
		}
		const prefix = maskPart !== undefined && maskPart !== '' ? Number(maskPart) : 24;
		if (!Number.isInteger(prefix) || prefix < 0 || prefix > 30) {
			return `${octets[0]}.${octets[1]}.${octets[2]}.254`;
		}
		const ipNum = (((octets[0] << 24) >>> 0) | (octets[1] << 16) | (octets[2] << 8) | octets[3]) >>> 0;
		const mask = prefix === 0 ? 0 : (0xffffffff << (32 - prefix)) >>> 0;
		const portalNum = (((ipNum & mask) | (~mask >>> 0)) - 1) >>> 0;
		return `${(portalNum >>> 24) & 255}.${(portalNum >>> 16) & 255}.${(portalNum >>> 8) & 255}.${portalNum & 255}`;
	}

	const portalIP = $derived(status?.hub ? derivePortalIP(status.hub.hubSubnet) : '');
	const portalHost = $derived(status?.hub?.portalHost?.trim() || '');

	function clientScopeLabel(scope?: string): string {
		if (scope === 'internet_only') return 'Только интернет';
		if (scope === 'all_hub') return 'Вся сеть Хаба';
		if (scope === 'internet') return 'Интернет и сеть';
		return 'Сеть Хаба';
	}

	let logOpen = $state(false);

	function localBridgeName(cidr: string): string {
		const sub = status?.localSubnets?.find((s) => s.cidr === cidr);
		return sub?.description?.trim() || sub?.name || '';
	}

	function conflictLocalSubnet(hubSubnets: string[]) {
		return status?.localSubnets?.find((s) => hubSubnets.includes(s.cidr));
	}

	function formatOSVersion(raw?: string): string {
		const text = raw?.trim();
		if (!text) return '—';
		const parts = text.match(/^(\d+)\.(\d+)\.C\.(\d+)\.\d+-\d+$/);
		return parts ? parts.slice(1).map(Number).join('.') : text;
	}

	function formatVersions(n: HubNodeView): string {
		const parts: string[] = [];
		if (n.meta?.keenloomVer?.trim()) parts.push(`[KL] ${n.meta.keenloomVer.trim()}`);
		if (n.meta?.osVersion?.trim()) parts.push(`[OS] ${formatOSVersion(n.meta.osVersion)}`);
		return parts.join(' · ');
	}

	function resolvedVirtualSourceCidr(n: HubNodeView): string {
		if (n.virtualSourceCidr) return n.virtualSourceCidr;
		if (n.virtualSourceBridge && n.subnetNames) {
			const match = Object.entries(n.subnetNames).find(([, name]) => name === n.virtualSourceBridge);
			if (match) return match[0];
		}
		return '';
	}

	function hasStandaloneVirtual(n: HubNodeView): boolean {
		if (!n.virtualSubnet) return false;
		const src = virtualSource(n) || resolvedVirtualSourceCidr(n);
		return !src || !(n.approvedSubnets ?? []).includes(src);
	}

	function formatCheckinAge(iso?: string): string {
		if (!iso) return '';
		const ts = Date.parse(iso);
		if (!Number.isFinite(ts) || ts <= 0) return '';
		const diffSec = Math.max(0, Math.floor((Date.now() - ts) / 1000));
		if (diffSec < 60) return `${diffSec} с назад`;
		const mins = Math.floor(diffSec / 60);
		if (mins < 60) return `${mins} мин назад`;
		const hrs = Math.floor(mins / 60);
		return `${hrs} ч назад`;
	}

	function subnetTitle(n: HubNodeView, cidr: string): string {
		return n.subnetNames?.[cidr] || (n.id === 'hub' ? localBridgeName(cidr) : '') || 'Сеть узла';
	}

	/** Обёртка для асинхронных действий с общим флагом `busy` и уведомлением об ошибке. */
	async function runBusy(action: () => Promise<void>) {
		if (busy) return;
		busy = true;
		try {
			await action();
		} catch (err) {
			app.notifyError(getErrorMessage(err));
		} finally {
			busy = false;
		}
	}

	async function refreshSilent() {
		try {
			await hubStore.refresh();
		} catch (err) {
			app.notifyError(getErrorMessage(err));
		}
	}

	const statusPoller = createPoller(async () => {
		if (!hubStore.status?.role) return;
		try {
			await hubStore.refresh();
		} catch {
			// игнорируем фоновые ошибки опроса
		}
	}, 20_000);

	onMount(() => {
		if (portal) {
			void loadPortal(false);
			const onVisible = () => {
				if (document.visibilityState === 'visible') void loadPortal(true);
			};
			document.addEventListener('visibilitychange', onVisible);
			return () => document.removeEventListener('visibilitychange', onVisible);
		}
		void hubStore.ensureLoaded().catch((err) => app.notifyError(getErrorMessage(err)));
		const events = createVisibleRefresh(refreshSilent);
		const offUpd = app.onSSE('hub.updated', events.schedule);
		const offNode = app.onSSE('hub.node.changed', events.schedule);
		statusPoller.start();
		return () => {
			offUpd();
			offNode();
			events.cancel();
			statusPoller.stop();
		};
	});

	onDestroy(() => {
		statusPoller.stop();
	});

	function openCreateHub() {
		hubModalMode = 'create';
		hubModalTab = 'main';
		hubModalAddLink = false;
		hubModalEditServiceIdx = null;
		hubModalOpen = true;
	}

	function openEditHub(initialTab: 'main' | 'net' | 'links' = 'main', addLink = false, editServiceIdx: number | null = null) {
		hubModalMode = 'edit';
		hubModalTab = initialTab;
		hubModalAddLink = addLink;
		hubModalEditServiceIdx = editServiceIdx;
		hubModalOpen = true;
	}

	function openJoinHub() {
		spokeModalMode = 'join';
		spokeModalOpen = true;
	}

	function openEditSpoke() {
		spokeModalMode = 'edit';
		spokeModalOpen = true;
	}

	function openAddNode() {
		editingNode = null;
		nodeModalTab = 0;
		nodeModalAddOnOpen = false;
		nodeModalEditServiceIdx = null;
		nodeModalOpen = true;
	}

	function openEditNode(node: HubNodeView, initialTab: 0 | 1 = 0, addLink = false, editServiceIdx: number | null = null) {
		if (node.id === 'hub' && status?.hub) {
			openEditHub(initialTab === 1 ? 'links' : 'main', addLink, editServiceIdx);
			return;
		}
		editingNode = node;
		nodeModalTab = initialTab;
		nodeModalAddOnOpen = addLink;
		nodeModalEditServiceIdx = editServiceIdx;
		nodeModalOpen = true;
	}

	async function handleNodeCreated(res: { node: HubNodeView; invite: string }) {
		if (!isManagedNode(res.node)) {
			openNodeWGConfig(res.node);
		} else {
			inviteTitle = `Ссылка подключения — ${res.node.name}`;
			inviteText = res.invite;
			inviteOpen = true;
		}
		await refreshSilent();
	}

	async function openNodeInvite(node: HubNodeView) {
		await runBusy(async () => {
			const res = await api.hubNodeInvite(node.id);
			inviteTitle = `Ссылка подключения — ${node.name}`;
			inviteText = res.invite;
			inviteOpen = true;
		});
	}

	function openNodeWGConfig(node: HubNodeView) {
		wgConfigNodeId = node.id;
		wgConfigTitle = `QR-код и конфиг — ${node.name}`;
		wgConfigOpen = true;
	}

	async function handleRotateNodeKey(node: HubNodeView) {
		const ok = await ui.confirm({
			title: `Перевыпустить ключ для «${node.name}»?`,
			message: 'Старый ключ WireGuard будет немедленно отозван. Потребуется заново отсканировать QR-код или загрузить новый .conf.',
			confirmLabel: 'Перевыпустить',
			danger: true
		});
		if (!ok) return;
		await runBusy(async () => {
			await api.hubRotateNodeKey(node.id);
			app.notifySuccess(`Ключ для «${node.name}» обновлён`);
			await refreshSilent();
			openNodeWGConfig(node);
		});
	}

	async function handleApplyPendingTransport() {
		const hub = status?.hub;
		if (!hub?.pendingTransport) return;
		const managed = hub.nodes.filter(isManagedNode);
		const manualCount = hub.nodes.length - managed.length;
		const ready = managed.filter((n) => n.transportReady).length;
		const total = managed.length;
		if (ready < total || manualCount > 0) {
			const parts: string[] = [];
			if (ready < total) {
				parts.push(`К переходу готовы ${ready} из ${total} узлов Keenloom. Несинхронизированные узлы потребуют обновления ссылки klhub:// вручную.`);
			}
			if (manualCount > 0) {
				parts.push(`Подключённых устройств (телефонов и ПК): ${manualCount} — для них потребуется обновить .conf или QR-код вручную.`);
			}
			const ok = await ui.confirm({
				title: 'Применить переход сейчас?',
				message: parts.join(' '),
				confirmLabel: 'Применить',
				danger: true
			});
			if (!ok) return;
		}
		await runBusy(async () => {
			const next = await api.hubApplyPendingTransport();
			hubStore.setStatus(next);
			app.notifySuccess('Переход транспорта Хаба применён — готовые узлы переподключатся автоматически');
		});
	}

	async function handleCancelPendingTransport() {
		await runBusy(async () => {
			const next = await api.hubCancelPendingTransport();
			hubStore.setStatus(next);
			app.notify('Запланированный переход транспорта отменён');
		});
	}

	async function handleDeleteHub() {
		const ok = await ui.confirm({
			title: 'Удалить хаб?',
			message: 'Все подключённые узлы потеряют связь с Хабом. Интерфейс WireGuard и маршруты Хаба будут удалены.',
			confirmLabel: 'Удалить хаб',
			danger: true
		});
		if (!ok) return;
		await runBusy(async () => {
			await api.hubDelete();
			app.notifySuccess('Хаб удалён');
			await refreshSilent();
			void app.refreshComponents();
		});
	}

	async function handleApproveSubnets(node: HubNodeView, approve: boolean) {
		await runBusy(async () => {
			await api.hubApproveNodeSubnets(node.id, approve);
			app.notifySuccess(approve ? `Подсети узла «${node.name}» одобрены` : `Запрос узла «${node.name}» отклонён`);
			await refreshSilent();
		});
	}

	async function handleDeleteNode(node: HubNodeView) {
		const device = isDeviceNode(node);
		const ok = await ui.confirm({
			title: device ? `Удалить устройство «${node.name}»?` : `Удалить узел «${node.name}»?`,
			message: device
				? 'Устройство потеряет доступ к Хабу, а его ключ WireGuard перестанет работать.'
				: 'Узел будет отключён от Хаба, а его маршруты — удалены.',
			confirmLabel: 'Удалить',
			danger: true
		});
		if (!ok) return;
		await runBusy(async () => {
			await api.hubDeleteNode(node.id);
			app.notifySuccess(device ? `Устройство «${node.name}» удалено` : `Узел «${node.name}» удалён`);
			await refreshSilent();
		});
	}

	async function handleToggleNodeEnabled(node: HubNodeView) {
		await runBusy(async () => {
			await api.hubUpdateNode(node.id, { enabled: !node.enabled });
			app.notify(node.enabled ? `Узел «${node.name}» выключен` : `Узел «${node.name}» включён`);
			await refreshSilent();
		});
	}

	async function handleToggleSpoke(nextEnabled: boolean) {
		await runBusy(async () => {
			const next = await api.hubToggleSpoke(nextEnabled);
			hubStore.setStatus(next);
			app.notify(nextEnabled ? 'Подключение к Хабу включено' : 'Подключение к Хабу приостановлено');
			void app.refreshComponents();
		});
	}

	async function handleSpokeCheckin() {
		await runBusy(async () => {
			const next = await api.hubTriggerCheckin();
			hubStore.setStatus(next);
			app.notifySuccess('Синхронизация выполнена');
		});
	}

	async function handleDisconnectSpoke() {
		const ok = await ui.confirm({
			title: 'Отключиться от Хаба?',
			message: 'Интерфейс подключения и маршруты Хаба на этом роутере будут удалены.',
			confirmLabel: 'Отключиться',
			danger: true
		});
		if (!ok) return;
		await runBusy(async () => {
			await api.hubDisconnectSpoke();
			app.notifySuccess('Роутер отключён от Хаба');
			await refreshSilent();
			void app.refreshComponents();
		});
	}

	// Представление узла «Дом» (Хаб) для списка «Моя сеть»
	const hubAsNode = $derived.by<HubNodeView | null>(() => {
		if (status?.role === 'hub' && status.hub) {
			const h = status.hub;
			const names: Record<string, string> = {};
			for (const cidr of h.localSubnets ?? []) {
				const br = localBridgeName(cidr);
				if (br) names[cidr] = br;
			}
			return {
				id: 'hub',
				name: h.name,
				enabled: true,
				online: true,
				transport: isAscActive(h.wgAsc) ? 'AWG' : 'WG',
				tunnelIp: stripMask(h.hubSubnet),
				profile: 'bidirectional',
				allowSpokeToSpoke: h.allowSpokeToSpoke,
				modelOverride: h.modelOverride,
				approvedSubnets: h.localSubnets ?? [],
				subnetNames: portal && portalData?.hubSubnetNames ? portalData.hubSubnetNames : names,
				virtualSubnet: portal ? portalData?.hubVirtualSubnet : undefined,
				services: h.services ?? [],
				meta: portal && portalData
					? {
							displayModel: portalData.hubModel,
							osVersion: portalData.hubOsVersion,
							keenloomVer: portalData.hubKeenloomVer,
							keenloomPort: portalData.hubKeenloomPort,
							ndmsHttpPort: portalData.hubNdmsHttpPort,
							remoteAdmin: portalData.showAdminLinks
						}
					: {
							model: app.systemInfo?.router?.model,
							displayModel: app.systemInfo?.router?.displayModel,
							osVersion: app.systemInfo?.router?.release,
							keenloomVer: app.systemInfo?.version,
							remoteAdmin: true
						}
			};
		}
		if (status?.role === 'spoke' && status.spoke) {
			const sp = status.spoke;
			const hubSubs = sp.profile === 'bidirectional' ? sp.hubSubnets ?? [] : [];
			const conflictSub = sp.hubVirtualSubnet ? conflictLocalSubnet(hubSubs) : undefined;
			return {
				id: 'hub',
				name: sp.hubName,
				enabled: sp.enabled,
				online: sp.enabled && sp.online,
				transport: sp.transport,
				tunnelIp: stripMask(sp.hubTunIp),
				profile: sp.profile,
				allowSpokeToSpoke: sp.allowSpokeToSpoke,
				modelOverride: sp.hubModelOverride,
				approvedSubnets: hubSubs,
				subnetNames: sp.hubSubnetNames,
				virtualSubnet: conflictSub ? sp.hubVirtualSubnet : undefined,
				virtualSourceCidr: conflictSub?.cidr,
				virtualSourceBridge: conflictSub ? sp.hubSubnetNames?.[conflictSub.cidr] : undefined,
				services: sp.profile === 'bidirectional' ? sp.hubServices ?? [] : [],
				meta: {
					model: sp.hubModel,
					displayModel: sp.hubDisplayModel,
					osVersion: sp.hubOsVersion,
					keenloomVer: sp.hubKeenloomVer,
					keenloomPort: sp.hubKeenloomPort,
					ndmsHttpPort: sp.hubNdmsHttpPort,
					remoteAdmin: sp.profile === 'bidirectional'
				}
			};
		}
		return null;
	});

	function peerToNode(rp: HubRemotePeerInfo, spOnline: boolean): HubNodeView {
		return {
			id: rp.id,
			name: rp.name,
			enabled: true,
			online: spOnline && rp.online,
			transport: 'wg',
			tunnelIp: stripMask(rp.tunnelIp),
			profile: 'bidirectional',
			allowSpokeToSpoke: true,
			modelOverride: rp.modelOverride,
			services: rp.services ?? [],
			approvedSubnets: rp.subnets ?? [],
			subnetNames: rp.subnetNames,
			virtualSubnet: rp.virtualSubnet,
			virtualSourceBridge: rp.virtualSourceBridge,
			virtualSourceCidr: rp.virtualSourceCidr,
			minutesUp: rp.minutesUp,
			observedMin: rp.observedMin,
			meta: {
				model: rp.model,
				displayModel: rp.displayModel,
				osVersion: rp.osVersion,
				keenloomVer: rp.keenloomVer,
				remoteAdmin: rp.remoteAdmin,
				keenloomPort: rp.keenloomPort,
				ndmsHttpPort: rp.ndmsHttpPort
			}
		};
	}

	const spokeNodes = $derived.by<HubNodeView[]>(() => {
		if (status?.role === 'hub' && status.hub) return status.hub.nodes;
		if (status?.role === 'spoke' && status.spoke) {
			const sp = status.spoke;
			if (!sp.allowSpokeToSpoke || sp.profile !== 'bidirectional') return [];
			const spOnline = sp.enabled && sp.online;
			return (sp.remotePeers ?? []).map((rp) => peerToNode(rp, spOnline));
		}
		return [];
	});

	function needsAttention(n: HubNodeView): boolean {
		if (isDeviceNode(n)) return false;
		return Boolean(n.pendingSubnets?.length) || (n.enabled && !n.online);
	}

	const issues = $derived(status?.role === 'hub' ? spokeNodes.filter(needsAttention) : []);
	const visibleNodes = $derived(attentionOnly ? issues : spokeNodes);
	const listNodes = $derived(tab === 0 && !attentionOnly && hubAsNode ? [hubAsNode, ...visibleNodes] : visibleNodes);
	const current = $derived(listNodes.find((n) => n.id === selectedId) ?? visibleNodes[0] ?? listNodes[0]);
	const onlineCount = $derived(spokeNodes.filter((n) => n.enabled && n.online).length);

	const catalogNodes = $derived.by<HubNodeView[]>(() => {
		if (status?.role === 'spoke' && status.spoke?.profile !== 'bidirectional') return [];
		const routers = spokeNodes.filter((n) => !isDeviceNode(n));
		return hubAsNode ? [hubAsNode, ...routers] : routers;
	});

	const nodesWithServices = $derived(catalogNodes.filter((n) => (n.services ?? []).length > 0));
	const effectiveNodeFilter = $derived(
		nodeFilter !== 'all' && nodesWithServices.some((n) => n.id === nodeFilter) ? nodeFilter : 'all'
	);

	const allServices = $derived(
		catalogNodes.flatMap((node) =>
			(node.services ?? []).map((service, serviceIndex) => {
				const link = serviceLink(node, service);
				const key = JSON.stringify([node.id, service.name, service.target ?? '', service.ip ?? '', service.port ?? 0]);
				return { node, service, serviceIndex, key, link, starred: favorites.includes(key) };
			})
		)
	);

	const matchedServices = $derived(
		allServices.filter(({ node, service }) => {
			if (effectiveNodeFilter !== 'all' && node.id !== effectiveNodeFilter) return false;
			const haystack = `${node.name} ${service.name}`.toLowerCase();
			return query
				.trim()
				.toLowerCase()
				.split(/\s+/)
				.every((word) => haystack.includes(word));
		})
	);

	const favoriteServices = $derived(matchedServices.filter((item) => item.starred));
	const regularServices = $derived(matchedServices.filter((item) => !item.starred));
	const groupedRegularServices = $derived.by(() => {
		const groups: { node: HubNodeView; items: typeof regularServices }[] = [];
		const byId = new Map<string, { node: HubNodeView; items: typeof regularServices }>();
		for (const item of regularServices) {
			let group = byId.get(item.node.id);
			if (!group) {
				group = { node: item.node, items: [] };
				byId.set(item.node.id, group);
				groups.push(group);
			}
			group.items.push(item);
		}
		return groups;
	});

	function selectNode(n: HubNodeView) {
		selectedId = n.id;
		expandedId = expandedId === n.id ? '' : n.id;
	}

	function handleRowClick(e: MouseEvent, n: HubNodeView) {
		if (tab !== 0) return;
		const target = e.target as HTMLElement | null;
		if (target?.closest('a, button, input, .kl-ip-copy, .kl-hub-compact')) return;
		selectNode(n);
	}

	function handleTabKey(e: KeyboardEvent, index: number) {
		const next = ({ ArrowLeft: (index + 2) % 3, ArrowRight: (index + 1) % 3, Home: 0, End: 2 } as Record<string, number>)[e.key];
		if (next === undefined) return;
		e.preventDefault();
		tab = next;
		(e.currentTarget as HTMLElement).parentElement?.querySelectorAll('button')[next]?.focus();
	}

	async function openServiceAction(node: HubNodeView, service: NodeService) {
		const link = serviceLink(node, service);
		if (link.error) {
			if (status?.role === 'hub') {
				openEditNode(node, 1);
			} else {
				app.notifyError(link.error);
			}
			return;
		}
		if (!node.enabled || !node.online) {
			app.notifyError(!node.enabled ? 'Узел отключён' : 'Нет связи с узлом');
			return;
		}
		if (link.copy) {
			if (await copyText(link.copy)) app.notifySuccess(`Скопировано: ${link.copy}`);
			else app.notifyError('Не удалось скопировать команду');
			return;
		}
		if (link.href) {
			window.open(link.href, '_blank', 'noopener,noreferrer');
		}
	}
</script>

{#snippet routerGlyph()}
	<svg width="19" height="19" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
		<rect x="2" y="12" width="20" height="8" rx="2" /><path d="M5 12V4m14 8V4M6 16h.1m3.9 0h.1M15 16h3" />
	</svg>
{/snippet}

{#snippet accessIcon(profile?: string)}
	<span class="kl-access-ico">
		{#if profile === 'admin_only'}
			<Icon name="settings" size={14} />
		{:else if profile === 'bidirectional'}
			<svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
				<path d="M7 16l-4-4 4-4m10 8l4-4-4-4M3 12h18" />
			</svg>
		{:else}
			<svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
				<path d="M5 12h14m-5-5 5 5-5 5" />
			</svg>
		{/if}
	</span>
{/snippet}

{#snippet adminButtons(n: HubNodeView)}
	{@const modelLabel = detectedModel(n)}
	{@const vers = formatVersions(n)}
	{#if n.enabled && n.online && n.meta?.remoteAdmin !== false}
		<div class="kl-hub-links">
			<a
				class="kl-panel-tile no-underline"
				href="http://{stripMask(n.tunnelIp)}:{n.meta?.keenloomPort || 7780}"
				target="_blank"
				rel="noopener noreferrer"
				title="Открыть keenloom на {n.name}"
			>
				<span class="kl-panel-txt">
					<span class="kl-panel-k-desk">KL</span>
					<span class="kl-panel-k-mob">Keenloom</span>
					<span class="kl-panel-v">{n.meta?.keenloomVer || '—'}</span>
				</span>
				<Icon name="external" size={12} />
			</a>
			<a
				class="kl-panel-tile no-underline"
				href="http://{stripMask(n.tunnelIp)}:{n.meta?.ndmsHttpPort || 80}"
				target="_blank"
				rel="noopener noreferrer"
				title="Открыть Keenetic на {n.name}"
			>
				<span class="kl-panel-txt">
					<span class="kl-panel-k-desk">OS</span>
					<span class="kl-panel-k-mob">Keenetic</span>
					<span class="kl-panel-v">{formatOSVersion(n.meta?.osVersion)}</span>
				</span>
				<Icon name="external" size={12} />
			</a>
		</div>
	{:else}
		<span class="sub">{!n.enabled ? 'Узел выключен' : n.online ? 'Доступ закрыт' : 'Панели недоступны'}</span>
		{#if vers}<span class="kl-hub-versions">{vers}</span>{/if}
	{/if}
{/snippet}

{#snippet detailsCard(n: HubNodeView, isCompact = false)}
	{@const isHub = n.id === 'hub'}
	{@const isSpokeRole = status?.role === 'spoke'}
	{@const nets = n.profile === 'admin_only' ? [] : n.approvedSubnets ?? []}
	{@const standaloneVirt = n.profile !== 'admin_only' && hasStandaloneVirtual(n)}
	{@const netCount = nets.length + (standaloneVirt ? 1 : 0)}
	{@const modelLabel = detectedModel(n)}
	{@const vers = formatVersions(n)}
	{@const hasTraffic = (n.rxBytes ?? 0) > 0 || (n.txBytes ?? 0) > 0}
	{@const checkinAge = formatCheckinAge(n.meta?.lastCheckin)}
	{@const s2sActive = Boolean(!isHub && status?.hub?.allowSpokeToSpoke && n.allowSpokeToSpoke && n.profile === 'bidirectional')}
	<div class="kl-hub-details">
		{#if isCompact}
			{#if modelLabel || vers}
				<div class="kl-hub-line kl-compact-head">
					<div class="kl-compact-meta">
						{#if modelLabel}<span class="sub">{modelLabel}</span>{/if}
						{#if vers}<span class="sub">{vers}</span>{/if}
					</div>
					{#if !portal && (!isSpokeRole || isHub)}
						<button
							type="button"
							class="kl-icon-btn"
							aria-label={isSpokeRole ? 'Настройки подключения к Хабу' : isHub ? 'Настройки Хаба' : `Изменить узел ${n.name}`}
							onclick={() => (isSpokeRole ? openEditSpoke() : isHub ? openEditHub() : openEditNode(n))}
						>
							<Icon name="edit" />
						</button>
					{/if}
				</div>
			{:else if !portal && (!isSpokeRole || isHub)}
				<div class="kl-hub-line kl-compact-head kl-compact-head-minimal">
					{#if !isHub && (!n.online || !n.enabled || n.meta?.remoteAdmin === false)}
						<span class="sub">
							{!n.enabled
								? 'Включите узел в разделе «Управление».'
								: !n.online
									? 'Нет свежих данных.'
									: 'Удалённый доступ закрыт.'}
						</span>
					{:else}
						<span></span>
					{/if}
					<button
						type="button"
						class="kl-icon-btn"
						aria-label={isSpokeRole ? 'Настройки подключения к Хабу' : isHub ? 'Настройки Хаба' : `Изменить узел ${n.name}`}
						onclick={() => (isSpokeRole ? openEditSpoke() : isHub ? openEditHub() : openEditNode(n))}
					>
						<Icon name="edit" />
					</button>
				</div>
			{/if}
		{:else}
			<div class="kl-hub-line">
				<div class="kl-hub-heading">
					<span
						class="kl-card-icon"
						class:up={n.enabled && n.online}
						class:down={n.enabled && !n.online}
						class:off={!n.enabled}
						title={!n.enabled ? 'Отключён' : n.online ? 'В сети' : 'Не в сети'}
					>
						{#if isHub}<Icon name="hub" size={19} />{:else if isDeviceNode(n)}<Icon name="user" size={19} />{:else}{@render routerGlyph()}{/if}
					</span>
					<div class="kl-heading-text">
						<strong>
							{n.name}
							{#if isHub} <span class="kl-hub-badge">Хаб</span>{/if}
						</strong>
						<div class="kl-ip-copy"><CopyButton value={stripMask(n.tunnelIp)} muted /></div>
					</div>
				</div>
				{#if !portal && (!isSpokeRole || isHub)}
					<button
						type="button"
						class="kl-icon-btn"
						aria-label={isSpokeRole ? 'Настройки подключения к Хабу' : isHub ? 'Настройки Хаба' : `Изменить узел ${n.name}`}
						onclick={() => (isSpokeRole ? openEditSpoke() : isHub ? openEditHub() : openEditNode(n))}
					>
						<Icon name="edit" />
					</button>
				{/if}
			</div>
			{#if modelLabel}<p class="sub">{modelLabel}</p>{/if}
			{#if vers}<p class="sub">{vers}</p>{/if}
		{/if}

		{#if !isSpokeRole && n.pendingSubnets?.length}
			<div class="kl-hub-request-box">
				<div class="text-[12.5px] font-semibold">
					Новые сети ({n.pendingSubnets.length}): <span class="mono">{n.pendingSubnets.join(', ')}</span>
				</div>
				<div class="flex gap-2 mt-2">
					<button type="button" class="kl-btn kl-btn-sm kl-btn-primary" disabled={busy} onclick={() => void handleApproveSubnets(n, true)}>Одобрить</button>
					<button type="button" class="kl-btn kl-btn-sm" disabled={busy} onclick={() => void handleApproveSubnets(n, false)}>Отклонить</button>
				</div>
			</div>
		{/if}

		{#if !isHub && !isDeviceNode(n) && (!n.online || !n.enabled || (isManagedNode(n) && n.meta?.remoteAdmin === false && (!portal || portalData?.showAdminLinks))) && (!isCompact || modelLabel || vers)}
			<p class="kl-hub-notice">
				{!n.enabled
					? 'Включите узел в разделе «Управление».'
					: !n.online
						? 'Нет свежих данных. Проверьте питание и интернет на удалённом роутере.'
						: 'Чтобы открыть панели, разрешите удалённый доступ на этом роутере.'}
			</p>
		{/if}

		<dl class="kl-hub-dl">
			<div><dt>Подключение</dt><dd>{isHub ? (isSpokeRole ? 'Главный хаб' : 'Локальный узел') : n.transport === 'ndms-wg' || n.transport === 'wg' ? 'WireGuard' : n.transport}</dd></div>
			{#if !isHub}
				{#if isDeviceNode(n)}
					<div><dt>Доступ устройства</dt><dd>{clientScopeLabel(n.clientScope)}</dd></div>
					{#if n.clientDns}<div><dt>DNS</dt><dd class="mono">{n.clientDns}</dd></div>{/if}
				{:else}
					<div><dt>Доступ узла</dt><dd class="kl-dd-icon">{@render accessIcon(n.profile)}<span>{profileLabel(n.profile)}</span></dd></div>
				{/if}
			{/if}
			{#if !isHub && !isDeviceNode(n) && n.profile === 'bidirectional'}
				<div>
					<dt>Видеть другие узлы</dt>
					<dd class="kl-dd-icon">
						{#if s2sActive}<span class="kl-access-ico"><Icon name="network" size={14} /></span>{/if}
						<span>{n.allowSpokeToSpoke ? 'вкл' : 'выкл'}</span>
					</dd>
				</div>
			{/if}
			{#if checkinAge}<div><dt>Последний обмен</dt><dd>{checkinAge}</dd></div>{/if}
			{#if hasTraffic}<div><dt>Трафик</dt><dd class="tabular">↓ {formatBytes(n.rxBytes)} · ↑ {formatBytes(n.txBytes)}</dd></div>{/if}
			{#if !portal && !isSpokeRole && (isHub || (isDeviceNode(n) && n.clientScope !== 'internet_only' && n.portalAccess !== false)) && portalIP}
				<div>
					<dt class="inline-flex items-center gap-1">
						<span>Быстрый доступ</span>
						<InfoTip text="Веб-страница для подключённых устройств: ваши ссылки (камеры, NAS, роутеры) и статус сети без ввода пароля. Открывается при включённом WireGuard." />
					</dt>
					<dd class="flex flex-wrap items-center justify-end gap-1.5">
						{#if portalHost}<CopyButton value={`http://${portalHost}`} />{/if}
						<CopyButton value={`http://${portalIP}`} muted={Boolean(portalHost)} />
					</dd>
				</div>
			{/if}
		</dl>

		{#if !isHub && isManagedNode(n) && n.enabled}
			{#key n.id}<Uptime values={n.minutesUp} observed={n.observedMin} detailed />{/key}
		{/if}

		{#if n.enabled && !isDeviceNode(n)}
			<section class="kl-hub-networks">
				<div class="kl-hub-line"><b class="kl-section-label">{isHub && !isSpokeRole ? 'Локальные сети' : 'Доступные сети'}</b><span class="sub">{netCount}</span></div>
				{#if standaloneVirt && n.virtualSubnet}
					{@const srcCidr = resolvedVirtualSourceCidr(n)}
					<div class="kl-hub-network mapped">
						<span>{srcCidr ? subnetTitle(n, srcCidr) : n.virtualSourceBridge || 'Лок. сеть'}</span>
						{#if srcCidr}<span class="sub">Исходная · {srcCidr}</span>{/if}
						<div class="kl-hub-via">Через Хаб · <CopyButton value={n.virtualSubnet} /></div>
					</div>
				{/if}
				{#each nets as cidr}
					{@const mapped = virtualSource(n) === cidr && n.virtualSubnet}
					<div class="kl-hub-network" class:mapped={Boolean(mapped)}>
						<span>{subnetTitle(n, cidr)}</span>
						{#if mapped}
							<span class="sub">Исходная · {cidr}</span>
							<div class="kl-hub-via">Через Хаб · <CopyButton value={mapped} /></div>
						{:else}
							<div><CopyButton value={cidr} /></div>
						{/if}
					</div>
				{:else}
					{#if !standaloneVirt}
						<p class="sub">{n.profile === 'admin_only' ? 'Разрешено только управление роутером.' : 'Нет разрешённых сетей'}</p>
					{/if}
				{/each}
			</section>
		{/if}

		{#if !isDeviceNode(n)}
			<div class="kl-hub-line kl-hub-links-head">
				<b class="kl-section-label">Ссылки</b>
				{#if (n.services ?? []).length > 0}
					<button type="button" class="kl-hub-link" onclick={() => { tab = 1; nodeFilter = n.id; query = ''; }}>
						В каталоге <Icon name="chevron-right" size={13} />
					</button>
				{/if}
			</div>
			{#each n.services ?? [] as s}
				{@const link = serviceLink(n, s)}
				<button type="button" class="kl-hub-service" onclick={() => void openServiceAction(n, s)}>
					<ServiceIcon icon={s.icon} />
					<span>{s.name}</span>
					{#if link.error}
						<small>Настроить</small>
					{:else}
						<Icon name={link.copy ? 'copy' : 'external'} size={15} />
					{/if}
				</button>
			{:else}
				<p class="sub">Ссылок пока нет.</p>
			{/each}
			{#if !portal && !isSpokeRole}
				<button type="button" class="kl-hub-link" onclick={() => openEditNode(n, 1, true)}>+ Добавить ссылку</button>
			{/if}
		{/if}
	</div>
{/snippet}

{#snippet nodeRow(n: HubNodeView, isHub = false)}
	{@const isSpokeRole = status?.role === 'spoke'}
	{@const s2sActive = Boolean(!isHub && status?.hub?.allowSpokeToSpoke && n.allowSpokeToSpoke && n.profile === 'bidirectional')}
	{@const hasTraffic = (n.rxBytes ?? 0) > 0 || (n.txBytes ?? 0) > 0}
	{@const modelLabel = detectedModel(n)}
	{@const vers = formatVersions(n)}
	{@const manageNets = n.profile === 'admin_only' ? [] : n.approvedSubnets ?? []}
	{@const standaloneVirt = n.profile !== 'admin_only' && hasStandaloneVirtual(n)}
	{@const manageNetCount = manageNets.length + (standaloneVirt ? 1 : 0)}
	<!-- svelte-ignore a11y_click_events_have_key_events -->
	<!-- svelte-ignore a11y_no_static_element_interactions -->
	<div
		class="kl-hub-record"
		class:hub-record={isHub}
		class:active={tab === 0 && n.id === current?.id}
		class:expanded={tab === 0 && expandedId === n.id}
		class:clickable={tab === 0}
		onclick={(e) => handleRowClick(e, n)}
	>
		<div class="kl-hub-row">
			<div class="kl-hub-identity" class:kl-id-stacked={tab === 2 && Boolean(modelLabel || vers)}>
				<div class="kl-id-top">
					<button
						type="button"
						class="kl-identity-hit"
						aria-label="Узел {n.name}"
						onclick={() => (tab === 0 ? selectNode(n) : isHub ? openEditHub() : openEditNode(n))}
					>
						<span
							class="kl-card-icon"
							class:up={n.enabled && n.online}
							class:down={n.enabled && !n.online}
							class:off={!n.enabled}
							title={!n.enabled ? 'Отключён' : n.online ? 'В сети' : 'Не в сети'}
						>
							{#if isHub}<Icon name="hub" size={19} />{:else if isDeviceNode(n)}<Icon name="user" size={19} />{:else}{@render routerGlyph()}{/if}
						</span>
					</button>
					<span class="kl-id-text">
						<button
							type="button"
							class="kl-name-row"
							onclick={() => (tab === 0 ? selectNode(n) : isHub ? openEditHub() : openEditNode(n))}
						>
							<b title={n.name}>{n.name}</b>
							{#if isHub}<span class="kl-hub-badge">Хаб</span>{/if}
							{#if status?.hub?.pendingTransport && !isHub && isManagedNode(n)}
								<span class="kl-badge {n.transportReady ? 'kl-badge-ok' : 'kl-badge-warn'}">
									{n.transportReady ? '✓ Готов' : 'Sync'}
								</span>
							{/if}
						</button>
						<div class="kl-ip-copy"><CopyButton value={stripMask(n.tunnelIp)} muted /></div>
					</span>
				</div>
				{#if tab === 2 && (modelLabel || vers)}
					<div class="kl-id-meta">
						{#if modelLabel}<span class="sub">{modelLabel}</span>{/if}
						{#if vers}<span class="sub">{vers}</span>{/if}
					</div>
				{/if}
			</div>

			{#if tab === 2}
				<input
					type="checkbox"
					switch
					class="kl-mob-switch"
					checked={n.enabled}
					disabled={busy}
					title={n.enabled ? 'Отключить узел' : 'Включить узел'}
					aria-label="Переключить узел {n.name}"
					onchange={() => void handleToggleNodeEnabled(n)}
				/>
			{/if}

			<div class="kl-hub-condition">
				<div class="kl-cond-row">
					<span class="kl-mob-field-label">Доступ узла</span>
					<span class="sub kl-access-label">
						{#if isHub}
							{isSpokeRole ? 'Главный хаб' : 'Локальный узел'}
						{:else if isDeviceNode(n)}
							<span>{clientScopeLabel(n.clientScope)}</span>
						{:else}
							{@render accessIcon(n.profile)}
							<span>{profileLabel(n.profile)}</span>
						{/if}
					</span>
				</div>
				{#if s2sActive}
					<div class="kl-cond-row kl-cond-s2s">
						<span class="kl-mob-field-label">Видеть другие узлы</span>
						<span class="sub kl-access-label kl-s2s-row">
							<span class="kl-access-ico"><Icon name="network" size={14} /></span>
							<span class="kl-desk-s2s">Видит узлы хаба</span>
							<span class="kl-mob-s2s">вкл</span>
						</span>
					</div>
				{/if}
				{#if !isSpokeRole && n.pendingSubnets?.length}
					{#if tab === 2}
						<div class="kl-hub-pending-actions">
							<span class="kl-hub-pending">Новые сети · {n.pendingSubnets.length}</span>
							<div class="flex gap-1.5 mt-1">
								<button type="button" class="kl-btn kl-btn-sm kl-btn-primary" disabled={busy} onclick={() => void handleApproveSubnets(n, true)}>Одобрить</button>
								<button type="button" class="kl-btn kl-btn-sm" disabled={busy} onclick={() => void handleApproveSubnets(n, false)}>Отклонить</button>
							</div>
						</div>
					{:else}
						<button type="button" class="kl-hub-pending" onclick={() => selectNode(n)}>
							Новые сети · {n.pendingSubnets.length}
						</button>
					{/if}
				{/if}
			</div>

			{#if tab === 0}
				<div class="kl-hub-entry">
					{#if isHub && !isSpokeRole && !portal}
						<span class="sub">Текущий роутер</span>
					{:else if isHub && isSpokeRole && status?.spoke?.profile !== 'bidirectional'}
						<span class="sub">Доступ к сетям Хаба закрыт</span>
					{:else if !isHub && isDeviceNode(n)}
						<span class="sub">{n.enabled ? (n.online ? 'Подключено' : 'Не в сети') : 'Отключено'}</span>
					{:else if portal && !portalData?.showAdminLinks}
						<span class="sub">{n.online ? 'В сети' : 'Не в сети'}</span>
					{:else}
						{@render adminButtons(n)}
					{/if}
				</div>
				<button type="button" class="kl-icon-btn kl-hub-arrow" aria-label="Сведения · {n.name}" onclick={() => selectNode(n)}>
					<Icon name="chevron-right" />
				</button>
			{:else}
				<div class="kl-hub-entry kl-hub-subnets" class:kl-mob-empty-nets={!n.enabled && manageNetCount === 0}>
					<div class="kl-mob-nets-head">
						<span class="kl-mob-field-label">Доступные сети</span>
						<span class="sub">{manageNetCount}</span>
					</div>
					<div class="kl-subnet-list">
						{#if standaloneVirt && n.virtualSubnet}
							{@const srcCidr = resolvedVirtualSourceCidr(n)}
							<div class="kl-subnet-item mapped">
								<span>{srcCidr ? subnetTitle(n, srcCidr) : n.virtualSourceBridge || 'Лок. сеть'}</span>
								<div class="kl-subnet-cidr">
									{#if srcCidr}<span class="sub">{srcCidr} →</span>{/if}
									<CopyButton value={n.virtualSubnet} />
								</div>
							</div>
						{/if}
						{#each manageNets as cidr}
							{@const isMapped = virtualSource(n) === cidr && n.virtualSubnet}
							<div class="kl-subnet-item" class:mapped={Boolean(isMapped)}>
								<span>{subnetTitle(n, cidr)}</span>
								<div class="kl-subnet-cidr">
									{#if isMapped && n.virtualSubnet}
										<span class="sub">{cidr} →</span>
										<CopyButton value={n.virtualSubnet} />
									{:else}
										<CopyButton value={cidr} muted />
									{/if}
								</div>
							</div>
						{:else}
							{#if !standaloneVirt}
								<span class="sub">
									{isDeviceNode(n)
										? clientScopeLabel(n.clientScope)
										: n.profile === 'admin_only'
											? 'Разрешено только управление роутером.'
											: 'Нет разрешённых сетей'}
								</span>
							{/if}
						{/each}
					</div>
				</div>
				<div class="kl-hub-traffic tabular" class:kl-mob-no-traffic={!hasTraffic}>
					<span class="kl-mob-field-label">Трафик</span>
					{#if hasTraffic}
						<span class="sub">↓ {formatBytes(n.rxBytes)} · ↑ {formatBytes(n.txBytes)}</span>
					{:else}
						<span class="sub">—</span>
					{/if}
				</div>
				<div class="kl-hub-actions">
					{#if isManagedNode(n)}
						<button
							type="button"
							class="kl-icon-btn kl-node-act"
							title="Ссылка-приглашение"
							aria-label="Ссылка подключения · {n.name}"
							onclick={() => void openNodeInvite(n)}
						>
							<Icon name="key" size={15} /><span class="kl-mob-btn-label">Ссылка</span>
						</button>
					{:else}
						<button
							type="button"
							class="kl-icon-btn kl-node-act"
							title="QR-код и .conf"
							aria-label="Конфиг WireGuard · {n.name}"
							onclick={() => openNodeWGConfig(n)}
						>
							<Icon name="qr" size={15} /><span class="kl-mob-btn-label">QR / .conf</span>
						</button>
					{/if}
					<button
						type="button"
						class="kl-icon-btn kl-node-act"
						title="Изменить"
						aria-label="Изменить · {n.name}"
						onclick={() => openEditNode(n)}
					>
						<Icon name="edit" size={15} /><span class="kl-mob-btn-label">Изменить</span>
					</button>
					<MoreMenu label="Ещё действия для {isDeviceNode(n) ? 'устройства' : 'узла'} {n.name}">
						{#snippet children(close)}
							<button type="button" class="kl-more-menu-item" onclick={() => { close(); void handleToggleNodeEnabled(n); }}>
								{n.enabled ? (isDeviceNode(n) ? 'Отключить устройство' : 'Отключить узел') : isDeviceNode(n) ? 'Включить устройство' : 'Включить узел'}
							</button>
							{#if !isManagedNode(n)}
								<button type="button" class="kl-more-menu-item" onclick={() => { close(); void handleRotateNodeKey(n); }}>
									Перевыпустить ключ
								</button>
							{/if}
							<button type="button" class="kl-more-menu-item is-danger" onclick={() => { close(); void handleDeleteNode(n); }}>
								{isDeviceNode(n) ? 'Удалить устройство' : 'Удалить узел'}
							</button>
						{/snippet}
					</MoreMenu>
					<input
						type="checkbox"
						switch
						class="kl-row-switch"
						checked={n.enabled}
						disabled={busy}
						title={n.enabled ? (isDeviceNode(n) ? 'Отключить устройство' : 'Отключить узел') : isDeviceNode(n) ? 'Включить устройство' : 'Включить узел'}
						aria-label="Переключить {isDeviceNode(n) ? 'устройство' : 'узел'} {n.name}"
						onchange={() => void handleToggleNodeEnabled(n)}
					/>
				</div>
			{/if}
		</div>
		{#if tab === 0 && !isHub && isManagedNode(n) && n.enabled}
			<div class="kl-uptime-line"><Uptime values={n.minutesUp} observed={n.observedMin} /></div>
		{/if}
		{#if tab === 0 && expandedId === n.id}
			<div class="kl-hub-compact">{@render detailsCard(n, true)}</div>
		{/if}
	</div>
{/snippet}

{#snippet hubWorkspaceBody()}
	<div class="kl-hub-workspace" data-hub-workspace>
		{#if initialLoading}
			<div class="kl-card p-6 text-center kl-hint" role="status">Загрузка состояния Хаба…</div>
		{:else if !status?.role}
			<!-- Выбор роли -->
			<div class="grid grid-cols-1 md:grid-cols-2 gap-4">
				<div class="kl-card p-5 flex flex-col justify-between gap-4">
					<div>
						<div class="flex items-center justify-between gap-2 mb-2">
							<div class="kl-label-row">
								<h2 class="text-[16px] font-bold m-0">Создать хаб</h2>
								<InfoTip text="Главный роутер, к которому подключаются остальные. Нужен доступный из интернета адрес или имя в KeenDNS / Netcraze." />
							</div>
							<span class="kl-badge kl-badge-blue">Сервер Хаба</span>
						</div>
						<p class="kl-hint m-0">
							Объединение локальных подсетей роутеров и централизованное удалённое администрирование.
						</p>
					</div>
					<button type="button" class="kl-btn kl-btn-primary w-full" onclick={openCreateHub}>
						Создать хаб
					</button>
				</div>

				<div class="kl-card p-5 flex flex-col justify-between gap-4">
					<div>
						<div class="flex items-center justify-between gap-2 mb-2">
							<div class="kl-label-row">
								<h2 class="text-[16px] font-bold m-0">Подключиться к хабу</h2>
								<InfoTip text="Удалённый роутер может подключиться даже без собственного внешнего адреса. Доступно прямое подключение или подключение через туннель VK TURN." />
							</div>
							<span class="kl-badge">Узел</span>
						</div>
						<p class="kl-hint m-0">
							Подключение к существующему Хабу по ссылке <code class="mono">klhub://</code> с автоматическим обменом маршрутами.
						</p>
					</div>
					<button type="button" class="kl-btn w-full" onclick={openJoinHub}>
						Подключиться по ссылке
					</button>
				</div>
			</div>
		{:else}
			<div class="kl-tablist mb-4" role="tablist" aria-label="Разделы Хаба">
				{#each tabs as label, i}
					<button
						type="button"
						role="tab"
						id="hub-tab-{i}"
						aria-controls="hub-panel"
						aria-selected={tab === i}
						tabindex={tab === i ? 0 : -1}
						class="kl-tab"
						onclick={() => (tab = i)}
						onkeydown={(e) => handleTabKey(e, i)}
					>
						{label}
					</button>
				{/each}
			</div>

			<div id="hub-panel" role="tabpanel" aria-labelledby="hub-tab-{tab}">
				{#if tab === 1}
					<!-- Каталог ссылок -->
					{#snippet serviceCard(item: (typeof allServices)[number])}
						<article class="kl-card">
							<button type="button" class="kl-hub-launch" onclick={() => void openServiceAction(item.node, item.service)}>
								<span class="kl-card-icon"><ServiceIcon icon={item.service.icon} /></span>
								<span><b>{item.service.name}</b><span class="sub">{item.node.name}</span></span>
							</button>
							<div class="kl-catalog-card-acts">
								{#if !portal && status?.role === 'hub'}
									<button
										type="button"
										class="kl-icon-btn"
										title="Изменить ссылку"
										aria-label="Изменить ссылку · {item.service.name} · {item.node.name}"
										onclick={() => openEditNode(item.node, 1, false, item.serviceIndex)}
									>
										<Icon name="edit" size={15} />
									</button>
								{/if}
								<button
									type="button"
									class="kl-icon-btn kl-hub-star"
									aria-label="Избранное · {item.service.name} · {item.node.name}"
									aria-pressed={item.starred}
									onclick={() => toggleFavorite(item.key)}
								>
									<svg width="17" height="17" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
										<path d="m12 2 3.1 6.4 7 1-5.1 5 1.2 7-6.2-3.3-6.2 3.3 1.2-7-5.1-5 7-1z" />
									</svg>
								</button>
							</div>
							<div class="kl-hub-line">
								<span class="sub" class:kl-hub-problem={Boolean(item.link.error) || !item.node.enabled || !item.node.online}>
									{item.link.error
										? 'Нужна настройка'
										: !item.node.enabled || !item.node.online
											? 'Не в сети'
											: item.link.copy
												? 'Команда'
												: item.link.href
													? new URL(item.link.href).host
													: 'Ссылка'}
								</span>
								<button type="button" class="kl-hub-link" onclick={() => void openServiceAction(item.node, item.service)}>
									{item.link.error || !item.node.enabled || !item.node.online
										? 'Подробнее'
										: item.link.copy
											? 'Копировать'
											: 'Открыть'}
									<Icon
										name={item.link.error || !item.node.enabled || !item.node.online ? 'chevron-right' : item.link.copy ? 'copy' : 'external'}
										size={14}
									/>
								</button>
							</div>
						</article>
					{/snippet}

					<div class="kl-hub-tools">
						<div class="kl-links-controls">
							{#if nodesWithServices.length > 0}
								<label class="kl-node-filter">
									<svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
										<path d="M3 5h18l-7 8v6l-4-2v-4L3 5z" />
									</svg>
									<select
										class="kl-select"
										aria-label="Фильтр по узлу"
										value={effectiveNodeFilter}
										onchange={(e) => (nodeFilter = e.currentTarget.value)}
									>
										<option value="all">Все узлы</option>
										{#each nodesWithServices as n (n.id)}
											<option value={n.id}>{n.name}</option>
										{/each}
									</select>
								</label>
							{/if}
							<div class="kl-search-wrap">
								<label class="kl-hub-search">
									<svg width="17" height="17" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
										<circle cx="10" cy="10" r="7" /><path d="m15 15 6 6" />
									</svg>
									<input
										type="search"
										class="kl-input"
										placeholder="Найти ссылку или узел"
										aria-label="Найти ссылку или узел"
										bind:value={query}
									/>
								</label>
								{#if query.trim() || effectiveNodeFilter !== 'all'}
									<button
										type="button"
										class="kl-icon-btn kl-clear-filters-btn"
										title="Сбросить фильтры и поиск"
										aria-label="Сбросить фильтры и поиск"
										onclick={() => { nodeFilter = 'all'; query = ''; }}
									>
										<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
											<path d="M18 6 6 18M6 6l12 12" />
										</svg>
									</button>
								{/if}
							</div>
						</div>
						<div class="kl-hub-filters">
							<button
								type="button"
								class="kl-group-toggle"
								aria-pressed={groupLinksByNode}
								title={groupLinksByNode ? 'Показать все ссылки без разбивки по узлам' : 'Сгруппировать ссылки по узлам'}
								onclick={toggleGroupLinks}
							>
								<svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
									{#if groupLinksByNode}
										<path d="M4 6h16M4 12h10M4 18h14" />
									{:else}
										<rect x="3" y="3" width="7" height="7" rx="1" /><rect x="14" y="3" width="7" height="7" rx="1" /><rect x="3" y="14" width="7" height="7" rx="1" /><rect x="14" y="14" width="7" height="7" rx="1" />
									{/if}
								</svg>
								<span>По узлам</span>
							</button>
						</div>
					</div>

					{#if !matchedServices.length}
						<div class="kl-card kl-hub-empty">
							{status.role === 'spoke' && status.spoke?.profile !== 'bidirectional'
								? 'Доступ от этого узла к сетям Хаба не открыт.'
								: !allServices.length
									? 'Пока нет ссылок.'
									: 'Ничего не найдено.'}
							{#if query.trim() || effectiveNodeFilter !== 'all'}
								<button type="button" class="kl-hub-link" onclick={() => { nodeFilter = 'all'; query = ''; }}>
									Сбросить фильтры
								</button>
							{/if}
						</div>
					{:else}
						<div class="kl-catalog-sections">
							{#if favoriteServices.length > 0}
								<section class="kl-catalog-section">
									<div class="kl-catalog-section-head">
										<svg width="14" height="14" viewBox="0 0 24 24" fill="currentColor" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" class="text-warn" aria-hidden="true">
											<path d="m12 2 3.1 6.4 7 1-5.1 5 1.2 7-6.2-3.3-6.2 3.3 1.2-7-5.1-5 7-1z" />
										</svg>
										<span>Избранное</span>
										<span class="sub">{favoriteServices.length}</span>
									</div>
									<div class="kl-hub-catalog">
										{#each favoriteServices as item (item.key)}
											{@render serviceCard(item)}
										{/each}
									</div>
								</section>
							{/if}

							{#if regularServices.length > 0}
								{#if groupLinksByNode}
									{#each groupedRegularServices as group (group.node.id)}
										<section class="kl-catalog-section">
											<div class="kl-catalog-section-head">
												<span>{group.node.name}</span>
												{#if group.node.id === 'hub'}<span class="kl-hub-badge">Хаб</span>{/if}
												<span class="sub">{group.items.length}</span>
											</div>
											<div class="kl-hub-catalog">
												{#each group.items as item (item.key)}
													{@render serviceCard(item)}
												{/each}
											</div>
										</section>
									{/each}
								{:else}
									<section class="kl-catalog-section">
										{#if favoriteServices.length > 0}
											<div class="kl-catalog-section-head">
												<span>Все ссылки</span>
												<span class="sub">{regularServices.length}</span>
											</div>
										{/if}
										<div class="kl-hub-catalog">
											{#each regularServices as item (item.key)}
												{@render serviceCard(item)}
											{/each}
										</div>
									</section>
								{/if}
							{/if}
						</div>
					{/if}
				{:else if status.role === 'hub' && status.hub}
					{@const hub = status.hub}
					{@const ascActive = isAscActive(hub.wgAsc)}
					<div class="kl-hub-tools">
						<div class="kl-hub-summary">
							<div class="kl-summary-chips">
								<span class="kl-summary-chip">
									<span class="kl-status-dot" class:up={onlineCount > 0}></span>
									<span>В сети</span>
									<strong class="tabular">{onlineCount} из {spokeNodes.length}</strong>
								</span>
								{#if tab === 2}
									<span class="kl-summary-chip">
										<span>Внешний хост</span>
										<CopyButton value={hub.externalHost} sensitive class="font-semibold" />
									</span>
									<span class="kl-summary-chip">
										<span>Протокол</span>
										<strong class="tabular">{ascActive ? 'AWG' : 'WG'} · :{hub.wgListenPort}</strong>
									</span>
									{#if portalIP}
										<span class="kl-summary-chip">
											<span>Быстрый доступ</span>
											{#if portalHost}
												<CopyButton value={`http://${portalHost}`} class="font-semibold" />
												<span class="text-muted">·</span>
											{/if}
											<CopyButton value={`http://${portalIP}`} muted={Boolean(portalHost)} class={portalHost ? '' : 'font-semibold'} />
										</span>
									{/if}
								{/if}
							</div>
							{#if !portal && (issues.length || attentionOnly)}
								<button
									type="button"
									class="kl-hub-attention"
									aria-pressed={attentionOnly}
									onclick={() => (attentionOnly = !attentionOnly)}
								>
									{attentionOnly ? 'Все узлы' : `Требуют внимания · ${issues.length}`}
								</button>
							{/if}
						</div>
						{#if !portal}
							<div class="kl-hub-tools-right">
								<button type="button" class="kl-btn kl-btn-primary" onclick={openAddNode}>
									<Icon name="plus" />Добавить узел
								</button>
							</div>
						{/if}
					</div>

					<div class:kl-hub-split={tab === 0 && current !== undefined} class:kl-hub-manage={tab === 2}>
						<div class="kl-hub-stack">
							{#if tab === 0 && !attentionOnly && hubAsNode}
								<div class="kl-card kl-hub-card">{@render nodeRow(hubAsNode, true)}</div>
							{/if}

							{#if tab === 2}
								{@const hubModelLabel = hubAsNode ? detectedModel(hubAsNode) : ''}
								{@const hubVers = hubAsNode ? formatVersions(hubAsNode) : ''}
								{@const hubNets = hub.localSubnets ?? []}
								<div class="kl-card kl-hub-card kl-hub-manage-card">
									<div class="kl-hub-manage-row">
										<div class="kl-hub-identity" class:kl-id-stacked={Boolean(hubModelLabel || hubVers)}>
											<div class="kl-id-top">
												<span class="kl-card-icon up"><Icon name="hub" size={19} /></span>
												<span class="kl-id-text">
													<span class="kl-name-row"><b>{hub.name}</b><span class="kl-hub-badge">Хаб</span></span>
													<div class="kl-ip-copy"><CopyButton value={stripMask(hub.hubSubnet)} muted /></div>
												</span>
											</div>
											{#if hubModelLabel || hubVers}
												<div class="kl-id-meta">
													{#if hubModelLabel}<span class="sub">{hubModelLabel}</span>{/if}
													{#if hubVers}<span class="sub">{hubVers}</span>{/if}
												</div>
											{/if}
										</div>

										<div class="kl-hub-condition kl-hub-rules">
											<div class="kl-cond-row">
												<span class="kl-rule-label">Автоприём сетей</span>
												<span class="kl-rule-val">{hub.autoApproveSubnets ? 'вкл' : 'выкл'}</span>
											</div>
											<div class="kl-cond-row">
												<span class="kl-rule-label">Общение узлов</span>
												<span class="kl-rule-val kl-dd-icon">
													{#if hub.allowSpokeToSpoke}<span class="kl-access-ico"><Icon name="network" size={14} /></span>{/if}
													<span>{hub.allowSpokeToSpoke ? 'вкл' : 'выкл'}</span>
												</span>
											</div>
										</div>

										<div class="kl-hub-entry kl-hub-subnets">
											<div class="kl-mob-nets-head">
												<span class="kl-mob-field-label">Локальные сети</span>
												<span class="sub">{hubNets.length}</span>
											</div>
											<div class="kl-subnet-list">
												{#each hubNets as cidr}
													<div class="kl-subnet-item">
														<span>{localBridgeName(cidr) || 'Локальная сеть'}</span>
														<div class="kl-subnet-cidr"><CopyButton value={cidr} muted /></div>
													</div>
												{:else}
													<span class="sub">Не выбраны</span>
												{/each}
											</div>
										</div>

										<div class="kl-hub-head-actions">
											<button type="button" class="kl-icon-btn kl-node-act" title="Логи Хаба" aria-label="Логи Хаба" onclick={() => (logOpen = true)}>
												<Icon name="terminal" size={15} /><span class="kl-mob-btn-label">Логи</span>
											</button>
											<button type="button" class="kl-icon-btn kl-node-act" title="Настройки Хаба" aria-label="Настройки Хаба" onclick={() => openEditHub()}>
												<Icon name="edit" size={15} /><span class="kl-mob-btn-label">Изменить</span>
											</button>
											<button type="button" class="kl-icon-btn" title="Обновить статус" aria-label="Обновить статус Хаба" disabled={busy} onclick={() => void refreshSilent()}>
												<Icon name="refresh" size={15} />
											</button>
											<MoreMenu label="Ещё действия Хаба">
												{#snippet children(close)}
													<button type="button" class="kl-more-menu-item is-danger" disabled={busy} onclick={() => { close(); void handleDeleteHub(); }}>
														Удалить хаб
													</button>
												{/snippet}
											</MoreMenu>
										</div>
									</div>

									{#if hub.pendingTransport}
										{@const pt = hub.pendingTransport}
										{@const managedNodes = hub.nodes.filter(isManagedNode)}
										{@const manualNodesCount = hub.nodes.length - managedNodes.length}
										{@const readyNodes = managedNodes.filter((n) => n.transportReady).length}
										<div class="px-4 py-3 border-t border-border bg-subpanel flex flex-wrap items-center justify-between gap-3">
											<div class="flex flex-col gap-0.5 text-[13px] min-w-0">
												<div class="font-semibold flex items-center gap-2 flex-wrap">
													<span>Подготовлен переход транспорта:</span>
													<span class="kl-proto-tag">{pt.ascEnabled ? 'AmneziaWG' : 'WireGuard'}</span>
													<span class="tabular">:{pt.listenPort}</span>
													<span class="kl-badge {readyNodes === managedNodes.length ? 'kl-badge-ok' : 'kl-badge-warn'}">
														Готово узлов: {readyNodes} / {managedNodes.length}
													</span>
												</div>
												<div class="text-[12px] text-muted">
													Онлайн-узлы получают новые параметры через check-in. После нажатия «Применить переход» они переподключатся автоматически.{manualNodesCount > 0 ? ` Для ${manualNodesCount} подключённых устройств (телефонов и ПК) потребуется обновить .conf или QR-код вручную.` : ''}
												</div>
											</div>
											<div class="flex items-center gap-2 shrink-0">
												<button type="button" class="kl-btn kl-btn-sm" disabled={busy} onclick={() => void handleCancelPendingTransport()}>Отменить</button>
												<button type="button" class="kl-btn kl-btn-sm kl-btn-primary" disabled={busy} onclick={() => void handleApplyPendingTransport()}>Применить переход</button>
											</div>
										</div>
									{/if}
								</div>
							{/if}

							<div class="kl-card kl-hub-list">
								{#if tab === 0 && visibleNodes.length}
									<div class="kl-split-head" aria-hidden="true">
										<span>Узел</span><span>Доступ</span><span class="kl-split-panels"><span>Keenloom</span><span>Keenetic</span></span><span></span>
									</div>
								{/if}
								{#if tab === 2 && visibleNodes.length}
									<div class="kl-manage-head" aria-hidden="true">
										<span>Узел</span><span>Доступ</span><span>Доступные сети</span><span>Трафик</span><span>Управление</span>
									</div>
								{/if}
								{#each visibleNodes as n (n.id)}
									{@render nodeRow(n, false)}
								{:else}
									<div class="kl-hub-empty">{attentionOnly ? 'Все вопросы решены.' : 'Добавьте узел, чтобы подключить другой роутер.'}</div>
								{/each}
							</div>
						</div>

						{#if tab === 0 && current}
							<aside class="kl-card">{@render detailsCard(current)}</aside>
						{/if}
					</div>
				{:else if status.role === 'spoke' && status.spoke}
					{@const sp = status.spoke}
					{@const spAscActive = isAscActive(sp.asc)}
					{@const spokeEndpoint = sp.effectiveEndpoint || (sp.viaExitIface && sp.endpointOverride ? `${sp.endpointOverride}:${sp.port}` : `${sp.hubHost}:${sp.port}`)}
					{@const spokeTransport = `${sp.viaExitIface ? `Через ${sp.viaExitName || sp.viaExitIface}` : 'Напрямую'} · ${spAscActive ? 'AWG' : 'WG'}`}

					<div class="kl-hub-tools">
						<div class="kl-hub-summary">
							<div class="kl-summary-chips">
								<span class="kl-summary-chip">
									<span class="kl-status-dot" class:up={sp.enabled && sp.online} class:warn={sp.enabled && !sp.online}></span>
									<span>Подключение</span>
									<strong>{!sp.enabled ? 'Выключен' : sp.online ? 'В сети' : 'Ожидание связи'}</strong>
								</span>
								<span class="kl-summary-chip">
									<span>Мой IP в хабе</span>
									<CopyButton value={stripMask(sp.nodeTunIp)} class="font-semibold" />
								</span>
								{#if tab === 2}
									<span class="kl-summary-chip">
										<span>Адрес хаба</span>
										<CopyButton value={spokeEndpoint} sensitive class="font-semibold" />
									</span>
								{/if}
								<span class="kl-summary-chip">
									<span>Способ</span>
									<strong>{spokeTransport}</strong>
								</span>
							</div>
						</div>
					</div>

					{#if tab === 0}
						<div class:kl-hub-split={current !== undefined}>
							<div class="kl-hub-stack">
								{#if hubAsNode}
									<div class="kl-card kl-hub-card">{@render nodeRow(hubAsNode, true)}</div>
								{/if}
								<div class="kl-card kl-hub-list">
									{#if visibleNodes.length}
										<div class="kl-split-head" aria-hidden="true">
											<span>Узел</span><span>Доступ</span><span class="kl-split-panels"><span>Keenloom</span><span>Keenetic</span></span><span></span>
										</div>
									{/if}
									{#each visibleNodes as n (n.id)}
										{@render nodeRow(n, false)}
									{:else}
										<div class="kl-hub-empty">
											{sp.profile !== 'bidirectional'
												? `Режим этого узла — «${profileLabel(sp.profile)}». Чтобы видеть Хаб и другие узлы, переключите узел на «Обмен сетями» в настройках Хаба.`
												: sp.allowSpokeToSpoke
													? 'Других доступных узлов пока нет.'
													: 'Общение с другими узлами отключено администратором Хаба.'}
										</div>
									{/each}
								</div>
							</div>
							{#if current}
								<aside class="kl-card">{@render detailsCard(current)}</aside>
							{/if}
						</div>
					{:else}
						{@const spModelLabel = hubAsNode ? detectedModel(hubAsNode) : ''}
						{@const spVers = hubAsNode ? formatVersions(hubAsNode) : ''}
						{@const spLocalNets = sp.localSubnets ?? []}
						{@const spConflictSub = sp.virtualSubnet ? conflictLocalSubnet(sp.hubSubnets ?? []) : undefined}
						{@const spHasStandaloneVirt = Boolean(sp.virtualSubnet) && (!spConflictSub || !spLocalNets.includes(spConflictSub.cidr))}
						{@const spNetCount = spLocalNets.length + (spHasStandaloneVirt ? 1 : 0)}
						<div class="kl-hub-manage">
							<div class="kl-card kl-hub-card kl-hub-manage-card">
								<div class="kl-hub-manage-row kl-spoke-manage-row">
									<div class="kl-hub-identity" class:kl-id-stacked={Boolean(spModelLabel || spVers)}>
										<div class="kl-id-top">
											<span class="kl-card-icon" class:up={sp.enabled && sp.online} class:down={sp.enabled && !sp.online} class:off={!sp.enabled}>
												<Icon name="hub" size={19} />
											</span>
											<span class="kl-id-text">
												<span class="kl-name-row">
													<b>{sp.hubName}</b>
													<span class="kl-hub-badge">{!sp.enabled ? 'Выключен' : sp.online ? 'Подключено' : 'Ожидание'}</span>
												</span>
												<div class="kl-ip-copy"><CopyButton value={stripMask(sp.hubTunIp)} muted /></div>
											</span>
										</div>
										{#if spModelLabel || spVers}
											<div class="kl-id-meta">
												{#if spModelLabel}<span class="sub">{spModelLabel}</span>{/if}
												{#if spVers}<span class="sub">{spVers}</span>{/if}
											</div>
										{/if}
									</div>

									<input
										type="checkbox"
										switch
										class="kl-mob-switch"
										checked={sp.enabled}
										disabled={busy}
										title={sp.enabled ? 'Приостановить туннель (без удаления настроек)' : 'Включить туннель'}
										aria-label="Переключить подключение к Хабу"
										onchange={() => void handleToggleSpoke(!sp.enabled)}
									/>

									<div class="kl-hub-condition kl-hub-rules">
										<div class="kl-cond-row">
											<span class="kl-rule-label">Доступ узла</span>
											<span class="kl-rule-val kl-dd-icon">{@render accessIcon(sp.profile)}<span>{profileLabel(sp.profile)}</span></span>
										</div>
										<div class="kl-cond-row">
											<span class="kl-rule-label">Удалённое управление</span>
											<span class="kl-rule-val">{sp.allowRemoteAdmin ? 'вкл' : 'выкл'}</span>
										</div>
									</div>

									<div class="kl-hub-entry kl-hub-subnets">
										<div class="kl-mob-nets-head">
											<span class="kl-mob-field-label">Отдаём сети</span>
											<span class="sub">{spNetCount}</span>
										</div>
										<div class="kl-subnet-list">
											{#if spHasStandaloneVirt && sp.virtualSubnet}
												<div class="kl-subnet-item mapped">
													<span>{spConflictSub?.description?.trim() || spConflictSub?.name || 'Локальная сеть'}</span>
													<div class="kl-subnet-cidr">
														{#if spConflictSub}<span class="sub">{spConflictSub.cidr} →</span>{/if}
														<CopyButton value={sp.virtualSubnet} />
													</div>
												</div>
											{/if}
											{#each spLocalNets as cidr}
												{@const isVirt = Boolean(sp.virtualSubnet) && spConflictSub?.cidr === cidr}
												<div class="kl-subnet-item" class:mapped={isVirt}>
													<span>{localBridgeName(cidr) || 'Локальная сеть'}</span>
													<div class="kl-subnet-cidr">
														{#if isVirt && sp.virtualSubnet}
															<span class="sub">{cidr} →</span>
															<CopyButton value={sp.virtualSubnet} />
														{:else}
															<CopyButton value={cidr} muted />
														{/if}
													</div>
												</div>
											{/each}
											{#if spNetCount === 0}
												<span class="sub">Не открыты</span>
											{/if}
										</div>
									</div>

									<div class="kl-hub-head-actions">
										<button type="button" class="kl-icon-btn kl-node-act" title="Живой лог" aria-label="Живой лог" onclick={() => (logOpen = true)}>
											<Icon name="terminal" size={15} /><span class="kl-mob-btn-label">Логи</span>
										</button>
										<button type="button" class="kl-icon-btn kl-node-act" title="Изменить" aria-label="Настройки подключения" onclick={openEditSpoke}>
											<Icon name="edit" size={15} /><span class="kl-mob-btn-label">Изменить</span>
										</button>
										<button type="button" class="kl-icon-btn" title="Синхронизировать с Хабом" aria-label="Синхронизировать с Хабом" disabled={busy || !sp.enabled} onclick={() => void handleSpokeCheckin()}>
											<Icon name="refresh" size={15} />
										</button>
										<MoreMenu label="Ещё действия подключения">
											{#snippet children(close)}
												<button type="button" class="kl-more-menu-item is-danger" disabled={busy} onclick={() => { close(); void handleDisconnectSpoke(); }}>
													Удалить подключение
												</button>
											{/snippet}
										</MoreMenu>
										<input
											type="checkbox"
											switch
											class="kl-row-switch"
											checked={sp.enabled}
											disabled={busy}
											title={sp.enabled ? 'Приостановить туннель (без удаления настроек)' : 'Включить туннель'}
											aria-label="Переключить подключение к Хабу"
											onchange={() => void handleToggleSpoke(!sp.enabled)}
										/>
									</div>
								</div>

								{#if sp.pendingTransport}
									<div class="px-4 py-2.5 border-t border-border bg-subpanel flex items-center gap-2 text-[12.5px]">
										<span class="kl-badge kl-badge-warn">Смена транспорта</span>
										<span>
											Хаб готовит переход на <strong>{sp.pendingTransport.ascEnabled ? 'AmneziaWG' : 'WireGuard'}</strong>
											(<span class="tabular">:{sp.pendingTransport.listenPort}</span>) — узел переключится автоматически после применения на Хабе.
										</span>
									</div>
								{/if}
							</div>
						</div>
					{/if}
				{/if}
			</div>
		{/if}

	</div>
{/snippet}

{#if portal}
	<div class="kl-portal-page">
		<header class="kl-portal-topbar">
			<div class="kl-portal-topbar-inner">
				<div class="kl-portal-brand">
					<span class="kl-card-icon up"><Icon name="hub" size={18} /></span>
					<div class="min-w-0">
						<h1 class="kl-portal-title">{portalData?.hubName || 'Быстрый доступ'}</h1>
						{#if portalData?.viewerName}
							<div class="sub">{portalData.viewerName}</div>
						{/if}
					</div>
				</div>
				<div class="flex items-center gap-1.5">
					<button
						type="button"
						class="kl-icon-btn"
						title="Обновить"
						aria-label="Обновить данные страницы быстрого доступа"
						disabled={portalRefreshing}
						onclick={() => void loadPortal(true)}
					>
						<Icon name="refresh" size={16} />
					</button>
					<button
						type="button"
						class="kl-icon-btn"
						title="Сменить тему"
						aria-label="Переключить светлую и тёмную тему"
						onclick={() => theme.toggleQuick()}
					>
						<Icon name={theme.effective === 'dark' ? 'sun' : 'moon'} size={16} />
					</button>
					<a
						href="/?admin=1" data-sveltekit-reload
						class="kl-icon-btn"
						title="Вход для администратора Keenloom"
						aria-label="Вход для администратора Keenloom"
					>
						<Icon name="settings" size={16} />
					</a>
				</div>
			</div>
		</header>
		<main class="kl-portal-main">
			{#if portalError}
				<div class="kl-card p-6 flex flex-col gap-3">
					<div class="text-[15px] font-semibold">Страница быстрого доступа недоступна</div>
					<p class="kl-hint m-0">{portalError}</p>
					<p class="kl-hint m-0 text-[13px]">
						Убедитесь, что на устройстве включён туннель WireGuard / AmneziaWG к Хабу, или войдите в панель Keenloom.
					</p>
					<div class="flex flex-wrap gap-2 pt-1">
						<button type="button" class="kl-btn kl-btn-primary" onclick={() => void loadPortal(false)}>Повторить</button>
						<a href="/?admin=1" data-sveltekit-reload class="kl-btn">Войти в Keenloom</a>
					</div>
				</div>
			{:else}
				{@render hubWorkspaceBody()}
			{/if}
		</main>
	</div>
{:else}
	<ComponentGuard id="hub" name="Хаб">
		{@render hubWorkspaceBody()}
	</ComponentGuard>

	<HubFormModal
		bind:open={hubModalOpen}
		mode={hubModalMode}
		initialTab={hubModalTab}
		addLinkOnOpen={hubModalAddLink}
		editServiceIndex={hubModalEditServiceIdx}
		{status}
		{suggest}
	/>
	<SpokeFormModal bind:open={spokeModalOpen} mode={spokeModalMode} {status} />
	<HubNodeModal
		bind:open={nodeModalOpen}
		node={editingNode}
		initialTab={nodeModalTab}
		addOnOpen={nodeModalAddOnOpen}
		editServiceIndex={nodeModalEditServiceIdx}
		allowSpokeToSpoke={Boolean(status?.hub?.allowSpokeToSpoke)}
		onCreated={handleNodeCreated}
		onSaved={refreshSilent}
	/>
	<InviteModal bind:open={inviteOpen} title={inviteTitle} invite={inviteText} />
	<WGConfigModal bind:open={wgConfigOpen} nodeId={wgConfigNodeId} title={wgConfigTitle} />
	<LiveLogModal
		bind:open={logOpen}
		title={status?.role === 'spoke' ? 'Логи подключения к Хабу' : 'Логи Хаба'}
		fetchLogs={async () => (await api.hubLogs(200)).lines ?? []}
	/>
{/if}

<style>
	.kl-hub-workspace {
		container: panel / inline-size;
		overflow-wrap: anywhere;
	}
	.kl-hub-workspace :global(button:focus-visible) {
		outline: 2px solid var(--accent);
		outline-offset: 2px;
	}
	.sub, dt, .kl-hub-entry, .kl-hub-notice, .kl-hub-traffic {
		color: var(--text-muted);
		font-size: var(--fs-sub);
	}
	.sub {
		display: block;
	}
	.kl-hub-problem {
		color: var(--warn);
	}
	.kl-hub-tools, .kl-hub-summary, .kl-hub-line, .kl-hub-row, .kl-hub-identity,
	.kl-hub-actions, .kl-hub-condition, .kl-hub-service, .kl-hub-launch,
	.kl-hub-filters, .kl-hub-link, .kl-hub-tools-right,
	.kl-hub-head-actions, .kl-hub-dl > div {
		display: flex;
		align-items: center;
		gap: 10px;
	}
	.kl-hub-tools, .kl-hub-line, .kl-hub-dl > div {
		justify-content: space-between;
	}
	.kl-hub-tools {
		margin-bottom: 16px;
		flex-wrap: wrap;
	}
	.kl-hub-summary {
		flex-wrap: wrap;
		gap: 8px 12px;
	}
	.kl-hub-tools-right, .kl-hub-filters {
		flex-wrap: wrap;
	}
	.kl-hub-head-actions {
		gap: 4px;
		flex: none;
	}
	.kl-hub-attention, .kl-hub-filters button {
		font-size: var(--fs-sub);
		font-weight: 550;
		padding: 6px 10px;
		border-radius: var(--radius-md);
		cursor: pointer;
	}
	.kl-hub-attention {
		color: var(--warn);
		background: var(--warn-soft);
	}
	.kl-hub-attention:hover {
		outline: 1px solid currentColor;
	}
	.kl-hub-split {
		display: grid;
		grid-template-columns: minmax(0, 1.9fr) minmax(290px, 1fr);
		align-items: start;
		gap: 16px;
	}
	.kl-hub-stack {
		display: flex;
		flex-direction: column;
		gap: 12px;
		min-width: 0;
	}
	.kl-hub-card {
		border-color: color-mix(in srgb, var(--accent) 28%, var(--border));
	}
	.kl-hub-manage-row {
		display: grid;
		grid-template-columns: minmax(0, 1.35fr) minmax(0, 0.85fr) minmax(0, 1.95fr) 160px;
		align-items: center;
		gap: 16px;
		padding: 14px;
		min-height: 76px;
	}
	.kl-spoke-manage-row {
		grid-template-columns: minmax(0, 1.35fr) minmax(0, 1.05fr) minmax(0, 1.45fr) 210px;
	}
	.kl-hub-manage-row .kl-hub-head-actions {
		justify-content: flex-start;
	}
	.kl-hub-rules {
		gap: 4px;
	}
	.kl-cond-row {
		display: flex;
		align-items: center;
		gap: 5px;
		width: 100%;
	}
	.kl-rule-label {
		font-size: var(--fs-sub);
		color: var(--text-muted);
	}
	.kl-rule-label::after {
		content: ':';
	}
	.kl-rule-val {
		font-size: var(--fs-sub);
		font-weight: 500;
		color: var(--text);
	}
	.kl-mob-s2s {
		display: none;
	}
	.kl-uptime-line {
		padding: 0 14px 10px 14px;
	}
	.kl-hub-list {
		min-width: 0;
	}
	.kl-hub-record {
		border-inline-start: 3px solid transparent;
	}
	.kl-hub-record.clickable {
		cursor: pointer;
	}
	.kl-hub-record:first-child {
		border-start-start-radius: inherit;
		border-start-end-radius: inherit;
	}
	.kl-hub-record:last-child {
		border-end-start-radius: inherit;
		border-end-end-radius: inherit;
	}
	.kl-hub-record + .kl-hub-record, .kl-hub-dl, .kl-hub-service + .kl-hub-service {
		border-top: 1px solid var(--border);
	}
	.kl-hub-row {
		padding: 14px;
		min-height: 76px;
	}
	.hub-record .kl-hub-row {
		padding-block: 14px;
	}
	.kl-hub-identity, .kl-hub-launch {
		text-align: left;
		min-width: 0;
		flex: 1;
	}
	.kl-hub-identity.kl-id-stacked {
		flex-direction: column;
		align-items: stretch;
		gap: 6px;
	}
	.kl-id-top {
		display: flex;
		align-items: center;
		gap: 10px;
		min-width: 0;
		width: 100%;
	}
	.kl-id-meta {
		display: flex;
		flex-direction: column;
		gap: 1px;
		min-width: 0;
	}
	.kl-id-meta .sub {
		line-height: 1.3;
	}
	.kl-identity-hit {
		flex: none;
		display: flex;
		align-items: center;
		cursor: pointer;
	}
	.kl-id-text {
		display: flex;
		flex-direction: column;
		gap: 1px;
		min-width: 0;
		flex: 1;
		align-items: flex-start;
	}
	.kl-id-text .sub {
		margin-top: 0;
		line-height: 1.3;
	}
	.kl-mob-switch, .kl-mob-btn-label, .kl-mob-field-label, .kl-mob-nets-head, .kl-hub-compact {
		display: none;
	}
	.kl-subnet-list {
		display: flex;
		flex-direction: column;
		gap: 8px;
		min-width: 0;
	}
	.kl-name-row {
		display: flex;
		align-items: center;
		gap: 6px;
		min-width: 0;
		max-width: 100%;
		text-align: left;
		line-height: 1.25;
		padding: 0;
		cursor: pointer;
	}
	.kl-name-row b, .kl-hub-launch b {
		font-size: 15px;
		font-weight: 600;
	}
	.kl-name-row b {
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
		min-width: 0;
	}
	.kl-identity-hit:hover + .kl-id-text .kl-name-row b,
	.kl-name-row:hover b,
	.kl-hub-launch:hover b,
	.kl-hub-link {
		color: var(--accent-nav);
	}
	.kl-ip-copy {
		font-size: var(--fs-sub);
		line-height: 1.2;
	}
	.kl-hub-badge {
		flex: none;
		padding: 1px 6px;
		border-radius: var(--radius-md);
		background: var(--bg-subpanel);
		color: var(--text-muted);
		font-size: 11px;
		font-weight: 600;
	}
	.kl-hub-identity .kl-card-icon {
		background: var(--bg-subpanel);
		color: var(--text-muted);
		height: 36px;
		width: 36px;
	}
	.kl-hub-identity .kl-card-icon.up {
		color: color-mix(in srgb, var(--ok) 72%, var(--text-muted));
		background: color-mix(in srgb, var(--ok) 12%, var(--bg-subpanel));
	}
	.kl-hub-identity .kl-card-icon.down {
		color: color-mix(in srgb, var(--err) 78%, var(--text-muted));
		background: color-mix(in srgb, var(--err) 12%, var(--bg-subpanel));
	}
	.kl-hub-identity .kl-card-icon.off {
		color: var(--text-faint);
		opacity: 0.7;
	}
	.kl-hub-record.active {
		background: var(--accent-soft);
		border-inline-start-color: var(--accent);
	}
	.kl-hub-record.active .kl-card-icon,
	.kl-hub-record.active .kl-hub-arrow {
		background: var(--surface);
	}
	.kl-hub-record.active .kl-card-icon.up {
		background: color-mix(in srgb, var(--ok) 16%, var(--surface));
	}
	.kl-hub-record.active .kl-card-icon.down {
		background: color-mix(in srgb, var(--err) 16%, var(--surface));
	}
	.kl-hub-record.active .kl-hub-arrow {
		color: var(--accent-nav);
	}
	.kl-hub-condition {
		flex-direction: column;
		align-items: flex-start;
		gap: 2px;
		min-width: 116px;
	}
	.kl-access-label {
		display: inline-flex;
		align-items: center;
		gap: 6px;
	}
	.kl-access-ico {
		display: inline-flex;
		align-items: center;
		color: var(--accent);
		flex: none;
	}
	.kl-s2s-row {
		font-size: 12px;
	}
	.kl-dd-icon {
		display: inline-flex;
		align-items: center;
		justify-content: flex-end;
		gap: 6px;
	}
	.kl-section-label {
		color: var(--text-muted);
		font-weight: 500;
	}
	.kl-hub-links-head {
		margin-top: 16px;
	}
	.kl-heading-text {
		display: flex;
		flex-direction: column;
		gap: 2px;
		min-width: 0;
	}
	.kl-hub-heading .kl-card-icon {
		background: var(--bg-subpanel);
		color: var(--text-muted);
		height: 36px;
		width: 36px;
	}
	.kl-hub-heading .kl-card-icon.up {
		color: color-mix(in srgb, var(--ok) 72%, var(--text-muted));
		background: color-mix(in srgb, var(--ok) 12%, var(--bg-subpanel));
	}
	.kl-hub-heading .kl-card-icon.down {
		color: color-mix(in srgb, var(--err) 78%, var(--text-muted));
		background: color-mix(in srgb, var(--err) 12%, var(--bg-subpanel));
	}
	.kl-hub-heading .kl-card-icon.off {
		color: var(--text-faint);
		opacity: 0.7;
	}
	.kl-compact-head {
		margin-bottom: 0;
		padding-bottom: 10px;
		align-items: flex-start;
	}
	.kl-compact-head-minimal {
		align-items: center;
		padding-bottom: 8px;
	}
	.kl-compact-meta {
		display: flex;
		flex-direction: column;
		gap: 2px;
		min-width: 0;
	}
	.kl-hub-pending, .kl-hub-service small {
		color: var(--warn);
		font-size: var(--fs-badge);
		font-weight: 600;
	}
	.kl-hub-link {
		font-size: var(--fs-sub);
		font-weight: 600;
		gap: 4px;
		padding-block: 6px;
		cursor: pointer;
	}
	.kl-hub-link:hover, .kl-hub-pending:hover {
		text-decoration: underline;
	}
	.kl-hub-links {
		display: grid;
		grid-template-columns: 1.35fr 0.85fr;
		align-items: center;
		gap: 8px;
	}
	.kl-panel-tile {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 6px;
		min-width: 0;
		height: 32px;
		padding: 0 9px;
		border-radius: var(--radius-md);
		border: 1px solid var(--border-strong);
		background: var(--bg-subpanel);
		color: var(--text-faint);
		transition: background 0.14s, border-color 0.14s, color 0.14s;
	}
	.kl-panel-tile:hover {
		background: var(--bg-hover);
		border-color: var(--accent-border);
		color: var(--accent);
	}
	.kl-panel-txt {
		display: flex;
		align-items: baseline;
		gap: 5px;
		min-width: 0;
	}
	.kl-panel-k-desk {
		font-size: 10.5px;
		font-weight: 700;
		letter-spacing: 0.03em;
		color: var(--text-faint);
		flex-shrink: 0;
	}
	.kl-panel-k-mob {
		display: none;
		font-size: 10px;
		font-weight: 700;
		letter-spacing: 0.04em;
		text-transform: uppercase;
		color: var(--text-faint);
		line-height: 1.2;
	}
	.kl-panel-v {
		font-size: 12.5px;
		font-weight: 600;
		color: var(--accent);
		white-space: nowrap;
		overflow: hidden;
		text-overflow: ellipsis;
	}
	.kl-hub-versions {
		display: block;
		font-size: 12px;
		overflow-wrap: anywhere;
	}
	.kl-hub-entry {
		flex: 1;
		min-width: 0;
	}
	.kl-split-head, .kl-manage-head {
		padding: 10px 14px;
		border-bottom: 1px solid var(--border);
		font-size: var(--fs-badge);
		font-weight: 600;
		color: var(--text-muted);
		text-align: left;
	}
	.kl-split-head, .kl-hub-split .kl-hub-row {
		display: grid;
		grid-template-columns: minmax(0, 1fr) 150px 260px 32px;
		align-items: center;
		gap: 16px;
	}
	.kl-split-panels {
		display: grid;
		grid-template-columns: 1.35fr 0.85fr;
		gap: 8px;
	}
	.kl-hub-split .kl-hub-condition {
		min-width: 0;
		justify-self: start;
		align-items: flex-start;
		text-align: left;
	}
	.kl-hub-split .kl-hub-entry {
		flex: none;
		width: 260px;
	}
	.kl-manage-head, .kl-hub-manage .kl-hub-row {
		display: grid;
		grid-template-columns: minmax(0, 1.35fr) minmax(0, 0.85fr) minmax(0, 1.2fr) minmax(0, 0.75fr) 160px;
		align-items: center;
		gap: 16px;
	}
	.kl-hub-manage .kl-hub-actions {
		justify-content: flex-start;
		gap: 4px;
	}
	.kl-row-switch {
		margin-inline-start: 8px;
	}
	.kl-hub-subnets {
		display: flex;
		flex-direction: column;
		gap: 10px;
		line-height: 1.4;
	}
	.kl-subnet-item {
		display: flex;
		flex-direction: column;
		gap: 2px;
	}
	.kl-subnet-item > span:first-child {
		color: var(--text);
	}
	.kl-subnet-cidr {
		display: flex;
		align-items: center;
		flex-wrap: wrap;
		gap: 4px;
		font-size: var(--fs-sub);
		line-height: 1.3;
	}
	.kl-hub-details {
		padding: 20px;
		font-size: var(--fs-sub);
	}
	.kl-hub-details strong {
		font-size: var(--fs-h2);
		font-weight: 650;
	}
	.kl-hub-details b, .kl-hub-details dd, .kl-hub-service span {
		font-weight: 500;
	}
	.kl-hub-heading {
		display: flex;
		align-items: center;
		gap: 12px;
		min-width: 0;
		overflow-wrap: anywhere;
	}
	.kl-hub-heading strong {
		font-size: 16px;
	}
	.kl-hub-details > .kl-hub-line:first-child {
		margin-bottom: 12px;
	}
	.kl-hub-request-box, .kl-hub-notice {
		margin-top: 12px;
		padding: 10px;
		border-radius: var(--radius-md);
		font-size: var(--fs-sub);
	}
	.kl-hub-request-box {
		color: var(--warn);
		background: var(--warn-soft);
	}
	.kl-hub-notice {
		background: var(--bg-subpanel);
	}
	.kl-hub-dl {
		margin: 16px 0 0;
		padding: 16px 0;
		border-bottom: 1px solid var(--border);
	}
	.kl-hub-dl > div {
		align-items: baseline;
		flex-wrap: wrap;
		padding: 4px 0;
	}
	.kl-hub-dl dd {
		font-size: var(--fs-sub);
		font-weight: 500;
		text-align: end;
	}
	.kl-hub-networks {
		padding: 16px 0;
		border-bottom: 1px solid var(--border);
	}
	.kl-hub-network {
		border-left: 2px solid var(--border);
		margin-top: 12px;
		padding-left: 10px;
		line-height: 1.6;
		overflow-wrap: anywhere;
	}
	.kl-hub-network.mapped {
		border-color: var(--accent);
	}
	.kl-hub-via {
		color: var(--accent-nav);
	}
	.kl-hub-service {
		width: 100%;
		padding-block: 12px;
		color: var(--text-muted);
		text-align: left;
		cursor: pointer;
	}
	.kl-hub-service span {
		flex: 1;
		color: var(--text);
		font-size: var(--fs-sub);
		overflow-wrap: anywhere;
		min-width: 0;
	}
	.kl-hub-service:hover, .kl-hub-service:hover span {
		color: var(--accent-nav);
	}
	.kl-links-controls {
		display: flex;
		align-items: center;
		gap: 10px;
		flex: 1;
		min-width: min(100%, 260px);
		flex-wrap: wrap;
	}
	.kl-search-wrap {
		display: flex;
		align-items: center;
		gap: 6px;
		flex: 1;
		min-width: min(100%, 220px);
		max-width: 420px;
	}
	.kl-hub-search {
		position: relative;
		flex: 1;
		min-width: 0;
	}
	.kl-hub-search svg {
		position: absolute;
		top: 50%;
		left: 12px;
		transform: translateY(-50%);
		color: var(--text-faint);
	}
	.kl-hub-search input {
		padding-left: 40px;
		width: 100%;
	}
	.kl-clear-filters-btn {
		flex: none;
		border: 1px solid var(--border);
		background: var(--surface);
	}
	.kl-node-filter {
		position: relative;
		display: inline-flex;
		align-items: center;
		width: 264px;
		flex: none;
	}
	.kl-node-filter svg {
		position: absolute;
		left: 11px;
		color: var(--text-faint);
		pointer-events: none;
	}
	.kl-node-filter select {
		padding-left: 32px;
		width: 100%;
		text-overflow: ellipsis;
	}
	.kl-hub-filters {
		gap: 4px;
	}
	.kl-hub-filters button {
		color: var(--text-muted);
	}
	.kl-hub-filters button[aria-pressed='true'] {
		background: var(--accent-soft);
		color: var(--accent-nav);
	}
	@media (hover: hover) and (pointer: fine) {
		.kl-hub-filters button:hover {
			background: var(--accent-soft);
			color: var(--accent-nav);
		}
	}
	.kl-group-toggle {
		display: inline-flex;
		align-items: center;
		gap: 5px;
		margin-inline-start: 4px;
		border: 1px solid var(--border);
	}
	.kl-group-toggle[aria-pressed='true'] {
		border-color: var(--accent-border);
	}
	.kl-catalog-sections {
		display: flex;
		flex-direction: column;
		gap: 20px;
	}
	.kl-catalog-section {
		display: flex;
		flex-direction: column;
		gap: 10px;
	}
	.kl-catalog-section-head {
		display: flex;
		align-items: center;
		gap: 8px;
		font-size: 13px;
		font-weight: 600;
		color: var(--text-muted);
	}
	.kl-catalog-card-acts {
		display: flex;
		align-items: center;
		gap: 2px;
		flex: none;
	}
	.kl-hub-catalog {
		display: grid;
		grid-template-columns: repeat(auto-fill, minmax(min(100%, 290px), 1fr));
		gap: 14px;
	}
	.kl-hub-catalog article {
		display: grid;
		grid-template-columns: 1fr auto;
		gap: 12px;
		padding: 16px 16px 10px;
	}
	.kl-hub-catalog article .kl-hub-line {
		grid-column: 1 / -1;
		border-top: 1px solid var(--border);
		padding-top: 6px;
	}
	.kl-hub-star[aria-pressed='true'] {
		color: var(--warn);
	}
	.kl-hub-star[aria-pressed='true'] svg {
		fill: currentColor;
	}
	.kl-hub-empty {
		padding: 28px;
		display: grid;
		justify-items: center;
		gap: 10px;
		grid-column: 1 / -1;
		color: var(--text-muted);
	}

	@container panel (max-width: 1000px) {
		.kl-split-head, .kl-manage-head {
			display: none;
		}
		.kl-hub-split .kl-hub-row {
			display: grid;
			grid-template-columns: 1fr auto auto;
			gap: 4px 12px;
		}
		.kl-hub-split .kl-hub-condition {
			justify-self: end;
			align-items: flex-end;
			text-align: end;
		}
		.kl-hub-split .kl-hub-entry {
			grid-column: 1 / 3;
			grid-row: 2;
			margin-left: 46px;
			width: auto;
		}
		.kl-hub-links {
			display: flex;
			flex-wrap: wrap;
		}
		.kl-hub-split .kl-hub-arrow {
			grid-column: 3;
			grid-row: 1 / 3;
		}
		.kl-hub-manage .kl-hub-list {
			background: transparent;
			border: none;
			box-shadow: none;
			display: flex;
			flex-direction: column;
			gap: 12px;
		}
		.kl-hub-manage .kl-hub-record {
			background: var(--surface);
			border: 1px solid var(--border);
			border-radius: var(--radius-lg);
			border-inline-start: 1px solid var(--border);
		}
		.kl-hub-manage .kl-hub-record + .kl-hub-record {
			border-top: 1px solid var(--border);
		}
		.kl-hub-manage .kl-hub-row,
		.kl-hub-manage-row {
			display: grid;
			grid-template-columns: minmax(0, 1fr) auto;
			gap: 10px 12px;
			padding: 14px;
		}
		.kl-hub-manage-row .kl-hub-head-actions {
			grid-column: 1 / -1;
			justify-content: stretch;
			gap: 8px;
			padding-top: 10px;
			border-top: 1px solid var(--border);
		}
		.kl-hub-manage .kl-mob-switch {
			display: inline-block;
			justify-self: end;
			align-self: start;
			margin-top: 4px;
		}
		.kl-hub-manage .kl-hub-condition {
			grid-column: 1 / -1;
			flex-direction: column;
			align-items: stretch;
			gap: 8px;
			min-width: 0;
			padding-top: 10px;
			border-top: 1px solid var(--border);
		}
		.kl-hub-manage .kl-cond-row {
			justify-content: space-between;
			gap: 12px;
		}
		.kl-hub-manage .kl-rule-label::after {
			content: '';
		}
		.kl-hub-manage .kl-desk-s2s {
			display: none;
		}
		.kl-hub-manage .kl-mob-s2s {
			display: inline;
		}
		.kl-hub-manage .kl-mob-field-label {
			display: inline;
			font-size: var(--fs-sub);
			color: var(--text-muted);
			font-weight: 500;
		}
		.kl-hub-manage .kl-hub-condition .kl-access-label {
			color: var(--text);
			font-weight: 500;
			font-size: var(--fs-sub);
		}
		.kl-hub-manage .kl-hub-pending-actions {
			text-align: left;
		}
		.kl-hub-manage .kl-hub-entry {
			grid-column: 1 / -1;
			display: flex;
			flex-direction: column;
			gap: 8px;
			padding-top: 10px;
			border-top: 1px solid var(--border);
		}
		.kl-hub-manage .kl-hub-entry.kl-mob-empty-nets {
			display: none;
		}
		.kl-hub-manage .kl-mob-nets-head {
			display: flex;
			align-items: center;
			justify-content: space-between;
			gap: 8px;
		}
		.kl-hub-manage .kl-subnet-list {
			align-items: stretch;
			text-align: left;
			gap: 8px;
		}
		.kl-hub-manage .kl-subnet-item {
			border-left: 2px solid var(--border);
			padding-left: 10px;
			line-height: 1.5;
		}
		.kl-hub-manage .kl-subnet-item.mapped {
			border-color: var(--accent);
		}
		.kl-hub-manage .kl-hub-traffic {
			grid-column: 1 / -1;
			display: flex;
			align-items: center;
			justify-content: space-between;
			gap: 10px;
			padding-top: 8px;
			border-top: 1px solid var(--border);
		}
		.kl-hub-manage .kl-hub-traffic.kl-mob-no-traffic {
			display: none;
		}
		.kl-hub-manage .kl-hub-actions {
			grid-column: 1 / -1;
			justify-self: stretch;
			gap: 8px;
			padding-top: 10px;
			margin-top: 2px;
			border-top: 1px solid var(--border);
		}
		.kl-hub-manage .kl-hub-actions .kl-row-switch,
		.kl-hub-manage-row .kl-row-switch {
			display: none;
		}
		.kl-hub-manage .kl-node-act {
			flex: 1;
			width: auto;
			height: 32px;
			padding: 0 8px;
			border: 1px solid var(--border);
			background: var(--surface);
			border-radius: var(--radius-md);
			gap: 5px;
			font-size: 13px;
			font-weight: 500;
			color: var(--text);
			white-space: nowrap;
		}
		.kl-hub-manage .kl-node-act:hover {
			background: var(--bg-hover);
			border-color: var(--accent-border);
			color: var(--accent);
		}
		.kl-hub-manage .kl-mob-btn-label {
			display: inline;
		}
	}

	@container panel (max-width: 840px) {
		.kl-hub-split {
			display: block;
		}
		.kl-hub-split aside {
			display: none;
		}
		.kl-hub-split .kl-hub-list {
			background: transparent;
			border: none;
			box-shadow: none;
			display: flex;
			flex-direction: column;
			gap: 12px;
		}
		.kl-hub-split .kl-hub-record {
			background: var(--surface);
			border: 1px solid var(--border);
			border-radius: var(--radius-lg);
			border-inline-start: 1px solid var(--border);
		}
		.kl-hub-split .kl-hub-record + .kl-hub-record {
			border-top: 1px solid var(--border);
		}
		.kl-hub-split .kl-hub-card .kl-hub-record {
			border: none;
		}
		.kl-hub-split .kl-hub-record.active:not(.expanded) {
			background: var(--surface);
			border-inline-start-color: var(--border);
		}
		.kl-hub-split .kl-hub-record.expanded {
			border-color: color-mix(in srgb, var(--accent) 45%, var(--border));
		}
		.kl-hub-split .kl-hub-record.expanded .kl-hub-condition {
			display: none;
		}
		.kl-hub-compact {
			display: block;
			border-top: 1px solid var(--border);
			background: var(--bg-subpanel);
			border-radius: 0 0 var(--radius-lg) var(--radius-lg);
		}
		.kl-hub-compact .kl-hub-details {
			padding: 14px 16px;
		}
		.kl-hub-compact .kl-hub-dl {
			margin-top: 0;
		}
		.kl-hub-record.expanded .kl-uptime-line {
			display: none;
		}
		.kl-hub-arrow {
			transition: transform 0.15s;
			transform: rotate(90deg);
		}
		.kl-hub-record.expanded .kl-hub-arrow {
			transform: rotate(-90deg);
		}
		.kl-hub-split .kl-hub-row {
			display: grid;
			grid-template-columns: minmax(0, 1fr) auto;
			gap: 8px 10px;
		}
		.kl-hub-split .kl-hub-entry {
			grid-column: 1 / -1;
			grid-row: 2;
			margin-left: 0;
			width: 100%;
			padding-right: 40px;
		}
		.kl-hub-split .kl-hub-arrow {
			grid-column: 2;
			grid-row: 2;
			justify-self: end;
			align-self: center;
			z-index: 1;
		}
		.kl-hub-links {
			display: grid;
			grid-template-columns: 1.35fr 0.85fr;
			gap: 8px;
			width: 100%;
		}
	}

	@container panel (max-width: 540px) {
		.kl-hub-tools {
			gap: 12px;
			align-items: stretch;
		}
		.kl-hub-tools-right, .kl-hub-summary, .kl-search-wrap, .kl-hub-search, .kl-links-controls, .kl-node-filter {
			width: 100%;
			max-width: none;
		}
		.kl-hub-tools-right > .kl-btn {
			flex: 1;
			justify-content: center;
		}
		.kl-hub-row, .kl-hub-split .kl-hub-row {
			padding: 12px 10px;
			gap: 8px 6px;
		}
		.kl-hub-identity {
			gap: 8px;
		}
		.kl-hub-identity .kl-card-icon {
			width: 30px;
			height: 30px;
		}
		.kl-hub-filters button {
			padding: 8px 6px;
			font-size: 12px;
		}
		.kl-hub-links {
			gap: 6px;
		}
	}
	.kl-portal-page {
		min-height: 100dvh;
		display: flex;
		flex-direction: column;
	}
	.kl-portal-topbar {
		position: sticky;
		top: 0;
		z-index: 20;
		background: var(--bg-topbar);
		border-bottom: 1px solid var(--border);
	}
	.kl-portal-topbar-inner {
		max-width: 1120px;
		margin: 0 auto;
		padding: 10px 16px;
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 12px;
	}
	.kl-portal-brand {
		display: flex;
		align-items: center;
		gap: 10px;
		min-width: 0;
	}
	.kl-portal-title {
		margin: 0;
		font-size: 16px;
		font-weight: 700;
		line-height: 1.2;
		white-space: nowrap;
		overflow: hidden;
		text-overflow: ellipsis;
	}
	.kl-portal-main {
		container: panel / inline-size;
		width: 100%;
		max-width: 1120px;
		margin: 0 auto;
		padding: 16px;
		flex: 1;
	}
</style>
