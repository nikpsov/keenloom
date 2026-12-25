<script lang="ts">
	import { tick, untrack } from 'svelte';
	import { api, type HubNodeView, type HubPublicView, type HubStatusView, type HubSuggestView, type HubWGASC, type NodeService } from '$lib/api';
	import { app } from '$lib/app.svelte';
	import { hubStore } from '$lib/hub.svelte';
	import { ui } from '$lib/ui.svelte';
	import InfoTip from '$lib/components/InfoTip.svelte';
	import FormField from '$lib/components/patterns/FormField.svelte';
	import FormSection from '$lib/components/patterns/FormSection.svelte';
	import Modal from '$lib/components/ui/Modal.svelte';
	import { getErrorMessage } from '$lib/utils/errors';
	import { ASC_FIELD_ROWS, generateClientASC, isAscActive, toggleSubnet, validateASC } from './asc';
	import HubServicesEditor from './HubServicesEditor.svelte';
	import { ipv4, serviceLink } from './services';

	/**
	 * Единая 2-табовая модалка создания (`mode='create'`) и редактирования (`mode='edit'`) Хаба.
	 * Поддерживает двухфазную миграцию транспорта (WG ↔ AmneziaWG и смена порта без обрыва узлов)
	 * и ручное редактирование/ротацию параметров ASC.
	 */
	let {
		open = $bindable(false),
		mode = 'create',
		initialTab = 'main',
		addLinkOnOpen = false,
		editServiceIndex = null,
		status = null,
		suggest = null
	}: {
		open: boolean;
		mode: 'create' | 'edit';
		initialTab?: 'main' | 'net' | 'links';
		addLinkOnOpen?: boolean;
		editServiceIndex?: number | null;
		status: HubStatusView | null;
		suggest: HubSuggestView | null;
	} = $props();

	const isEdit = $derived(mode === 'edit');
	const hub = $derived<HubPublicView | undefined>(status?.hub);
	const hostInfo = $derived(hubStore.hostInfo);
	const detectedHubModel = $derived(app.systemInfo?.router?.displayModel || app.systemInfo?.router?.model || '');

	let tab = $state<'main' | 'net' | 'links'>('main');
	let name = $state('server-hub');
	let modelOverride = $state('');
	let portalHost = $state('hub.keenloom.net');
	let services = $state<NodeService[]>([]);
	let editingService = $state<NodeService | null>(null);
	let servicesEditor = $state<HubServicesEditor>();

	const hubPreviewNode = $derived<HubNodeView | null>(
		hub
			? {
					id: 'hub',
					name: hub.name,
					enabled: true,
					online: true,
					transport: isAscActive(hub.wgAsc) ? 'AWG' : 'WG',
					tunnelIp: hub.hubSubnet.split('/')[0],
					profile: 'bidirectional',
					allowSpokeToSpoke: hub.allowSpokeToSpoke,
					approvedSubnets: hub.localSubnets ?? [],
					services
				}
			: null
	);
	let host = $state('');
	let subnet = $state('10.100.0.1/24');
	let wgPort = $state(51820);
	let ctrlPort = $state(9443);
	let enableAsc = $state(true);
	let draftAsc = $state<HubWGASC | null>(null);
	let stageTransport = $state(true);
	let autoApprove = $state(true);
	let allowS2S = $state(false);
	let selectedSubnets = $state<string[]>([]);

	let saving = $state(false);
	let detectingHost = $state(false);

	const availableSubnets = $derived(
		isEdit ? (status?.localSubnets ?? []) : (suggest?.localSubnets ?? status?.localSubnets ?? [])
	);

	const transportChanged = $derived.by(() => {
		if (!isEdit || !hub || !hub.wgEnabled) return false;
		const curAsc = Boolean(hub.wgAscEnabled ?? isAscActive(hub.wgAsc));
		return Number(wgPort) !== (hub.wgListenPort ?? 51820) || enableAsc !== curAsc || (enableAsc && draftAsc !== null);
	});

	function updateDraftASCField(field: keyof HubWGASC, rawVal: string) {
		const base = draftAsc ?? hub?.wgSavedAsc ?? hub?.wgAsc ?? generateClientASC();
		const num = Number.parseInt(rawVal, 10);
		draftAsc = { ...base, [field]: Number.isFinite(num) ? num : 0 };
	}

	async function detectExternalHost(silentIfEmpty = false) {
		detectingHost = true;
		try {
			const info = await api.detectExternalHost();
			hubStore.setHostInfo(info);
			if (info.recommended) {
				if (!silentIfEmpty || !host.trim()) {
					host = info.recommended;
				}
				if (!silentIfEmpty) {
					app.notify(`Определён хост: ${info.recommended}`);
				}
			} else if (!silentIfEmpty) {
				app.notify('Не удалось определить внешний IP — укажите хост вручную');
			}
		} catch (e) {
			if (!silentIfEmpty) {
				app.notifyError(getErrorMessage(e, 'Ошибка определения внешнего IP'));
			}
		} finally {
			detectingHost = false;
		}
	}

	function initForm() {
		tab = isEdit ? initialTab : 'main';
		draftAsc = null;
		stageTransport = true;
		saving = false;

		if (isEdit && hub) {
			name = hub.name;
			modelOverride = hub.modelOverride ?? '';
			host = hub.externalHost;
			portalHost = hub.portalHost ?? '';
			subnet = hub.hubSubnet;
			wgPort = hub.wgListenPort || 51820;
			ctrlPort = hub.controlPort || 9443;
			enableAsc = Boolean(hub.wgAscEnabled ?? isAscActive(hub.wgAsc));
			autoApprove = hub.autoApproveSubnets;
			allowS2S = hub.allowSpokeToSpoke;
			selectedSubnets = [...(hub.localSubnets ?? [])];
			services = (hub.services ?? []).map((s) => ({ ...s }));
			editingService =
				editServiceIndex !== null && editServiceIndex >= 0 && editServiceIndex < services.length
					? services[editServiceIndex]
					: null;
			if (initialTab === 'links' && addLinkOnOpen) {
				void tick().then(() => servicesEditor?.addService());
			}
		} else {
			name = 'server-hub';
			modelOverride = '';
			host = suggest?.externalHost || '';
			portalHost = 'hub.keenloom.net';
			subnet = suggest?.hubSubnet || '10.100.0.1/24';
			wgPort = suggest?.wgPort || 51820;
			ctrlPort = suggest?.controlPort || 9443;
			enableAsc = true;
			autoApprove = true;
			allowS2S = false;
			const br0 = suggest?.localSubnets?.find((s) => s.name === 'Bridge0');
			selectedSubnets = br0 ? [br0.cidr] : [];
			services = [];
			editingService = null;
		}
	}

	let wasOpen = false;
	$effect(() => {
		const isOpen = open;
		if (isOpen && !wasOpen) {
			untrack(() => {
				initForm();
				if (!hostInfo) {
					void detectExternalHost(true);
				}
			});
		}
		wasOpen = isOpen;
	});

	async function handleSubmit(e: SubmitEvent) {
		e.preventDefault();
		if (saving) return;

		if (!name.trim()) {
			tab = 'main';
			app.notifyError('Укажите название хаба');
			return;
		}
		if (!host.trim()) {
			tab = 'main';
			app.notifyError('Укажите внешний адрес роутера');
			return;
		}
		if (!isEdit && !subnet.trim()) {
			tab = 'net';
			app.notifyError('Укажите подсеть туннеля');
			return;
		}

		if (isEdit && enableAsc && draftAsc) {
			const ascErr = validateASC(draftAsc);
			if (ascErr) {
				app.notifyError(ascErr);
				return;
			}
		}

		if (isEdit && hubPreviewNode) {
			for (const s of services) {
				if (!s.name.trim()) {
					editingService = s;
					tab = 'links';
					app.notifyError('Укажите название ссылки');
					return;
				}
				if (s.target?.trim()) {
					const link = serviceLink(hubPreviewNode, { name: s.name, port: 0, target: s.target.trim() });
					if (link.error) {
						editingService = s;
						tab = 'links';
						app.notifyError(link.error);
						return;
					}
					continue;
				}
				const ip = s.ip?.trim();
				if ((ip && ipv4(ip) === null) || !s.port || s.port < 1 || s.port > 65535) {
					editingService = s;
					tab = 'links';
					app.notifyError('Проверьте адрес и порт ссылки');
					return;
				}
			}
		}

		const hasNodes = (hub?.nodes.length ?? 0) > 0;
		const useStaged = isEdit && transportChanged && hasNodes && stageTransport;

		if (isEdit && transportChanged && hasNodes && !stageTransport) {
			const ok = await ui.confirm({
				title: 'Применить сразу?',
				message:
					'Смена режима WG/AWG или порта сразу разорвёт связь с подключёнными узлами — на каждом узле потребуется обновить ссылку klhub://. Продолжить?',
				confirmLabel: 'Применить сразу',
				danger: true
			});
			if (!ok) return;
		}

		saving = true;
		try {
			if (isEdit) {
				const cleanedServices = services.map((s) => ({
					...s,
					name: s.name.trim(),
					ip: s.ip?.trim() || undefined,
					target: s.target?.trim() || undefined,
					icon: s.icon && s.icon !== 'Ссылка' ? s.icon : undefined
				}));
				const next = await api.hubUpdate({
					name: name.trim(),
					modelOverride: modelOverride.trim(),
					externalHost: host.trim(),
					portalHost: portalHost.trim(),
					localSubnets: selectedSubnets,
					hasLocalSubnets: true,
					services: cleanedServices,
					hasServices: true,
					autoApproveSubnets: autoApprove,
					allowSpokeToSpoke: allowS2S,
					wgListenPort: Number(wgPort),
					enableAsc,
					...(enableAsc && draftAsc ? { wgAsc: draftAsc } : {}),
					stageTransport: useStaged
				});
				hubStore.setStatus(next);
				open = false;
				app.notifySuccess(
					useStaged
						? 'Переход транспорта подготовлен — дождитесь синхронизации узлов и нажмите «Применить переход»'
						: 'Настройки Хаба обновлены'
				);
			} else {
				const next = await api.hubCreate({
					name: name.trim(),
					...(modelOverride.trim() ? { modelOverride: modelOverride.trim() } : {}),
					externalHost: host.trim(),
					portalHost: portalHost.trim(),
					hubSubnet: subnet.trim(),
					controlPort: Number(ctrlPort),
					localSubnets: selectedSubnets,
					autoApproveSubnets: autoApprove,
					allowSpokeToSpoke: allowS2S,
					wgListenPort: Number(wgPort),
					enableAsc
				});
				hubStore.setStatus(next);
				open = false;
				app.notifySuccess('Хаб создан и запущен');
				void app.refreshComponents();
			}
		} catch (err) {
			app.notifyError(getErrorMessage(err));
		} finally {
			saving = false;
		}
	}
