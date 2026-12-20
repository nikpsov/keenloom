<script lang="ts">
	import { onMount } from 'svelte';
	import {
		api,
		type RoutingConnection,
		type RoutingDiagnoseResult,
		type RoutingGroup,
		type RoutingRule,
		type RoutingSubscription
	} from '$lib/api';
	import { app } from '$lib/app.svelte';
	import { routingStore } from '$lib/routing.svelte';
	import { ui } from '$lib/ui.svelte';
	import ComponentGuard from '$lib/components/ComponentGuard.svelte';
	import PageHeader from '$lib/components/layout/PageHeader.svelte';
	import FormField from '$lib/components/patterns/FormField.svelte';
	import Modal from '$lib/components/ui/Modal.svelte';
	import ListState from '$lib/components/patterns/ListState.svelte';
	import Icon from '$lib/components/ui/Icon.svelte';
	import LiveLogModal from '$lib/components/ui/LiveLogModal.svelte';
	import MoreMenu from '$lib/components/ui/MoreMenu.svelte';
	import StatusBadge from '$lib/components/ui/StatusBadge.svelte';
	import ConnectionFormModal from '$lib/features/routing/ConnectionFormModal.svelte';
	import GroupFormModal from '$lib/features/routing/GroupFormModal.svelte';
	import LiveConnectionsModal from '$lib/features/routing/LiveConnectionsModal.svelte';
	import RequestLogModal from '$lib/features/routing/RequestLogModal.svelte';
	import RuleFormModal from '$lib/features/routing/RuleFormModal.svelte';
	import SubscriptionFormModal from '$lib/features/routing/SubscriptionFormModal.svelte';
	import {
		DNS_MODE_HINT,
		deviceLabel,
		formatSubQuota,
		matchLabel,
		ruleAppliesToDevice,
		scopeLabel,
		targetLabel
	} from '$lib/features/routing/helpers';
	import { createVisibleRefresh } from '$lib/utils/async';
	import { getErrorMessage } from '$lib/utils/errors';

	type RoutingTab = 'rules' | 'connections' | 'settings';

	let activeTab = $state<RoutingTab>('rules');
	let tabButtons = $state<(HTMLButtonElement | null)[]>([]);
	let busy = $state(false);
	let refreshingLists = $state(false);
	let refreshingSubId = $state<string | null>(null);
	let filterDeviceMac = $state('');

	let ruleModalOpen = $state(false);
	let editingRule = $state<RoutingRule | null>(null);

	let connModalOpen = $state(false);
	let editingConn = $state<RoutingConnection | null>(null);

	let subModalOpen = $state(false);
	let editingSub = $state<RoutingSubscription | null>(null);

	let grpModalOpen = $state(false);
	let editingGrp = $state<RoutingGroup | null>(null);

	let refreshingGeo = $state(false);
	let uploadingGeo = $state(false);

	let requestsOpen = $state(false);
	let logOpen = $state(false);
	let liveConnsOpen = $state(false);

	// Диагностика «Проверить сайт»
	let diagHost = $state('');
	let diagDeviceMac = $state('');
	let diagCheckExit = $state(false);
	let diagBusy = $state(false);
	let diagResult = $state<RoutingDiagnoseResult | null>(null);
	let diagErr = $state('');

	// Локальные поля вкладки «Настройки»
	let dnsMode = $state<'router' | 'custom'>('router');
	let customDns = $state('');
	let geoSiteUrl = $state('');
	let geoIpUrl = $state('');
	let corePref = $state<'auto' | 'sing-box' | 'sing-box-lite'>('auto');
	let activeSegments = $state<string[]>(['Bridge0']);
	let includeServerTunnels = $state(false);
	let dropAaaa = $state(true);
	let blockIpv6Leaks = $state(false);
	let excludeNtp = $state(true);
	let fullSni = $state(false);
	let memoryLimitMib = $state(0);
	let settingsSynced = $state(false);

	let dirty = $state(false);
	let autoRefreshHours = $state(24);
	let updateViaConnectionId = $state('');
	let diagnoseOpen = $state(false);
	function openDiagnosis() {
		diagResult = null;
		diagErr = '';
		diagDeviceMac = filterDeviceMac;
		diagnoseOpen = true;
	}
	const data = $derived(routingStore.data);
	const status = $derived(data?.status ?? null);
	const config = $derived(data?.config ?? null);
	const presets = $derived(data?.presets ?? []);
	const devices = $derived(data?.snapshot.devices ?? []);
	const policies = $derived(data?.snapshot.policies ?? []);
	const segments = $derived(data?.snapshot.segments ?? []);
	const interfaces = $derived(data?.snapshot.interfaces ?? []);
	const initialLoading = $derived(!routingStore.loaded);

	const tabs = $derived<{ id: RoutingTab; label: string; count: number | null }[]>([
		{ id: 'rules', label: 'Правила', count: config ? config.rules.length : null },
		{
			id: 'connections',
			label: 'Подключения',
			count: config ? config.subscriptions.length + config.connections.length + config.groups.length : null
		},
		{ id: 'settings', label: 'Настройки', count: null }
	]);

	const filteredRules = $derived.by(() => {
		const list = config?.rules ?? [];
		if (!filterDeviceMac) return list;
		const dev = devices.find((d) => d.mac === filterDeviceMac);
		if (!dev) return list;
		return list.filter((r) => ruleAppliesToDevice(r, dev));
	});

	$effect(() => {
		if (config && !settingsSynced) {
			syncSettingsFromConfig(config);
		}
	});

	function syncSettingsFromConfig(cfg: NonNullable<typeof config>) {

		if (dirty) return;
		autoRefreshHours = cfg.settings.autoRefreshHours ?? 24;
		updateViaConnectionId = cfg.settings.updateViaConnectionId ?? '';
		dnsMode = cfg.settings.dnsMode === 'custom' ? 'custom' : 'router';
		customDns = cfg.settings.customDns ?? '';
		geoSiteUrl = cfg.settings.geoSiteUrl ?? '';
		geoIpUrl = cfg.settings.geoIpUrl ?? '';
		corePref = cfg.corePreference ?? 'auto';
		activeSegments = [...(cfg.settings.segments ?? ['Bridge0'])];
		includeServerTunnels = Boolean(cfg.settings.includeServerTunnels);
		dropAaaa = cfg.settings.dropAaaa !== false;
		blockIpv6Leaks = Boolean(cfg.settings.blockIpv6Leaks);
		excludeNtp = cfg.settings.excludeNtp !== false;
		fullSni = Boolean(cfg.settings.fullSni);
		memoryLimitMib = cfg.settings.memoryLimitMib ?? 0;
		settingsSynced = true;
	}

	async function refreshAll() {
		try {
			await routingStore.refresh();
			if (routingStore.data?.config) {
				syncSettingsFromConfig(routingStore.data.config);
			}
		} catch (err) {
			app.notifyError(getErrorMessage(err));
		}
	}

	onMount(() => {
		void routingStore
			.ensureLoaded()
			.then(() => {
				if (routingStore.data?.config) syncSettingsFromConfig(routingStore.data.config);
			})
			.catch((err) => app.notifyError(getErrorMessage(err)));

		const events = createVisibleRefresh(refreshAll);
		const off = app.onSSE('routing.state', events.schedule);
		return () => {
			off();
			events.cancel();
		};
	});

	function selectTab(id: RoutingTab, shouldFocus = false) {
		activeTab = id;
		const idx = tabs.findIndex((t) => t.id === id);
		if (shouldFocus) tabButtons[idx]?.focus();
	}

	function onTabKeydown(e: KeyboardEvent, idx: number) {
		let next: number | null = null;
		if (e.key === 'ArrowRight') next = (idx + 1) % tabs.length;
		else if (e.key === 'ArrowLeft') next = (idx - 1 + tabs.length) % tabs.length;
		else if (e.key === 'Home') next = 0;
		else if (e.key === 'End') next = tabs.length - 1;
		if (next !== null) {
			e.preventDefault();
			selectTab(tabs[next].id, true);
		}
	}

	async function runBusy(fn: () => Promise<void>) {
		if (busy) return;
		busy = true;
		try {
			await fn();
		} catch (err) {
			app.notifyError(getErrorMessage(err));
		} finally {
			busy = false;
		}
	}

	async function handleToggleEnabled(next: boolean) {
		await runBusy(async () => {
			const res = await api.routingToggle(next);
			routingStore.patchState(res);
			app.notifySuccess(next ? 'Маршрутизация включена' : 'Маршрутизация выключена');
		});
	}

	async function handleToggleRule(r: RoutingRule) {
		await runBusy(async () => {
			const { id, ...rest } = r;
			const res = await api.routingUpdateRule(id, { ...rest, enabled: !r.enabled });
			routingStore.patchState(res);
		});
	}

	async function handleMoveRule(idx: number, delta: -1 | 1) {
		if (!config) return;
		const nextIdx = idx + delta;
		if (nextIdx < 0 || nextIdx >= config.rules.length) return;
		const ids = config.rules.map((r) => r.id);
		[ids[idx], ids[nextIdx]] = [ids[nextIdx], ids[idx]];
		await runBusy(async () => {
			const res = await api.routingReorderRules(ids);
			routingStore.patchState(res);
			app.notifySuccess('Приоритет правил обновлён');
		});
	}

	async function handleDeleteRule(r: RoutingRule) {
		const ok = await ui.confirm({
			title: `Удалить правило «${r.name}»?`,
			message: 'Трафик этого правила вернётся к правилам ниже по списку или пойдёт напрямую.',
			confirmLabel: 'Удалить',
			danger: true
		});
		if (!ok) return;
		await runBusy(async () => {
			const res = await api.routingDeleteRule(r.id);
			routingStore.patchState(res);
			app.notifySuccess('Правило удалено');
		});
	}

	async function handleDeleteConnection(c: RoutingConnection) {
		let deps: string[] = [];
		try {
			const res = await api.routingCheckConnectionDeps(c.id);
			deps = res.dependencies ?? [];
		} catch {
			// игнорируем ошибку предпросмотра
		}
		if (deps.length > 0) {
			app.notifyError(`Сначала отвяжите подключение «${c.name}» от: ${deps.join(', ')}`);
			return;
		}
		const ok = await ui.confirm({
			title: `Удалить подключение «${c.name}»?`,
			message: 'Подключение будет безвозвратно удалено из конфигурации маршрутизации.',
			confirmLabel: 'Удалить',
			danger: true
		});
		if (!ok) return;
		await runBusy(async () => {
			const res = await api.routingDeleteConnection(c.id);
			routingStore.patchState(res);
			app.notifySuccess('Подключение удалено');
		});
	}

	async function handleDeleteSubscription(s: RoutingSubscription) {
		let deps: string[] = [];
		try {
			const res = await api.routingCheckSubscriptionDeps(s.id);
			deps = res.dependencies ?? [];
		} catch {
			// игнорируем ошибку предпросмотра
		}
		if (deps.length > 0) {
			app.notifyError(`Сначала отвяжите подписку «${s.name}» от: ${deps.join(', ')}`);
			return;
		}
		const ok = await ui.confirm({
			title: `Удалить подписку «${s.name}»?`,
			message: 'Список серверов подписки будет удалён из конфигурации маршрутизации.',
			confirmLabel: 'Удалить',
			danger: true
		});
		if (!ok) return;
		await runBusy(async () => {
			const res = await api.routingDeleteSubscription(s.id);
			routingStore.patchState(res);
			app.notifySuccess('Подписка удалена');
		});
	}

	async function handleDeleteGroup(g: RoutingGroup) {
		let deps: string[] = [];
		try {
			const res = await api.routingCheckGroupDeps(g.id);
			deps = res.dependencies ?? [];
		} catch {
			// игнорируем ошибку предпросмотра
		}
		if (deps.length > 0) {
			app.notifyError(`Сначала отвяжите группу «${g.name}» от: ${deps.join(', ')}`);
			return;
		}
		const ok = await ui.confirm({
			title: `Удалить группу «${g.name}»?`,
			message: 'Группа резервирования / цепочка будет удалена.',
			confirmLabel: 'Удалить',
			danger: true
		});
		if (!ok) return;
		await runBusy(async () => {
			const res = await api.routingDeleteGroup(g.id);
			routingStore.patchState(res);
			app.notifySuccess('Группа удалена');
		});
	}

	async function handleRefreshGeo(kind: 'geosite' | 'geoip' | 'both' = 'both') {
		if (refreshingGeo) return;
		refreshingGeo = true;
		try {
			const res = await api.routingRefreshGeo(kind);
			routingStore.patchState({ status: res.status });
			if (res.errors && res.errors.length > 0) {
				app.notifyError(`Частичное обновление Geo: ${res.errors.join('; ')}`);
			} else {
				const gs = res.geosite?.length ?? 0;
				const gi = res.geoip?.length ?? 0;
				app.notifySuccess(`Базы Geo обновлены (тегов geosite: ${gs}, geoip: ${gi})`);
			}
		} catch (err) {
			app.notifyError(getErrorMessage(err, 'Не удалось обновить базы Geo'));
		} finally {
			refreshingGeo = false;
		}
	}

	async function handleDiagnose() {
		if (!diagHost.trim() || diagBusy) return;
		diagBusy = true;
		diagErr = '';
		try {
			diagResult = await api.routingDiagnose({
				host: diagHost.trim(),
				deviceMac: diagDeviceMac || undefined,
				checkExit: diagCheckExit
			});
		} catch (err) {
			diagResult = null;
			diagErr = getErrorMessage(err, 'Не удалось выполнить проверку');
		} finally {
			diagBusy = false;
		}
	}

	async function handleUploadGeo(kind: 'geosite' | 'geoip', file: File | undefined) {
		if (!file || uploadingGeo) return;
		uploadingGeo = true;
		try {
			const res = await api.routingUploadGeo(kind, file);
			routingStore.patchState({ status: res.status });
			app.notifySuccess(`База ${kind}.dat загружена: тегов ${res.tagCount}, нарезано ${res.sliced}`);
		} catch (err) {
			app.notifyError(getErrorMessage(err, `Не удалось обработать ${kind}.dat`));
		} finally {
			uploadingGeo = false;
		}
	}

	async function handleRefreshSub(s: RoutingSubscription) {
		if (refreshingSubId) return;
		refreshingSubId = s.id;
		try {
			const res = await api.routingRefreshSubscription(s.id);
			routingStore.patchState(res);
			app.notifySuccess(`Подписка «${s.name}» обновлена (серверов: ${res.subscription.servers.length})`);
		} catch (err) {
			app.notifyError(getErrorMessage(err, 'Не удалось обновить подписку'));
		} finally {
			refreshingSubId = null;
		}
	}

	async function handleSelectSubServer(subId: string, serverId: string) {
		await runBusy(async () => {
			const res = await api.routingSelectSubServer(subId, serverId);
			routingStore.patchState(res);
			app.notifySuccess(config?.enabled ? 'Активный сервер переключён' : 'Выбор сервера сохранён');
		});
	}

	async function handleRefreshLists() {
		if (refreshingLists) return;
		refreshingLists = true;
		try {
			const res = await api.routingRefreshLists();
			routingStore.patchState({ status: res.status });
			if (res.errors && res.errors.length > 0) {
				app.notifyError(`Обновлено списков: ${res.updated}. Ошибки: ${res.errors.join('; ')}`);
			} else {
				app.notifySuccess(`Списки сервисов обновлены (${res.updated})`);
			}
		} catch (err) {
			app.notifyError(getErrorMessage(err, 'Не удалось обновить списки'));
		} finally {
			refreshingLists = false;
		}
	}

	async function handleSaveSettings(e: SubmitEvent) {
		e.preventDefault();
		if (!config) return;

		if (!activeSegments.length) {
			app.notifyError('Выберите хотя бы одну домашнюю сеть.');
			return;
		}
		await runBusy(async () => {
			const res = await api.routingUpdateSettings({
				corePreference: corePref,
				settings: {
					...config.settings,
					autoRefreshHours,
					updateViaConnectionId,
					dnsMode,
					customDns: dnsMode === 'custom' ? customDns.trim() : '',
					geoSiteUrl: geoSiteUrl.trim(),
					geoIpUrl: geoIpUrl.trim(),
					segments: activeSegments.length > 0 ? activeSegments : ['Bridge0'],
					includeServerTunnels,
					dropAaaa,
					blockIpv6Leaks,
					excludeNtp,
					fullSni,
					memoryLimitMib: Number(memoryLimitMib) || 0
				}
			});
			dirty = false;
			routingStore.patchState(res);
			app.notifySuccess('Настройки маршрутизации применены');
		});
	}

	function toggleSegment(id: string) {
		if (activeSegments.includes(id)) {
			if (activeSegments.length === 1) return;
			activeSegments = activeSegments.filter((x) => x !== id);
		} else {
			activeSegments = [...activeSegments, id];
		}
	}
