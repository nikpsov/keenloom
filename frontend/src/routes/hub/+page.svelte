<script lang="ts">
	import { onDestroy, onMount } from 'svelte';
	import { api, type HubNodeView } from '$lib/api';
	import { app } from '$lib/app.svelte';
	import { hubStore } from '$lib/hub.svelte';
	import { ui } from '$lib/ui.svelte';
	import ComponentGuard from '$lib/components/ComponentGuard.svelte';
	import InfoTip from '$lib/components/InfoTip.svelte';
	import CopyButton from '$lib/components/ui/CopyButton.svelte';
	import Icon from '$lib/components/ui/Icon.svelte';
	import LiveLogModal from '$lib/components/ui/LiveLogModal.svelte';
	import MoreMenu from '$lib/components/ui/MoreMenu.svelte';
	import HubOverview from '$lib/features/hub/HubOverview.svelte';
	import HubServices from '$lib/features/hub/HubServices.svelte';
	import HubFormModal from '$lib/features/hub/HubFormModal.svelte';
	import HubNodeModal from '$lib/features/hub/HubNodeModal.svelte';
	import InviteModal from '$lib/features/hub/InviteModal.svelte';
	import { serviceBlock, virtualSource } from '$lib/features/hub/services';
	import RemoteAdminLinks from '$lib/features/hub/RemoteAdminLinks.svelte';
	import SpokeFormModal from '$lib/features/hub/SpokeFormModal.svelte';
	import SubnetList from '$lib/features/hub/SubnetList.svelte';
	import { isAscActive, profileLabel } from '$lib/features/hub/asc';
	import { createPoller, createVisibleRefresh } from '$lib/utils/async';
	import { getErrorMessage } from '$lib/utils/errors';
	import { formatBytes, stripMask } from '$lib/utils/format';

	let busy = $state(false);
	import { expandedList } from '$lib/expanded.svelte';
	const expanded = expandedList('hub');
	const nodesExpanded = $derived(expanded.has('nodes'));
	const peersExpanded = $derived(expanded.has('peers'));

	const status = $derived(hubStore.status);
	const suggest = $derived(hubStore.suggest);
	const initialLoading = $derived(!hubStore.loaded);

	// Состояние модалок (логика форм вынесена в lib/features/hub/*)
	let hubModalOpen = $state(false);
	let hubModalMode = $state<'create' | 'edit'>('create');

	let spokeModalOpen = $state(false);
	let spokeModalMode = $state<'join' | 'edit'>('join');

	let nodeModalOpen = $state(false);
	let editingNode = $state<HubNodeView | null>(null);

	let inviteOpen = $state(false);
	let inviteTitle = $state('');
	let inviteText = $state('');

	let logOpen = $state(false);

	function localBridgeName(cidr: string): string {
		return status?.localSubnets?.find((s) => s.cidr === cidr)?.name || '';
	}

	function conflictLocalBridge(hubSubnets: string[]): string {
		return status?.localSubnets?.find((s) => hubSubnets.includes(s.cidr))?.name || 'Bridge0';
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
		hubModalOpen = true;
	}

	function openEditHub() {
		hubModalMode = 'edit';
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

	let serviceIndex = $state(-1);

	function openAddNode() {
		serviceIndex = -1;
		editingNode = null;
		nodeModalOpen = true;
	}

	function openEditNode(node: HubNodeView, index = -1) {
		serviceIndex = index;
		editingNode = node;
		nodeModalOpen = true;
	}

	async function handleNodeCreated(res: { node: HubNodeView; invite: string }) {
		inviteTitle = `Ссылка подключения — ${res.node.name}`;
		inviteText = res.invite;
		inviteOpen = true;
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

	async function handleApplyPendingTransport() {
		const hub = status?.hub;
		if (!hub?.pendingTransport) return;
		const ready = hub.nodes.filter((n) => n.transportReady).length;
		const total = hub.nodes.length;
		if (ready < total) {
			const ok = await ui.confirm({
				title: 'Применить переход сейчас?',
				message: `К переходу готовы ${ready} из ${total} узлов. Несинхронизированные узлы потребуют обновления ссылки klhub:// вручную.`,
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
			app.notify('Подготовленный переход транспорта отменён');
		});
	}

	async function handleDeleteHub() {
		const ok = await ui.confirm({
			title: 'Удалить Хаб?',
			message: 'Будут удалены Хаб, все его узлы, интерфейс WireGuard и маршруты Хаба на этом роутере.',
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
			app.notifySuccess(approve ? 'Подсети одобрены' : 'Запрос отклонён');
			await refreshSilent();
		});
	}

	async function handleDeleteNode(node: HubNodeView) {
		const ok = await ui.confirm({
			title: 'Удалить узел?',
			message: `Узел «${node.name}» (${node.tunnelIp}) будет удалён с Хаба.`,
			confirmLabel: 'Удалить',
			danger: true
		});
		if (!ok) return;
		await runBusy(async () => {
			await api.hubDeleteNode(node.id);
			app.notifySuccess('Узел удалён');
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

	const tabs = ['Обзор', 'Подключения', 'Сервисы'];
	let tab = $state(0);
	const buttons: HTMLButtonElement[] = [];

	function selectTab(index: number) {
		tab = index;
		buttons[index]?.focus();
	}

	function navigate(event: KeyboardEvent, index: number) {
		const next: Record<string, number> = {
			ArrowRight: (index + 1) % tabs.length,
			ArrowLeft: (index + tabs.length - 1) % tabs.length,
			Home: 0, End: tabs.length - 1
		};
		if (!Object.hasOwn(next, event.key)) return;
		event.preventDefault();
		selectTab(next[event.key]);
	}
</script>

<ComponentGuard id="hub" name="Хаб">
	<div class="flex flex-col gap-4">
		{#if initialLoading}
			<div class="kl-card p-6 text-center kl-hint">Загрузка состояния Хаба…</div>
		{:else if !status?.role}
			<!-- Выбор роли -->
			<div class="grid grid-cols-1 md:grid-cols-2 gap-4">
				<div class="kl-card p-5 flex flex-col justify-between gap-4">
					<div>
						<div class="flex items-center justify-between gap-2 mb-2">
							<div class="kl-label-row">
								<h2 class="text-[16px] font-bold m-0">Создать хаб</h2>
								<InfoTip text="Главный роутер с белым IP или KeenDNS / Netcraze, принимающий подключения остальных роутеров." />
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
								<InfoTip text="Удалённый роутер. Может работать за CGNAT и подключаться напрямую или поверх туннеля VK TURN." />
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
		{:else if status.role === 'hub' && status.hub}
			{@const hub = status.hub}
			{@const onlineNodes = hub.nodes.filter((n) => n.online).length}
			{@const ascActive = isAscActive(hub.wgAsc)}
			<div class="kl-tablist" role="tablist" aria-label="Разделы Хаба">
				{#each tabs as title, i}
					<button type="button" class="kl-tab" role="tab" id="hub-tab-{i}"
						aria-selected={tab === i} aria-controls="hub-content" tabindex={tab === i ? 0 : -1}
						bind:this={buttons[i]} onclick={() => selectTab(i)} onkeydown={e => navigate(e, i)}>{title}</button>
				{/each}
			</div>
			<div class="kl-tabpanel-body" id="hub-content" role="tabpanel" aria-labelledby="hub-tab-{tab}">
			{#if tab === 0}
				<HubOverview {hub} edit={openEditNode} add={openAddNode} connections={() => selectTab(1)} />
			{:else if tab === 2}
				<HubServices {hub} edit={openEditNode} connections={() => selectTab(1)} />
			{:else}

			<div class="kl-toolbar-c kl-summary-strip">
				<div class="kl-summary-chips">
					<span class="kl-summary-chip">
						<span class="kl-status-dot" class:up={onlineNodes > 0}></span>
						<span>В сети</span>
						<strong class="tabular">{onlineNodes} из {hub.nodes.length}</strong>
					</span>
					<span class="kl-summary-chip">
						<span>Внешний хост</span>
						<CopyButton value={hub.externalHost} sensitive class="font-semibold" />
					</span>
					<span class="kl-summary-chip">
						<span>IP хаба</span>
						<CopyButton value={stripMask(hub.hubSubnet)} class="font-semibold" />
					</span>
					<span class="kl-summary-chip">
						<span>Протокол</span>
						<strong class="tabular">{ascActive ? 'AWG' : 'WG'} · :{hub.wgListenPort}</strong>
					</span>
				</div>
				<button type="button" class="kl-btn kl-btn-primary" onclick={openAddNode}>
					+ Добавить узел
				</button>
			</div>

			<article class="kl-card" class:kl-has-services={hub.nodes.some(n => n.services?.length)}>
				<div class="px-4 py-3 flex flex-col md:flex-row md:items-center justify-between gap-2.5 md:gap-4">
					<div class="space-y-1 min-w-0">
						<div class="flex items-center gap-2 min-w-0">
							<span class="kl-status-dot up shrink-0" title="Хаб активен"></span>
							<h2 class="text-[15px] font-semibold m-0 truncate min-w-0" title={hub.name}>{hub.name}</h2>
							<span class="kl-badge kl-badge-ok shrink-0">Активен</span>
						</div>
						<div class="pl-4 flex flex-col md:flex-row md:flex-wrap md:items-center gap-y-0.5 gap-x-2 text-[12px] text-faint">
							<span>
								Домашняя сеть:
								{#if (hub.localSubnets ?? []).length > 0}
									{#each hub.localSubnets ?? [] as hs, i (hs)}
										{#if i > 0}, {/if}
										<CopyButton value={hs} class="font-medium" />
									{/each}
								{:else}
									<span class="text-muted">не выбрана</span>
								{/if}
							</span>
							<span class="kl-hub-only-desktop" aria-hidden="true">·</span>
							<span>Общение узлов ({hub.allowSpokeToSpoke ? 'вкл' : 'выкл'})</span>
						</div>
					</div>

					<!-- Desktop actions -->
					<div class="kl-hub-only-desktop flex items-center gap-0.5 shrink-0">
						<button type="button" class="kl-icon-btn" title="Логи Хаба" aria-label="Логи Хаба" onclick={() => (logOpen = true)}>
							<Icon name="terminal" size={15} />
						</button>
						<button type="button" class="kl-icon-btn" title="Обновить статус" aria-label="Обновить статус Хаба" disabled={busy} onclick={() => void refreshSilent()}>
							<Icon name="refresh" size={15} />
						</button>
						<button type="button" class="kl-icon-btn" title="Изменить" aria-label="Настройки Хаба" onclick={openEditHub}>
							<Icon name="edit" size={15} />
						</button>
						<MoreMenu label="Ещё действия Хаба">
							{#snippet children(close)}
								<button
									type="button"
									class="kl-more-menu-item is-danger"
									disabled={busy}
									onclick={() => {
										close();
										void handleDeleteHub();
									}}
								>
									Удалить хаб
								</button>
							{/snippet}
						</MoreMenu>
					</div>

					<!-- Mobile actions -->
					<div class="kl-hub-only-mobile kl-mob-actions">
						<button type="button" class="kl-btn kl-btn-sm flex-1" onclick={() => (logOpen = true)}>
							<Icon name="terminal" size={14} />
							Лог
						</button>
						<button type="button" class="kl-btn kl-btn-sm flex-1" onclick={openEditHub}>
							<Icon name="edit" size={14} />
							Изменить
						</button>
						<button type="button" class="kl-btn kl-btn-sm kl-btn-icon-only" title="Обновить" aria-label="Обновить статус" disabled={busy} onclick={() => void refreshSilent()}>
							<Icon name="refresh" size={14} />
						</button>
						<MoreMenu label="Ещё действия Хаба" buttonClass="kl-btn kl-btn-sm kl-btn-icon-only">
							{#snippet children(close)}
								<button
									type="button"
									class="kl-more-menu-item is-danger"
									disabled={busy}
									onclick={() => {
										close();
										void handleDeleteHub();
									}}
								>
									Удалить хаб
								</button>
							{/snippet}
						</MoreMenu>
					</div>
				</div>

				{#if hub.pendingTransport}
					{@const pt = hub.pendingTransport}
					{@const readyNodes = hub.nodes.filter((n) => n.transportReady).length}
					<div class="px-4 py-3 border-t border-border bg-subpanel flex flex-wrap items-center justify-between gap-3">
						<div class="flex flex-col gap-0.5 text-[13px] min-w-0">
							<div class="font-semibold flex items-center gap-2 flex-wrap">
								<span>Подготовлен переход транспорта:</span>
								<span class="kl-proto-tag">{pt.ascEnabled ? 'AmneziaWG' : 'WireGuard'}</span>
								<span class="tabular">:{pt.listenPort}</span>
								<span class="kl-badge {readyNodes === hub.nodes.length ? 'kl-badge-ok' : 'kl-badge-warn'}">
									Готово узлов: {readyNodes} / {hub.nodes.length}
								</span>
							</div>
							<div class="text-[12px] text-muted">
								Онлайн-узлы получают новые параметры через check-in. После нажатия «Применить переход» они переподключатся автоматически.
							</div>
						</div>
						<div class="flex items-center gap-2 shrink-0">
							<button type="button" class="kl-btn kl-btn-sm" disabled={busy} onclick={() => void handleCancelPendingTransport()}>Отменить</button>
							<button type="button" class="kl-btn kl-btn-sm kl-btn-primary" disabled={busy} onclick={() => void handleApplyPendingTransport()}>Применить переход</button>
						</div>
					</div>
				{/if}

				<button type="button" class="kl-acc-bar" aria-expanded={nodesExpanded} onclick={() => expanded.toggle('nodes')}>
					<span class="inline-flex items-center gap-2 font-medium">
						<span class="inline-flex transition-transform duration-150" style="transform: rotate({nodesExpanded ? '0' : '-90'}deg);">
							<Icon name="chevron-down" size={13} />
						</span>
						<span>Узлы ({hub.nodes.length})</span>
						{#if onlineNodes > 0}
							<span class="text-ok">· {onlineNodes} в сети</span>
						{/if}
					</span>
					<span class="text-faint">{nodesExpanded ? 'Свернуть' : 'Развернуть'}</span>
				</button>

				{#if nodesExpanded}
					{#if hub.nodes.length === 0}
						<div class="px-4 py-4 text-center kl-hint border-t border-border">
							Узлов нет. Нажмите <strong>«+ Добавить узел»</strong>, чтобы создать ссылку подключения.
						</div>
					{:else}
						<div class="kl-col-head-bar kl-cols-hub-nodes">
							<div>Устройство</div>
							<div>Режим доступа</div>
							<div>Доступные сети</div>
							<div>Трафик</div>
							<div class="flex gap-1 text-center"><span class="flex-1">Keenloom</span><span class="flex-1">Keenetic</span><span class="w-24">Управление</span></div>
						</div>

						{#each hub.nodes as node (node.id)}
							{@const origConflict = virtualSource(node) || node.virtualSourceBridge || 'Лок. сеть'}
							{@const hasTraffic = (node.rxBytes ?? 0) > 0 || (node.txBytes ?? 0) > 0}
							{@const s2sActive = Boolean(hub.allowSpokeToSpoke && node.allowSpokeToSpoke && node.profile === 'bidirectional')}

							<div class="kl-entity-row kl-cols-hub-nodes">
								<!-- Устройство (+ mobile switch) -->
								<div class="flex items-start justify-between gap-2 min-w-0">
									<div class="space-y-0.5 min-w-0 flex-1">
										<div class="flex items-center gap-2 min-w-0">
											<span class="kl-status-dot shrink-0" class:up={node.online} title={node.online ? 'В сети' : 'Не в сети'}></span>
											<strong class="text-[14px] font-semibold truncate min-w-0" title={node.name}>{node.name}</strong>
											<span class="kl-hub-only-mobile shrink-0 whitespace-nowrap text-[12px] {node.online ? 'text-ok' : 'text-faint'}">
												{node.online ? 'В сети' : 'Не в сети'}
											</span>
											{#if hub.pendingTransport}
												<span class="kl-badge shrink-0 {node.transportReady ? 'kl-badge-ok' : 'kl-badge-warn'}">
													{node.transportReady ? '✓ Готов' : 'Sync'}
												</span>
											{/if}
										</div>
										<div class="pl-4 text-[12px] flex flex-wrap items-center gap-x-2 gap-y-0.5">
											<CopyButton value={node.tunnelIp} />
											<span class="kl-hub-only-mobile text-faint">·</span>
											<span class="kl-hub-only-mobile text-muted">{profileLabel(node.profile)}</span>
											{#if s2sActive}
												<span
													class="kl-hub-only-mobile inline-flex items-center text-accent shrink-0"
													title="Видит другие узлы хаба"
													aria-label="Видит другие узлы хаба"
												>
													<Icon name="network" size={13} />
												</span>
											{/if}
										</div>
									</div>
									<input
										type="checkbox"
										switch
										class="kl-hub-only-mobile shrink-0"
										checked={node.enabled}
										disabled={busy}
										aria-label="Переключить узел {node.name}"
										onchange={() => void handleToggleNodeEnabled(node)}
									/>
								</div>

								<!-- Режим доступа (desktop) -->
								<div class="kl-hub-only-desktop flex items-center gap-1.5 min-w-0">
									<span class="kl-badge">{profileLabel(node.profile)}</span>
									{#if s2sActive}
										<span
											class="inline-flex items-center text-accent shrink-0"
											title="Видит другие узлы хаба"
											aria-label="Видит другие узлы хаба"
										>
											<Icon name="network" size={14} />
										</span>
									{/if}
								</div>

								<!-- Доступные сети -->
								<div class="pl-4 md:pl-0">
									<SubnetList
										subnets={node.approvedSubnets ?? []}
										virtualSubnet={node.virtualSubnet ?? ''}
										conflictSource={origConflict}
									/>
								</div>

								<!-- Трафик -->
								<div class="text-[12px] tabular pl-4 md:pl-0">
									{#if hasTraffic}
										<span class="text-muted">↓ {formatBytes(node.rxBytes)} · ↑ {formatBytes(node.txBytes)}</span>
									{:else}
										<span class="text-faint">—</span>
									{/if}
								</div>

								<!-- Desktop actions -->
								<div class="kl-hub-only-desktop flex items-center gap-1 justify-end">
									{#if !serviceBlock(node)}
										<RemoteAdminLinks
											{node}
											ip={node.tunnelIp}
											keenloomPort={node.meta?.keenloomPort}
											ndmsPort={node.meta?.ndmsHttpPort}
											targetName={node.name}
										/>
									{/if}
									{#if !node.online}
									<button type="button" class="kl-icon-btn" title="Ссылка-приглашение" aria-label="Ссылка подключения {node.name}" onclick={() => void openNodeInvite(node)}>
										<Icon name="key" size={15} />
									</button>
									<button type="button" class="kl-icon-btn" title="Изменить" aria-label="Изменить {node.name}" onclick={() => openEditNode(node)}>
										<Icon name="edit" size={15} />
									</button>
									{/if}
									<MoreMenu label="Ещё действия для {node.name}">
										{#snippet children(close)}
											{#if node.online}
												<button type="button" class="kl-more-menu-item" onclick={() => { close(); void openNodeInvite(node); }}>Ссылка-приглашение</button>
												<button type="button" class="kl-more-menu-item" onclick={() => { close(); openEditNode(node); }}>Изменить</button>
											{/if}
											<button
												type="button"
												class="kl-more-menu-item is-danger"
												onclick={() => {
													close();
													void handleDeleteNode(node);
												}}
											>
												Удалить узел
											</button>
										{/snippet}
									</MoreMenu>
									<input
										type="checkbox"
										switch
										class="ml-1"
										checked={node.enabled}
										disabled={busy}
										title={node.enabled ? `Выключить ${node.name}` : `Включить ${node.name}`}
										aria-label="Переключить узел {node.name}"
										onchange={() => void handleToggleNodeEnabled(node)}
									/>
								</div>

								<!-- Mobile actions -->
								<div class="kl-hub-only-mobile kl-mob-actions flex-wrap">
									{#if !serviceBlock(node)}
										<RemoteAdminLinks
											{node}
											ip={node.tunnelIp}
											keenloomPort={node.meta?.keenloomPort}
											ndmsPort={node.meta?.ndmsHttpPort}
											targetName={node.name}
											stretch
										/>
										{:else if !node.online}
										<button type="button" class="kl-btn kl-btn-sm flex-1" onclick={() => void openNodeInvite(node)}>
											<Icon name="key" size={14} />
											Ссылка
										</button>
										<button type="button" class="kl-btn kl-btn-sm flex-1" onclick={() => openEditNode(node)}>
											<Icon name="edit" size={14} />
											Изменить
										</button>
									{/if}
									<MoreMenu label="Ещё действия для {node.name}" buttonClass="kl-btn kl-btn-sm kl-btn-icon-only">
										{#snippet children(close)}
											{#if node.online}
												<button type="button" class="kl-more-menu-item" onclick={() => { close(); void openNodeInvite(node); }}>Ссылка-приглашение</button>
												<button type="button" class="kl-more-menu-item" onclick={() => { close(); openEditNode(node); }}>Изменить</button>
											{/if}
											<button
												type="button"
												class="kl-more-menu-item is-danger"
												onclick={() => {
													close();
													void handleDeleteNode(node);
												}}
											>
												Удалить узел
											</button>
										{/snippet}
									</MoreMenu>
								</div>
							</div>

							{#if node.pendingSubnets && node.pendingSubnets.length > 0}
								<div class="px-4 py-2 flex flex-wrap items-center justify-between gap-2 text-sm border-t border-border bg-warn-soft text-warn">
									<span>Запрос на добавление подсетей: <span class="tabular">{node.pendingSubnets.join(', ')}</span></span>
									<div class="flex gap-2">
										<button type="button" class="kl-btn kl-btn-sm kl-btn-primary" onclick={() => void handleApproveSubnets(node, true)}>Одобрить</button>
										<button type="button" class="kl-btn kl-btn-sm" onclick={() => void handleApproveSubnets(node, false)}>Отклонить</button>
									</div>
								</div>
							{/if}
						{/each}
					{/if}
				{/if}
			</article>
		{/if}
			</div>
		{:else if status.role === 'spoke' && status.spoke}
			{@const sp = status.spoke}
			{@const spAscActive = isAscActive(sp.asc)}
			{@const remotePeers = sp.allowSpokeToSpoke ? (sp.remotePeers ?? []) : []}
			{@const availCount = 1 + remotePeers.length}
			{@const onlineAvailCount = (sp.online ? 1 : 0) + remotePeers.filter((p) => sp.online && p.online).length}
			{@const conflictBr = conflictLocalBridge(sp.hubSubnets ?? [])}
			{@const localCidrs = (status.localSubnets ?? []).map((ls) => ls.cidr)}
			{@const spokeEndpoint = sp.effectiveEndpoint || (sp.viaExitIface && sp.endpointOverride ? `${sp.endpointOverride}:${sp.port}` : `${sp.hubHost}:${sp.port}`)}
			{@const spokeTransport = `${sp.viaExitIface ? `Через ${sp.viaExitName || sp.viaExitIface}` : 'Напрямую'} · ${spAscActive ? 'AWG' : 'WG'}`}

			<div class="kl-toolbar-c kl-summary-strip">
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
					<span class="kl-summary-chip">
						<span>Адрес хаба</span>
						<CopyButton value={spokeEndpoint} sensitive class="font-semibold" />
					</span>
					<span class="kl-summary-chip">
						<span>Способ</span>
						<strong>{spokeTransport}</strong>
					</span>
				</div>
			</div>

			<article class="kl-card">
				<div class="px-4 py-3 flex flex-col md:flex-row md:items-center justify-between gap-2.5 md:gap-4">
					<div class="space-y-1 min-w-0">
						<div class="flex items-center justify-between gap-2 min-w-0">
							<div class="flex items-center gap-2 min-w-0 flex-1">
								<span class="kl-status-dot shrink-0" class:up={sp.enabled && sp.online} class:warn={sp.enabled && !sp.online}></span>
								<h2 class="text-[15px] font-semibold m-0 truncate min-w-0" title={sp.hubName}>{sp.hubName}</h2>
								{#if !sp.enabled}
									<span class="kl-badge kl-badge-warn shrink-0">Выключен</span>
								{:else if sp.online}
									<span class="kl-badge kl-badge-ok shrink-0">Подключено</span>
								{:else}
									<span class="kl-badge kl-badge-warn shrink-0">Ожидание</span>
								{/if}
							</div>
							<input
								type="checkbox"
								switch
								class="kl-hub-only-mobile shrink-0"
								checked={sp.enabled}
								disabled={busy}
								aria-label="Переключить подключение к Хабу"
								onchange={() => void handleToggleSpoke(!sp.enabled)}
							/>
						</div>

						<div class="pl-4 flex flex-col md:flex-row md:flex-wrap md:items-center gap-y-0.5 gap-x-2 text-[12px] text-faint">
							<span>
								Отдаём сети:
								{#if (sp.localSubnets ?? []).length > 0}
									{#each sp.localSubnets ?? [] as ls, i (ls)}
										{@const isConf = Boolean(conflictBr && sp.virtualSubnet && localBridgeName(ls) === conflictBr)}
										{#if i > 0}, {/if}
										<CopyButton
											value={ls}
											title={isConf ? `В хабе доступна как ${sp.virtualSubnet}` : undefined}
											class="font-medium"
										/>
									{/each}
								{:else}
									<span class="text-muted">не открыты</span>
								{/if}
							</span>
							<span class="kl-hub-only-desktop" aria-hidden="true">·</span>
							<span>Удалённое управление ({sp.allowRemoteAdmin ? 'вкл' : 'выкл'})</span>
						</div>
					</div>

					<!-- Desktop actions -->
					<div class="kl-hub-only-desktop flex items-center gap-0.5 shrink-0">
						<button type="button" class="kl-icon-btn" title="Живой лог" aria-label="Живой лог" onclick={() => (logOpen = true)}>
							<Icon name="terminal" size={15} />
						</button>
						<button type="button" class="kl-icon-btn" title="Синхронизировать с Хабом" aria-label="Синхронизировать с Хабом" disabled={busy || !sp.enabled} onclick={() => void handleSpokeCheckin()}>
							<Icon name="refresh" size={15} />
						</button>
						<button type="button" class="kl-icon-btn" title="Изменить" aria-label="Настройки подключения" onclick={openEditSpoke}>
							<Icon name="edit" size={15} />
						</button>
						<MoreMenu label="Ещё действия подключения">
							{#snippet children(close)}
								<button
									type="button"
									class="kl-more-menu-item is-danger"
									disabled={busy}
									onclick={() => {
										close();
										void handleDisconnectSpoke();
									}}
								>
									Удалить подключение
								</button>
							{/snippet}
						</MoreMenu>
						<input
							type="checkbox"
							switch
							class="ml-1.5"
							checked={sp.enabled}
							disabled={busy}
							title={sp.enabled ? 'Приостановить туннель (без удаления настроек)' : 'Включить туннель'}
							aria-label="Переключить подключение к Хабу"
							onchange={() => void handleToggleSpoke(!sp.enabled)}
						/>
					</div>

					<!-- Mobile actions -->
					<div class="kl-hub-only-mobile kl-mob-actions">
						<button type="button" class="kl-btn kl-btn-sm flex-1" onclick={() => (logOpen = true)}>
							<Icon name="terminal" size={14} />
							Лог
						</button>
						<button type="button" class="kl-btn kl-btn-sm flex-1" onclick={openEditSpoke}>
							<Icon name="edit" size={14} />
							Изменить
						</button>
						<button type="button" class="kl-btn kl-btn-sm kl-btn-icon-only" title="Синхронизировать" aria-label="Синхронизировать" disabled={busy || !sp.enabled} onclick={() => void handleSpokeCheckin()}>
							<Icon name="refresh" size={14} />
						</button>
						<MoreMenu label="Ещё действия подключения" buttonClass="kl-btn kl-btn-sm kl-btn-icon-only">
							{#snippet children(close)}
								<button
									type="button"
									class="kl-more-menu-item is-danger"
									disabled={busy}
									onclick={() => {
										close();
										void handleDisconnectSpoke();
									}}
								>
									Удалить подключение
								</button>
							{/snippet}
						</MoreMenu>
					</div>
				</div>

				{#if sp.pendingTransport}
					<div class="px-4 py-2 text-[13px] border-t border-border bg-subpanel flex items-center gap-2 flex-wrap">
						<span class="kl-badge kl-badge-ok">✓ Готов к переходу</span>
						<span>
							Хаб готовит переход на <strong>{sp.pendingTransport.ascEnabled ? 'AmneziaWG' : 'WireGuard'}</strong>
							(<span class="tabular">:{sp.pendingTransport.listenPort}</span>) — узел переключится автоматически после применения на Хабе.
						</span>
					</div>
				{/if}

				{#if sp.enabled && sp.lastError}
					<div class="px-4 py-2 text-[13px] border-t border-border bg-err-soft text-err">
						Ошибка синхронизации: {sp.lastError}
					</div>
				{/if}

				<div class="kl-acc-wrap">
					<button
						type="button"
						class="kl-acc-bar"
						aria-expanded={peersExpanded}
						onclick={() => expanded.toggle('peers')}
					>
						<span class="inline-flex items-center gap-2 font-medium flex-wrap">
							<span class="inline-flex transition-transform duration-150" style="transform: rotate({peersExpanded ? '0' : '-90'}deg);">
								<Icon name="chevron-down" size={13} />
							</span>
							<span>Доступные устройства ({availCount})</span>
							{#if onlineAvailCount > 0}
								<span class="text-ok">· {onlineAvailCount} в сети</span>
							{/if}
						</span>
						<span class="text-faint">{peersExpanded ? 'Свернуть' : 'Развернуть'}</span>
					</button>
					<div class="pr-4 flex items-center">
						<InfoTip text="Список формируется на стороне Хаба. Доступ к другим узлам появляется, если администратор Хаба включил общение узлов." />
					</div>
				</div>

				{#if peersExpanded}
					<div class="kl-col-head-bar kl-cols-node-peers">
						<div>Устройство</div>
						<div>Роль</div>
						<div>Доступные сети</div>
						<div class="text-right">Управление</div>
					</div>

					<!-- Строка 1: сам Хаб -->
					{@const hubOnline = sp.enabled && sp.online}
					<div class="kl-entity-row kl-cols-node-peers">
						<div class="space-y-0.5 min-w-0">
							<div class="flex items-center gap-2 min-w-0">
								<span class="kl-status-dot shrink-0" class:up={hubOnline}></span>
								<strong class="text-[14px] font-semibold truncate min-w-0" title={sp.hubName}>{sp.hubName}</strong>
								<span class="kl-hub-only-mobile shrink-0 whitespace-nowrap text-[12px] {hubOnline ? 'text-ok' : 'text-faint'}">
									{hubOnline ? 'В сети' : 'Не в сети'}
								</span>
							</div>
							<div class="pl-4 text-[12px] flex flex-wrap items-center gap-x-2 gap-y-0.5">
								<CopyButton value={sp.hubTunIp} />
								<span class="kl-hub-only-mobile text-faint">·</span>
								<span class="kl-hub-only-mobile text-muted">Главный хаб</span>
							</div>
						</div>

						<div class="kl-hub-only-desktop"><span class="kl-badge">Главный хаб</span></div>

						<div class="pl-4 md:pl-0">
							{#if sp.profile === 'bidirectional'}
								<SubnetList
									subnets={sp.hubSubnets ?? []}
									virtualSubnet={sp.hubVirtualSubnet ?? ''}
									conflictCidrs={localCidrs}
								/>
							{:else}
								<span class="text-[12px] text-faint">—</span>
							{/if}
						</div>

						<div class="kl-hub-only-desktop flex items-center gap-1.5 justify-end">
							{#if hubOnline && sp.profile === 'bidirectional'}
								<RemoteAdminLinks
									ip={sp.hubTunIp}
									keenloomPort={sp.hubKeenloomPort}
									ndmsPort={sp.hubNdmsHttpPort}
									targetName="Хабе"
								/>
							{:else}
								<span class="text-[12px] text-faint">—</span>
							{/if}
						</div>

						{#if hubOnline && sp.profile === 'bidirectional'}
							<div class="kl-hub-only-mobile kl-mob-actions">
								<RemoteAdminLinks
									ip={sp.hubTunIp}
									keenloomPort={sp.hubKeenloomPort}
									ndmsPort={sp.hubNdmsHttpPort}
									targetName="Хабе"
									stretch
								/>
							</div>
						{/if}
					</div>

					<!-- Строки 2..N: соседние узлы Spoke-to-Spoke -->
					{#each remotePeers as rp (rp.id)}
						{@const rpOnline = sp.enabled && sp.online && rp.online}
						{@const rpOrigConflict = localCidrs[0] || rp.virtualSourceBridge || 'Лок. сеть'}

						<div class="kl-entity-row kl-cols-node-peers">
							<div class="space-y-0.5 min-w-0">
								<div class="flex items-center gap-2 min-w-0">
									<span class="kl-status-dot shrink-0" class:up={rpOnline}></span>
									<strong class="text-[14px] font-semibold truncate min-w-0" title={rp.name}>{rp.name}</strong>
									<span class="kl-hub-only-mobile shrink-0 whitespace-nowrap text-[12px] {rpOnline ? 'text-ok' : 'text-faint'}">
										{rpOnline ? 'В сети' : 'Не в сети'}
									</span>
								</div>
								<div class="pl-4 text-[12px] flex flex-wrap items-center gap-x-2 gap-y-0.5">
									<CopyButton value={rp.tunnelIp} />
									<span class="kl-hub-only-mobile text-faint">·</span>
									<span class="kl-hub-only-mobile text-muted">Узел</span>
								</div>
							</div>

							<div class="kl-hub-only-desktop"><span class="kl-badge">Узел</span></div>

							<div class="pl-4 md:pl-0">
								<SubnetList
									subnets={rp.subnets ?? []}
									virtualSubnet={rp.virtualSubnet ?? ''}
									conflictSource={rpOrigConflict}
								/>
							</div>

							<div class="kl-hub-only-desktop flex items-center gap-1.5 justify-end">
								{#if rpOnline && rp.remoteAdmin}
									<RemoteAdminLinks
										ip={rp.tunnelIp}
										keenloomPort={rp.keenloomPort}
										ndmsPort={rp.ndmsHttpPort}
										targetName={rp.name}
									/>
								{:else}
									<span class="text-[12px] text-faint">—</span>
								{/if}
							</div>

							{#if rpOnline && rp.remoteAdmin}
								<div class="kl-hub-only-mobile kl-mob-actions">
									<RemoteAdminLinks
										ip={rp.tunnelIp}
										keenloomPort={rp.keenloomPort}
										ndmsPort={rp.ndmsHttpPort}
										targetName={rp.name}
										stretch
									/>
								</div>
							{/if}
						</div>
					{/each}
				{/if}
			</article>
		{/if}
	</div>
</ComponentGuard>

<HubFormModal bind:open={hubModalOpen} mode={hubModalMode} {status} {suggest} />
<SpokeFormModal bind:open={spokeModalOpen} mode={spokeModalMode} {status} />
<HubNodeModal
	bind:open={nodeModalOpen}
	node={editingNode}
	{serviceIndex}
	allowSpokeToSpoke={Boolean(status?.hub?.allowSpokeToSpoke)}
	onCreated={handleNodeCreated}
	onSaved={refreshSilent}
/>
<InviteModal bind:open={inviteOpen} title={inviteTitle} invite={inviteText} />
<LiveLogModal
	bind:open={logOpen}
	title="Живой лог: {status?.hub?.name || status?.spoke?.hubName || 'Хаб'}"
	statusText={status?.role === 'hub' ? 'Активен' : status?.spoke?.online ? 'В сети' : ''}
	statusVariant={status?.role === 'hub' || status?.spoke?.online ? 'ok' : status?.spoke?.lastError ? 'err' : 'neutral'}
	pollIntervalMs={2000}
	fetchLogs={async () => (await api.hubLogs(250)).lines ?? []}
/>