</script>

<Modal bind:open title={isEdit ? 'Настройки Хаба' : 'Создать хаб'} width="600px" top={true}>
	{#snippet subheader()}
		<div class="kl-tablist px-5 !mb-0" role="tablist" aria-label="Разделы настройки хаба">
			<button type="button" role="tab" class="kl-tab" aria-selected={tab === 'main'} aria-controls="hub-panel-main" onclick={() => (tab = 'main')}>
				Основные
			</button>
			<button type="button" role="tab" class="kl-tab" aria-selected={tab === 'net'} aria-controls="hub-panel-net" onclick={() => (tab = 'net')}>
				Сеть и порты
			</button>
			{#if isEdit}
				<button type="button" role="tab" class="kl-tab" aria-selected={tab === 'links'} aria-controls="hub-panel-links" onclick={() => (tab = 'links')}>
					Ссылки <span class="kl-tab-count">{services.length}</span>
				</button>
			{/if}
		</div>
	{/snippet}

	<form class="kl-dialog-form" novalidate onsubmit={handleSubmit}>
		<div class="kl-dialog-body">
			{#if tab === 'main'}
				<div id="hub-panel-main" role="tabpanel" class="flex flex-col gap-3.5">
					{#if !isEdit && status && !status.hasWireGuard}
						<div class="text-sm px-3 py-2.5 rounded-md bg-warn-soft text-warn">
							В KeeneticOS не установлен компонент <strong>«WireGuard VPN»</strong>. Установите его в настройках системы Keenetic.
						</div>
					{/if}

					<FormSection title="Общее и доступ">
						<FormField for="hubFormName" label="Название хаба">
							<input id="hubFormName" class="kl-input" type="text" bind:value={name} required />
						</FormField>
						<FormField
							for="hubFormModel"
							label="Модель роутера"
							hint="Оставьте поле пустым для автоматического определения модели."
						>
							<input id="hubFormModel" class="kl-input" type="text" placeholder={detectedHubModel || 'Автоматически'} bind:value={modelOverride} />
						</FormField>
						<FormField
							for="hubFormHost"
							label="Внешний адрес роутера"
							hint="Белый IP или домен KeenDNS / Netcraze, который подставляется в ссылки подключения узлов."
						>
							<div class="flex gap-2">
								<input
									id="hubFormHost"
									class="kl-input mono flex-1 min-w-0"
									type="text"
									placeholder="home.example"
									bind:value={host}
									required
								/>
								<button
									type="button"
									class="kl-btn kl-btn-sm whitespace-nowrap"
									disabled={detectingHost}
									onclick={() => void detectExternalHost(false)}
								>
									{detectingHost ? 'Поиск…' : 'Определить IP'}
								</button>
							</div>
							{#if hostInfo && hostInfo.candidates?.length > 0}
								<div class="flex flex-wrap gap-1.5 mt-0.5">
									{#each hostInfo.candidates as cand (cand.value)}
										<button
											type="button"
											class="kl-btn kl-btn-sm mono"
											class:is-chip-active={host === cand.value}
											onclick={() => (host = cand.value)}
										>
											{cand.label}: {cand.value}
										</button>
									{/each}
								</div>
							{/if}
							{#if hostInfo?.behindNat}
								<div class="kl-callout-warn flex items-start gap-2 mt-1">
									<span class="kl-badge kl-badge-warn shrink-0">Серый IP</span>
									<span>На WAN-интерфейсе серый IP (<code class="mono">{hostInfo.wanIp}</code>) — возможен CGNAT или двойной NAT.</span>
								</div>
							{/if}
						</FormField>

						<FormField
							for="hubFormPortalHost"
							label="Локальное имя портала Хаба (DNS)"
							hint="Регистрируется в KeeneticOS (ip host) на служебный IP портала (10.100.0.254), чтобы открывать портал прямо по короткому имени без порта и пути (например hub.keenloom.net). Выбирайте домен в зоне .net / .ru / .org, чтобы браузер сразу открывал сайт, а не поиск."
						>
							<input
								id="hubFormPortalHost"
								class="kl-input mono"
								type="text"
								maxlength="128"
								placeholder="hub.keenloom.net"
								bind:value={portalHost}
							/>
						</FormField>
					</FormSection>

					<FormSection title="Домашняя сеть и правила">
						<div class="flex flex-col gap-2">
							<div class="kl-label-row">
								<span class="kl-label">Домашняя сеть хаба</span>
								<InfoTip text="Сегменты этого роутера, доступные узлам с режимом «Обмен сетями»." />
							</div>
							<div class="flex flex-col gap-2.5">
								{#each availableSubnets as sub (sub.cidr)}
									<label class="flex items-start gap-2.5 text-sm px-3 py-2 rounded-md border border-border cursor-pointer min-w-0">
										<input
											type="checkbox"
											class="mt-0.5"
											checked={selectedSubnets.includes(sub.cidr)}
											onchange={() => (selectedSubnets = toggleSubnet(selectedSubnets, sub.cidr))}
										/>
										<div class="flex flex-col gap-0.5 min-w-0 flex-1">
											<span class="font-medium leading-tight truncate">{sub.description?.trim() || sub.name}</span>
											<code class="mono text-[12.5px] text-muted">{sub.cidr}</code>
										</div>
									</label>
								{/each}
							</div>
						</div>

						<div class="flex flex-col gap-3 pt-2 border-t border-border">
							<div class="flex items-center justify-between gap-3">
								<div>
									<div class="text-[14px] font-medium">Автоматически принимать сети от узлов</div>
									<div class="text-[12px] text-muted">Новые узлы сразу смогут делиться своими устройствами</div>
								</div>
								<input type="checkbox" switch bind:checked={autoApprove} aria-label="Автоматически принимать сети от узлов" />
							</div>
							<div class="flex items-center justify-between gap-3 pt-2 border-t border-border">
								<div>
									<div class="text-[14px] font-medium">Общение узлов между собой</div>
									<div class="text-[12px] text-muted">Разрешить подключённым роутерам видеть устройства друг друга</div>
								</div>
								<input type="checkbox" switch bind:checked={allowS2S} aria-label="Общение узлов между собой" />
							</div>
						</div>
					</FormSection>
				</div>
			{:else if tab === 'net'}
				<div id="hub-panel-net" role="tabpanel" class="flex flex-col gap-3.5">
					<div class="kl-section">
						<div class="kl-section-head">
							<div class="kl-label-row">
								<span class="kl-section-title">
									{isEdit ? 'Порты и подсеть' : 'Порты и подсеть (WireGuard KeeneticOS)'}
								</span>
								{#if !isEdit}
									<InfoTip text="Используется нативный ядерный WireGuard прошивки KeeneticOS без дополнительных бинарников." />
								{/if}
							</div>
						</div>

						{#if !isEdit}
							<div class="grid grid-cols-1 sm:grid-cols-2 gap-3">
								<FormField for="hubWGPort" label="UDP-порт WireGuard" hint="Подбирается автоматически среди свободных портов роутера.">
									<input id="hubWGPort" class="kl-input mono" type="number" min="1024" max="65535" bind:value={wgPort} required />
								</FormField>
								<FormField for="hubCtrlPort" label="Порт управления (Control API)" hint="Внутренний HTTPS-порт, доступный только из туннеля Хаба. Используется для обмена маршрутами и статусом.">
									<input id="hubCtrlPort" class="kl-input mono" type="number" min="1024" max="65535" bind:value={ctrlPort} required />
								</FormField>
							</div>
							<FormField for="hubSubnet" label="Подсеть туннеля" hint="Внутренняя подсеть Хаба: адрес .1 — Хаб, адреса .2, .3… — постоянные IP узлов.">
								<input id="hubSubnet" class="kl-input mono" type="text" bind:value={subnet} required />
							</FormField>
							<label class="flex items-center justify-between gap-3 pt-2 border-t border-border cursor-pointer">
								<span class="inline-flex items-center gap-1.5 text-[14px]">
									<span>Маскировка трафика AmneziaWG (ASC)</span>
									<InfoTip text="Включает встроенную обфускацию AmneziaWG в ядерном WireGuard KeeneticOS. Параметры ASC автоматически передаются узлам в ссылке подключения." />
								</span>
								<input type="checkbox" switch bind:checked={enableAsc} />
							</label>
						{:else}
							{#if hub?.wgEnabled}
								<label class="flex flex-col gap-1.5 kl-label">
									UDP-порт WireGuard (KeeneticOS)
									<input class="kl-input mono" type="number" min="1024" max="65535" bind:value={wgPort} required />
								</label>
								<label class="flex items-center justify-between gap-3 pt-1 cursor-pointer">
									<span class="inline-flex items-center gap-1.5 text-[14px]">
										<span>Маскировка трафика AmneziaWG (ASC)</span>
										<InfoTip text="При выключении параметры ASC сохраняются в конфиге, чтобы повторное включение не меняло ссылку подключения." />
									</span>
									<input type="checkbox" switch bind:checked={enableAsc} />
								</label>

								{#if enableAsc && hub.hasSavedAsc && !hub.wgAscEnabled && !draftAsc}
									<div class="kl-hint">
										Будут восстановлены ранее сохранённые параметры ASC — ранее подключённые AWG-узлы не потребуют новой ссылки.
									</div>
								{/if}

								{#if enableAsc}
									{@const shownAsc = draftAsc ?? hub.wgSavedAsc ?? hub.wgAsc ?? null}
									<details class="rounded-lg border border-border bg-subpanel overflow-hidden">
										<summary class="px-3 py-2 text-[13px] font-medium flex items-center justify-between gap-2 cursor-pointer select-none">
											<span class="flex items-center gap-2 min-w-0 flex-wrap">
												<span>Параметры ASC</span>
												{#if shownAsc}
													<span class="kl-badge mono">Jc={shownAsc.jc} · S1={shownAsc.s1} · S2={shownAsc.s2}</span>
												{:else}
													<span class="kl-badge">Сгенерируются автоматически</span>
												{/if}
												{#if draftAsc}
													<span class="kl-badge kl-badge-warn">Новый набор</span>
												{/if}
											</span>
											<span class="text-[12px] shrink-0 text-muted">Показать ▾</span>
										</summary>
										<div class="px-3 pb-3 pt-2.5 border-t border-border flex flex-col gap-2.5">
											{#if shownAsc}
												<div class="flex flex-col gap-1.5">
													{#each ASC_FIELD_ROWS as row, ri (ri)}
														<div class="grid {row.gridClass} gap-1.5">
															{#each row.fields as f (f.key)}
																<label class="px-2 py-1 rounded border border-border bg-surface flex flex-col gap-0.5 cursor-text min-w-0">
																	<span class="text-[11px] leading-none text-muted">{f.label}</span>
																	<input
																		type="number"
																		class="mono text-[12px] w-full bg-transparent border-0 outline-none p-0 leading-tight text-text"
																		min={f.min}
																		max={f.max}
																		value={shownAsc[f.key] ?? 0}
																		oninput={(e) => updateDraftASCField(f.key, e.currentTarget.value)}
																	/>
																</label>
															{/each}
														</div>
													{/each}
												</div>
											{:else}
												<div class="kl-hint">
													Параметры обфускации будут сгенерированы автоматически при сохранении, либо нажмите «Новый набор», чтобы просмотреть и отредактировать их заранее.
												</div>
											{/if}
											<div class="flex items-center justify-end gap-1.5 pt-0.5">
												{#if draftAsc}
													<button type="button" class="kl-btn kl-btn-sm whitespace-nowrap" onclick={() => (draftAsc = null)}>
														Вернуть прежний
													</button>
												{/if}
												<button type="button" class="kl-btn kl-btn-sm whitespace-nowrap" onclick={() => (draftAsc = generateClientASC())}>
													↻ Новый набор (ротация)
												</button>
											</div>
										</div>
									</details>
								{/if}

								{#if transportChanged && hub.nodes.length > 0}
									<div class="p-3 rounded-lg border border-border bg-subpanel flex flex-col gap-2 text-[13px]">
										<div class="font-semibold">У Хаба подключено узлов: {hub.nodes.length}</div>
										<label class="flex items-start gap-2 cursor-pointer">
											<input type="radio" name="hubTransportMode" checked={stageTransport} onchange={() => (stageTransport = true)} class="mt-0.5" />
											<span>
												<strong>Плавный переход без обрыва (рекомендуется)</strong> — сначала передать новые параметры онлайн-узлам через check-in, затем переключить Хаб одной кнопкой.
											</span>
										</label>
										<label class="flex items-start gap-2 cursor-pointer">
											<input type="radio" name="hubTransportMode" checked={!stageTransport} onchange={() => (stageTransport = false)} class="mt-0.5" />
											<span>
												<strong>Применить сразу</strong> — текущие узлы потеряют связь до обновления ссылки <code class="mono">klhub://</code> на каждом узле.
											</span>
										</label>
									</div>
								{/if}
							{/if}

							<div class="kl-hint">
								Подсеть туннеля: <code class="mono">{subnet}</code> · Порт управления: <code class="mono">{hub?.controlPort}</code>
							</div>
						{/if}
					</div>
				</div>
			{:else if tab === 'links'}
				<div id="hub-panel-links" role="tabpanel">
					<HubServicesEditor bind:this={servicesEditor} bind:services bind:editing={editingService} previewNode={hubPreviewNode} />
				</div>
			{/if}
		</div>

		<div class="kl-dialog-footer">
			<button type="button" class="kl-btn" onclick={() => (open = false)}>Отмена</button>
			<button type="submit" class="kl-btn kl-btn-primary" disabled={saving}>
				{#if saving}
					{isEdit ? 'Сохранение…' : 'Создание…'}
				{:else}
					{isEdit ? 'Сохранить' : 'Создать хаб'}
				{/if}
			</button>
		</div>
	</form>
</Modal>

<style>
	.is-chip-active {
		background: var(--accent-soft);
		color: var(--accent);
		border-color: var(--accent);
	}
</style>