</script>

<ComponentGuard id="routing" name="Маршрутизация">

	<div class="flex items-start justify-between gap-2 flex-wrap mb-2">
		<PageHeader title="Маршрутизация" />
		<div class="flex items-center gap-3 ml-auto">
			{#if config}
				<label class="flex items-center gap-2 text-[13px] font-medium cursor-pointer">
					<input
						type="checkbox" aria-label="Включить маршрутизацию"
						switch
						checked={config.enabled}
						disabled={busy}
						onchange={(e) => handleToggleEnabled(e.currentTarget.checked)}
					/>
					<span>{status?.state === 'error' ? 'Ошибка запуска' : config.enabled ? 'Включена' : 'Выключена'}</span>
				</label>
			{/if}

			<MoreMenu label="Действия маршрутизации">
				{#snippet children(close)}
					<button type="button" class="kl-more-menu-item" onclick={() => { close(); openDiagnosis(); }}>Проверить сайт</button>
					<button type="button" class="kl-more-menu-item" onclick={() => { close(); liveConnsOpen = true; }}>Активные соединения</button>
					<button type="button" class="kl-more-menu-item" disabled={status?.state !== 'running'} onclick={() => { close(); requestsOpen = true; }}>Журнал запросов</button>
					<button type="button" class="kl-more-menu-item" onclick={() => { close(); logOpen = true; }}>Журнал ядра</button>
					<button type="button" class="kl-more-menu-item" disabled={refreshingLists} onclick={() => { close(); void handleRefreshLists(); }}>Обновить списки</button>
				{/snippet}
			</MoreMenu>
		</div>
	</div>
	{#if status?.state === 'running' && status.captureMode === 'redirect'}
		<div class="kl-alert kl-alert-warn mb-4" role="status">Работает только TCP. Для полного VPN соединения UDP блокируются. Вызовы и игры могут не работать.</div>
	{/if}
	{#each status?.warnings ?? [] as warning}
		<div class="kl-alert kl-alert-warn mb-2" role="status">{warning}</div>
	{/each}
	{#if status?.state === 'no_core'}
		<div class="kl-alert kl-alert-warn mb-4 flex items-center justify-between gap-3 flex-wrap" role="status">
			<span>
				Для запуска маршрутизации установите ядро <strong>{status.recommendedCore}</strong>
				{status.routerMemMb ? ` (рекомендовано для ${status.routerMemMb} МБ RAM)` : ''}.
			</span>
			<a href="/settings?tab=components" class="kl-btn kl-btn-sm kl-btn-primary">Открыть Компоненты</a>
		</div>
	{/if}

	{#if status?.conflicts && status.conflicts.length > 0}
		<div class="kl-alert kl-alert-warn mb-4" role="alert">
			Обнаружена другая система маршрутизации на роутере: <strong>{status.conflicts.join(', ')}</strong>.
			Отключите её, чтобы избежать конфликтов перехвата DNS и трафика.
		</div>
	{/if}

	{#if status?.lastError && status.state === 'error'}
		<div class="kl-alert kl-alert-err mb-4" role="alert">{status.lastError}</div>
	{/if}

	<div class="kl-tablist" role="tablist" aria-label="Разделы маршрутизации">
		{#each tabs as t, i (t.id)}
			{@const selected = activeTab === t.id}
			<button
				bind:this={tabButtons[i]}
				type="button"
				role="tab"
				id="route-tab-{t.id}"
				aria-controls="route-panel-{t.id}"
				class="kl-tab"
				aria-selected={selected}
				tabindex={selected ? 0 : -1}
				onclick={() => selectTab(t.id)}
				onkeydown={(e) => onTabKeydown(e, i)}
			>
				<span>{t.label}</span>
				{#if t.count !== null}
					<span class="kl-tab-count tabular">{t.count}</span>
				{/if}
			</button>
		{/each}
	</div>

	{#if initialLoading}
		<ListState loading={true}>Загрузка…</ListState>
	{:else if config}
		{#if activeTab === 'rules'}
			<div id="route-panel-rules" role="tabpanel" aria-labelledby="route-tab-rules" class="flex flex-col gap-4">
				<div class="kl-toolbar-c">
					<div class="flex items-center gap-2 flex-wrap">
						<select
							class="kl-select text-[13px] max-w-xs"
							aria-label="Фильтр правил по устройству"
							bind:value={filterDeviceMac}
						>
							<option value="">Все устройства</option>
							{#each devices as dev (dev.mac)}
								<option value={dev.mac}>{deviceLabel(dev, devices)}</option>
							{/each}
						</select>
						<span class="text-[12px] text-muted">Первым сработает верхнее подходящее правило.</span>
					</div>
					<div class="flex items-center gap-2">
						<button
							type="button"
							class="kl-btn kl-btn-primary kl-btn-sm"
							onclick={() => {
								editingRule = null;
								ruleModalOpen = true;
							}}
						>
							<Icon name="plus" size={14} />
							<span>Добавить правило</span>
						</button>
					</div>
				</div>

				{#if filteredRules.length === 0}
					<ListState loading={false}>
						{#if filterDeviceMac}
							Для выбранного устройства нет правил.
						{:else}
							Правил пока нет. Сначала добавьте VPN-подписку или подключение на вкладке «Подключения», затем нажмите «Добавить правило».
						{/if}
					</ListState>
				{:else}
					<div class="kl-card divide-y divide-border">
						{#each filteredRules as r, idx (r.id)}
							{@const globalIdx = config.rules.findIndex((x) => x.id === r.id)}
							<div class="kl-entity-row p-3 flex items-center justify-between gap-3 flex-wrap">
								<div class="flex items-start gap-3 min-w-0 flex-1">
									<span class="text-[12px] font-medium text-muted tabular pt-1 w-6 shrink-0">
										#{globalIdx + 1}
									</span>
									<div class="min-w-0 flex-1">
										<div class="flex items-center gap-2 flex-wrap">
											<span class="font-medium text-[14px]">{r.name}</span>
											{#if !r.enabled}
												<StatusBadge text="Выключено" variant="neutral" />
											{:else if r.target === 'direct'}
												<StatusBadge text="Напрямую" variant="teal" />
											{:else if r.target === 'block'}
												<StatusBadge text="Блок" variant="err" />
											{:else}
												<StatusBadge text={targetLabel(r.target, config, interfaces)} variant="blue" />
											{/if}

											{#if r.match.kind === 'all'}<StatusBadge text="Весь трафик" variant="warn" />{/if}
										</div>
										<div class="text-[13px] text-muted mt-1 flex flex-wrap gap-x-3 gap-y-0.5">

											<span>{scopeLabel(r, devices, policies, segments)}</span>
											{#if r.match.kind !== 'all'}<span>{matchLabel(r, presets)}</span>{/if}
										</div>
									</div>
								</div>

								<div class="flex items-center gap-2 shrink-0">
									{#if !filterDeviceMac && config.rules.length > 1}
										<button
											type="button"
											class="kl-icon-btn"
											title="Выше по приоритету"
											aria-label={`Поднять правило ${r.name} выше`}
											disabled={busy || idx === 0}
											onclick={() => handleMoveRule(globalIdx, -1)}
										>
											↑
										</button>
										<button
											type="button"
											class="kl-icon-btn"
											title="Ниже по приоритету"
											aria-label={`Опустить правило ${r.name} ниже`}
											disabled={busy || idx === filteredRules.length - 1}
											onclick={() => handleMoveRule(globalIdx, 1)}
										>
											↓
										</button>
									{/if}
									<input
										type="checkbox"
										switch
										aria-label={`Включить правило ${r.name}`}
										checked={r.enabled}
										disabled={busy}
										onchange={() => handleToggleRule(r)}
									/>
									<MoreMenu label={`Ещё действия для правила ${r.name}`}>
										{#snippet children(close)}
											<button
												type="button"
												class="kl-more-menu-item"
												onclick={() => {
													close();
													editingRule = r;
													ruleModalOpen = true;
												}}
											>
												<Icon name="edit" size={14} />
												<span>Изменить</span>
											</button>
											<button
												type="button"
												class="kl-more-menu-item is-danger"
												onclick={() => {
													close();
													void handleDeleteRule(r);
												}}
											>
												<Icon name="trash" size={14} />
												<span>Удалить</span>
											</button>
										{/snippet}
									</MoreMenu>
								</div>
							</div>
						{/each}
					</div>
				{/if}
			</div>
		{:else if activeTab === 'connections'}
			<div id="route-panel-connections" role="tabpanel" aria-labelledby="route-tab-connections" class="flex flex-col gap-5">

				<div class="flex items-center justify-between gap-2">
					<h2 class="text-base font-semibold">Мои подключения</h2>
					<MoreMenu label="Добавить подключение" text="Добавить" icon="chevron-down" buttonClass="kl-btn kl-btn-sm kl-btn-primary">
						{#snippet children(close)}
							<button type="button" class="kl-more-menu-item" onclick={() => { close(); editingSub = null; subModalOpen = true; }}>Подписка VPN</button>
							<button type="button" class="kl-more-menu-item" onclick={() => { close(); editingConn = null; connModalOpen = true; }}>Отдельное подключение</button>
							<button type="button" class="kl-more-menu-item" onclick={() => { close(); editingGrp = null; grpModalOpen = true; }}>Группа или цепочка</button>
						{/snippet}
					</MoreMenu>
				</div>
				{#if !config.subscriptions.length && !config.connections.length && !config.groups.length}
					<ListState loading={false}>Нажмите «Добавить», чтобы подключить подписку VPN или отдельный сервер.</ListState>
				{/if}
				{#if config.subscriptions.length}
					<h3 class="font-medium text-sm">Подписки VPN</h3>
					<div class="kl-card divide-y divide-border">
							{#each config.subscriptions as sub (sub.id)}
								{@const quota = formatSubQuota(sub.userInfo)}

								<div class="flex items-center flex-wrap gap-3 p-3">
									<div class="min-w-0 flex-1">
											<div class="flex items-center gap-2 flex-wrap">
												<span class="font-semibold text-[14px]">{sub.name}</span>
												<StatusBadge
													text={sub.mode === 'urltest' ? 'Автовыбор' : sub.mode === 'failover' ? 'Резерв' : 'Вручную'}
													variant="blue"
												/>
												<span class="text-[12px] text-muted tabular">
													Серверов: {sub.servers.length}
												</span>
											</div>
											{#if quota}
												<div class="text-[12px] text-muted mt-1">{quota}</div>
											{/if}
											{#if sub.lastError}
												<div class="text-[12px] text-err mt-1">{sub.lastError}</div>
											{/if}
										</div>
									{#if sub.mode === 'manual' && sub.servers.length > 0}

										<div class="w-full sm:w-auto sm:max-w-xs max-sm:order-last min-w-0">
											<select
												id={`sub-srv-${sub.id}`}
												aria-label={"Активный сервер подписки " + sub.name} class="kl-select"
												value={sub.activeServerId || sub.servers[0].id}
												disabled={busy}
												onchange={(e) => {
													const select = e.currentTarget;
													const id = select.value;
													select.value = sub.activeServerId || sub.servers[0].id;
													void handleSelectSubServer(sub.id, id);
												}}
											>
												{#each sub.servers as srv (srv.id)}
													<option value={srv.id} disabled={srv.excluded}>
														{srv.name} ({srv.protocol.toUpperCase()})
													</option>
												{/each}
											</select>

										</div>
									{/if}
											<MoreMenu label={`Ещё действия для подписки ${sub.name}`}>
												{#snippet children(close)}
											<button
												type="button"
												class="kl-more-menu-item"
												disabled={refreshingSubId === sub.id}
												onclick={() => { close(); void handleRefreshSub(sub); }}
											>
												<Icon name="refresh" size={14} />
												<span>{refreshingSubId === sub.id ? 'Обновляю…' : 'Обновить'}</span>
											</button>
													<button
														type="button"
														class="kl-more-menu-item"
														onclick={() => {
															close();
															editingSub = sub;
															subModalOpen = true;
														}}
													>
														<Icon name="edit" size={14} />
														<span>Настройки</span>
													</button>
													<button
														type="button"
														class="kl-more-menu-item is-danger"
														onclick={() => {
															close();
															void handleDeleteSubscription(sub);
														}}
													>
														<Icon name="trash" size={14} />
														<span>Удалить</span>
													</button>
												{/snippet}
											</MoreMenu>
								</div>
							{/each}
						</div>
					{/if}

				{#if config.connections.length}
					<h3 class="font-medium text-sm">Отдельные подключения</h3>
						<div class="kl-card divide-y divide-border">
							{#each config.connections as conn (conn.id)}
								<div class="p-3 flex items-center justify-between gap-3 flex-wrap">
									<div class="min-w-0">
										<div class="flex items-center gap-2 flex-wrap">
											<span class="font-medium text-[14px]">{conn.name}</span>
											{#if conn.protocol}
												<StatusBadge text={conn.protocol.toUpperCase()} variant="neutral" />
											{/if}
										</div>
										{#if conn.server}
											<div class="text-[12px] text-muted tabular mt-0.5">
												{conn.server}{conn.serverPort ? `:${conn.serverPort}` : ''}
											</div>
										{/if}
									</div>
									<MoreMenu label={`Ещё действия для подключения ${conn.name}`}>
										{#snippet children(close)}
											<button
												type="button"
												class="kl-more-menu-item"
												onclick={() => {
													close();
													editingConn = conn;
													connModalOpen = true;
												}}
											>
												<Icon name="edit" size={14} />
												<span>Изменить</span>
											</button>
											<button
												type="button"
												class="kl-more-menu-item is-danger"
												onclick={() => {
													close();
													void handleDeleteConnection(conn);
												}}
											>
												<Icon name="trash" size={14} />
												<span>Удалить</span>
											</button>
										{/snippet}
									</MoreMenu>
								</div>
							{/each}
						</div>
					{/if}

				{#if config.groups.length}
					<h3 class="font-medium text-sm">Группы и цепочки VPN</h3>
						<div class="kl-card divide-y divide-border">
							{#each config.groups as grp (grp.id)}
								<div class="p-3 flex items-center justify-between gap-3 flex-wrap">
									<div class="min-w-0">
										<div class="flex items-center gap-2 flex-wrap">
											<span class="font-medium text-[14px]">{grp.name}</span>
											<StatusBadge
												text={grp.mode === 'chain'
													? 'Цепочка'
													: grp.mode === 'failover'
														? 'Резерв'
														: grp.mode === 'urltest'
															? 'Автовыбор'
															: 'Вручную'}
												variant="teal"
											/>
										</div>
										<div class="text-[12px] text-muted mt-1">
											{grp.members
												.map((m) => targetLabel(m, config, interfaces))
												.join(grp.mode === 'chain' ? ' → ' : ' · ')}
										</div>
									</div>
									<MoreMenu label={`Ещё действия для группы ${grp.name}`}>
										{#snippet children(close)}
											<button
												type="button"
												class="kl-more-menu-item"
												onclick={() => {
													close();
													editingGrp = grp;
													grpModalOpen = true;
												}}
											>
												<Icon name="edit" size={14} />
												<span>Изменить</span>
											</button>
											<button
												type="button"
												class="kl-more-menu-item is-danger"
												onclick={() => {
													close();
													void handleDeleteGroup(grp);
												}}
											>
												<Icon name="trash" size={14} />
												<span>Удалить</span>
											</button>
										{/snippet}
									</MoreMenu>
								</div>
							{/each}
						</div>
					{/if}

				{#each ['exit', 'iface'] as kind}
					{@const available = interfaces.filter((it) => (it.kind === 'exit') === (kind === 'exit'))}
					{#if available.length}
						<details class="kl-card p-3">
							<summary class="text-sm cursor-pointer font-medium">{kind === 'exit' ? 'Туннели Keenloom' : 'Интерфейсы Keenetic'} · {available.length}</summary>
						<div class="divide-y divide-border">
							{#each available as it (it.id)}
								<div class="py-2 flex items-center justify-between gap-3">
									<div class="min-w-0">
										<div class="font-medium text-[14px]">{it.name}</div>
										<div class="text-[12px] text-muted tabular">
											{it.ndmsIface || it.kernelIface} ({it.kernelIface})
										</div>
									</div>
									<StatusBadge
										text={it.available ? 'Доступен' : 'Неактивен'}
										variant={it.available ? 'ok' : 'neutral'}
										dot
									/>
								</div>
							{/each}
						</div>

						</details>
					{/if}
				{/each}
			</div>
		{:else if activeTab === 'settings'}
			<div id="route-panel-settings" role="tabpanel" aria-labelledby="route-tab-settings">

				<form class="flex flex-col gap-3" onsubmit={handleSaveSettings} oninput={(e) => { if (!(e.target instanceof HTMLInputElement && e.target.type === "file")) dirty = true; }}>

				<details class="kl-card p-4">
					<summary class="cursor-pointer text-sm font-medium">Домашние сети · {activeSegments.length}</summary>
					<div class="flex flex-col gap-3 mt-4">
						<div class="flex flex-col gap-2">
							{#each segments as seg (seg.id)}
								<label class="flex items-center justify-between gap-2 text-[13px] cursor-pointer">
									<span class="flex items-center gap-2">
										<input
											type="checkbox"
											checked={activeSegments.includes(seg.id)}
											onchange={() => toggleSegment(seg.id)}
										/>
										<span>{seg.description} ({seg.id})</span>
									</span>
									<span class="text-[12px] text-muted tabular">{seg.cidr || seg.kernelIface}</span>
								</label>
							{/each}
						</div>
						<label class="flex items-center gap-2 text-[13px] text-secondary cursor-pointer mt-2">
							<input type="checkbox" switch bind:checked={includeServerTunnels} />
							<span>Применять правила для клиентов серверных туннелей Keenloom (VK TURN сервер)</span>
						</label>
					</div>
				</details>

				<details class="kl-card p-4">
					<summary class="cursor-pointer text-sm font-medium">DNS и защита от обхода VPN</summary>
					<div class="flex flex-col gap-3 mt-4">
						<FormField for="routeDnsMode" label="DNS для обычных сайтов" hint={DNS_MODE_HINT}>
							<select id="routeDnsMode" class="kl-select" bind:value={dnsMode}>
								<option value="router">Системный DNS роутера Keenetic (рекомендуется)</option>
								<option value="custom">Свой DNS-сервер (DoH / DoT / IP)</option>
							</select>
						</FormField>

						{#if dnsMode === 'custom'}
							<FormField for="routeCustomDns" label="Адрес DNS-сервера">
								<input
									id="routeCustomDns"
									class="kl-input"
									type="text"
									placeholder="https://1.1.1.1/dns-query или 8.8.8.8"
									bind:value={customDns}
								/>
							</FormField>
						{/if}

						<label class="flex items-center gap-2 text-[13px] text-secondary cursor-pointer">
							<input type="checkbox" switch bind:checked={dropAaaa} />
							<span>Защита от утечек IPv6 (отдавать IPv4 для сайтов из правил)</span>
						</label>

						<label class="flex items-center gap-2 text-[13px] text-secondary cursor-pointer">
							<input type="checkbox" switch bind:checked={blockIpv6Leaks} />
							<span>Запретить обход VPN через IPv6 для устройств с правилом «Весь трафик»</span>
						</label>

						<label class="flex items-center gap-2 text-[13px] text-secondary cursor-pointer">
							<input type="checkbox" switch bind:checked={excludeNtp} />
							<span>Не направлять синхронизацию времени (NTP) через VPN</span>
						</label>
					</div>
				</details>

				<details class="kl-card p-4">
					<summary class="cursor-pointer text-sm font-medium">Обновление подписок и списков</summary>
					<div class="flex flex-col gap-3 mt-4">
						<FormField for="routingUpdates" label="Выход для обновлений Keenloom" hint="Используется, когда в системных настройках выбран «Прокси маршрутизации». Если выход недоступен, загрузка через него остановится.">
							<select id="routingUpdates" class="kl-select" bind:value={updateViaConnectionId}>
								<option value="">По первому правилу с VPN</option>
								{#each config.subscriptions as sub (sub.id)}
									<option value={'sub:' + sub.id}>{sub.name} · подписка</option>
								{/each}
								{#each config.connections as conn (conn.id)}
									<option value={'conn:' + conn.id}>{conn.name}</option>
								{/each}
								{#each config.groups as group (group.id)}
									<option value={'group:' + group.id}>{group.name} · группа</option>
								{/each}
							</select>
						</FormField>
						<FormField for="routingInterval" label="Как часто обновлять данные" hint="Роутер проверяет подписки, списки и выбранные категории, пока маршрутизация включена.">
							<select id="routingInterval" class="kl-select" bind:value={autoRefreshHours}>
								<option value={0}>Вручную</option>
								<option value={6}>Каждые 6 часов</option>
								<option value={12}>Каждые 12 часов</option>
								<option value={24}>Раз в сутки</option>
								<option value={168}>Раз в неделю</option>
							</select>
						</FormField>
							<button
								type="button"
								class="kl-btn kl-btn-sm"
								disabled={refreshingLists}
								onclick={handleRefreshLists}
							>
								<Icon name="refresh" size={14} />
								<span>{refreshingLists ? 'Обновляю…' : 'Обновить списки'}</span>
							</button>
							<button
								type="button"
								class="kl-btn kl-btn-sm"
								disabled={refreshingGeo || dirty}
								onclick={() => handleRefreshGeo('both')}
							>
								<Icon name="refresh" size={14} />
								<span>{refreshingGeo ? 'Обновляю…' : 'Обновить базы Geo'}</span>
							</button>

						<details>
							<summary class="cursor-pointer text-sm">Источники и загрузка баз GeoSite и GeoIP</summary>
							<div class="flex flex-col gap-3 mt-3">
							<p class="text-sm text-muted">Если меняете адреса, сохраните настройки перед обновлением. Роутер оставляет только выбранные категории.</p>
						<FormField for="routeGeoSiteUrl" label="URL базы geosite.dat (пусто = Loyalsoldier)">
							<input
								id="routeGeoSiteUrl"
								class="kl-input"
								type="url"
								placeholder="https://github.com/Loyalsoldier/v2ray-rules-dat/releases/latest/download/geosite.dat"
								bind:value={geoSiteUrl}
							/>
						</FormField>
						<FormField for="routeGeoIpUrl" label="URL базы geoip.dat (пусто = Loyalsoldier)">
							<input
								id="routeGeoIpUrl"
								class="kl-input"
								type="url"
								placeholder="https://github.com/Loyalsoldier/v2ray-rules-dat/releases/latest/download/geoip.dat"
								bind:value={geoIpUrl}
							/>
						</FormField>
						<div class="flex items-center gap-2 flex-wrap">
							<label class="kl-btn kl-btn-sm cursor-pointer">
								<Icon name="upload" size={14} />
								<span>{uploadingGeo ? 'Обработка…' : 'Загрузить geosite.dat'}</span>
								<input
									type="file"
									accept=".dat"
									class="sr-only"
									disabled={uploadingGeo}
									onchange={(e) => {
										void handleUploadGeo('geosite', e.currentTarget.files?.[0]);
										e.currentTarget.value = '';
									}}
								/>
							</label>
							<label class="kl-btn kl-btn-sm cursor-pointer">
								<Icon name="upload" size={14} />
								<span>{uploadingGeo ? 'Обработка…' : 'Загрузить geoip.dat'}</span>
								<input
									type="file"
									accept=".dat"
									class="sr-only"
									disabled={uploadingGeo}
									onchange={(e) => {
										void handleUploadGeo('geoip', e.currentTarget.files?.[0]);
										e.currentTarget.value = '';
									}}
								/>
							</label>
						</div>
							</div>
						</details>
					</div>
				</details>
				<details class="kl-card p-4">
					<summary class="text-[14px] font-medium cursor-pointer">Расширенные параметры</summary>
					<div class="flex flex-col gap-3 mt-4">
						<FormField
							for="routeCorePref"
							label="Предпочитаемое ядро"
							hint="Авто — выбирает стандартное ядро на роутерах от 256 МБ RAM и облегчённое на 128 МБ."
						>
							<select id="routeCorePref" class="kl-select" bind:value={corePref}>
								<option value="auto">Авто (рекомендуется)</option>
								<option value="sing-box">Стандартное (sing-box)</option>
								<option value="sing-box-lite">Облегчённое для 128 МБ (sing-box-lite)</option>
							</select>
						</FormField>

						<label class="flex items-center gap-2 text-[13px] text-secondary cursor-pointer">
							<input type="checkbox" switch bind:checked={fullSni} />
							<span>Анализировать весь трафик по SNI (помогает, если на устройстве нельзя отключить DoH; повышает нагрузку на CPU)</span>
						</label>

						<FormField
							for="routeMemLimit"
							label="Лимит памяти ядра (МиБ, 0 = авто)"
							hint="Задаёт мягкий потолок памяти Go (GOMEMLIMIT) для стабильной работы на роутерах с небольшим объёмом RAM."
						>
							<input
								id="routeMemLimit"
								class="kl-input"
								type="number"
								min="0"
								max="512"
								bind:value={memoryLimitMib}
							/>
						</FormField>
					</div>
				</details>

				{#if dirty}
					<div class="flex items-center justify-end gap-2 flex-wrap">
						<button type="button" class="kl-btn" disabled={busy} onclick={() => { dirty = false; if (config) syncSettingsFromConfig(config); }}>Отменить</button>
						<button type="submit" class="kl-btn kl-btn-primary" disabled={busy}>Сохранить настройки</button>
					</div>
				{/if}
				</form>

				<details class="kl-card p-4 mt-3">
					<summary class="cursor-pointer text-sm font-medium">Диагностика</summary>
					<div class="flex flex-col gap-3 mt-4">
					{#if status}
						<div class="grid gap-2 md:grid-cols-3">
							<div class="kl-card p-4">
								<div class="text-[12px] text-muted">Ядро маршрутизации</div>
								<div class="text-[15px] font-semibold mt-1">
									{status.activeCore || 'Не установлено'}
								</div>
								<div class="text-[12px] text-muted mt-0.5">
									Рекомендовано: {status.recommendedCore}
								</div>
							</div>
							<div class="kl-card p-4">
								<div class="text-[12px] text-muted">Перехват трафика</div>
								<div class="text-[15px] font-semibold mt-1">
									{status.captureMode === 'redirect' ? 'Только TCP' : 'TCP и UDP'}
								</div>
								<div class="text-[12px] text-muted mt-0.5">Протоколы перехвата</div>
							</div>
							<div class="kl-card p-4">
								<div class="text-[12px] text-muted">Прозрачный DNS</div>
								<div class="text-[15px] font-semibold mt-1">
									{status.dnsActive ? 'Активен' : 'Выключен'}
								</div>
								<div class="text-[12px] text-muted mt-0.5">Без ручной настройки клиентов</div>
							</div>
						</div>
					{/if}

						<div class="flex gap-2 flex-wrap">
							<button type="button" class="kl-btn kl-btn-sm" onclick={openDiagnosis}>Проверить сайт</button>
							<button type="button" class="kl-btn kl-btn-sm" onclick={() => (liveConnsOpen = true)}>Активные соединения</button>
							<button type="button" class="kl-btn kl-btn-sm" onclick={() => (logOpen = true)}>Журнал</button>
						</div>
					</div>
				</details>
			</div>
		{/if}
	{/if}

	<Modal bind:open={diagnoseOpen} title="Проверить сайт">
		<div class="kl-dialog-body flex flex-col gap-3">
						<p class="text-[13px] text-muted m-0">
							Введите домен (например, youtube.com) или IP, чтобы увидеть, какое правило сработает, пойдёт ли трафик в обход ядра и доступен ли выбранный выход.
						</p>
						<div class="flex items-center gap-2 flex-wrap">
							<input
								class="kl-input flex-1"
								type="text"
								aria-label="Домен или IP для проверки"
								placeholder="youtube.com или 149.154.167.50"
								bind:value={diagHost}
								onkeydown={(e) => {
									if (e.key === 'Enter') {
										e.preventDefault();
										void handleDiagnose();
									}
								}}
							/>
							<select class="kl-select" aria-label="Устройство для проверки" bind:value={diagDeviceMac}>
								<option value="">Только общие правила</option>
								{#each devices as dev (dev.mac)}
									<option value={dev.mac}>{deviceLabel(dev, devices)}</option>
								{/each}
							</select>
							<button
								type="button"
								class="kl-btn kl-btn-primary kl-btn-sm"
								disabled={diagBusy || !diagHost.trim()}
								onclick={() => void handleDiagnose()}
							>
								{diagBusy ? 'Проверяю…' : 'Проверить'}
							</button>
						</div>
						<label class="flex items-center gap-2 text-[12px] text-muted cursor-pointer">
							<input type="checkbox" bind:checked={diagCheckExit} />
							<span>Проверить внешний IP выбранного выхода через api.ipify.org</span>
						</label>

						{#if diagErr}
							<div class="kl-alert kl-alert-err" role="alert">{diagErr}</div>
						{:else if diagResult}
							<div class="kl-card p-3.5 flex flex-col gap-1.5 text-[13px]">
								<div class="flex items-center gap-2 flex-wrap">
									<span class="font-mono font-medium">{diagResult.normalizedHost}</span>
									<span>→</span>
									<StatusBadge
										text={diagResult.targetLabel}
										variant={diagResult.target === 'direct'
											? 'teal'
											: diagResult.target === 'block'
												? 'err'
												: 'blue'}
									/>
									{#if diagResult.bypassKernel}
										<StatusBadge text="Напрямую" variant="ok" />
									{/if}
									{#if diagResult.delayMs !== undefined}
										<StatusBadge text={`${diagResult.delayMs} мс`} variant="ok" />
									{/if}
									{#if diagResult.exitIp}
										<StatusBadge text={`Внешний IP: ${diagResult.exitIp}`} variant="neutral" />
									{/if}
								</div>
								{#if diagResult.matchedRule}
									<div class="text-[12px] text-secondary">
										Правило #{diagResult.matchedRule.priority} «{diagResult.matchedRule.name}» ({diagResult.matchedRule.reason})
									</div>
								{/if}
								<div class="text-[12px] text-muted">{diagResult.explanation}</div>
								{#if diagResult.probeError}
									<div class="text-[12px] text-err">Проверка выхода: {diagResult.probeError}</div>
								{/if}
							</div>
						{/if}

		</div>
	</Modal>
	{#if config}
		<RuleFormModal
			bind:open={ruleModalOpen}
			rule={editingRule}
			{config}
			{presets}
			{devices}
			{policies}
			{segments}
			{interfaces}
			onSaved={refreshAll}
		/>
		<ConnectionFormModal
			bind:open={connModalOpen}
			connection={editingConn}
			{interfaces}
			onSaved={refreshAll}
		/>
		<SubscriptionFormModal bind:open={subModalOpen} subscription={editingSub} onSaved={refreshAll} />
		<GroupFormModal
			bind:open={grpModalOpen}
			group={editingGrp}
			{config}
			{interfaces}
			onSaved={refreshAll}
		/>
	{/if}

	<RequestLogModal bind:open={requestsOpen} />
	<LiveLogModal
		bind:open={logOpen}
		title="Журнал ядра маршрутизации"
		fetchLogs={async () => (await api.routingLogs(200)).lines}
		clearLogs={async () => {
			await api.routingClearLogs();
		}}
	/>
	<LiveConnectionsModal bind:open={liveConnsOpen} {devices} />
</ComponentGuard>
