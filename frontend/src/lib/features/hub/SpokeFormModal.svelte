<script lang="ts">
	import FormField from '$lib/components/patterns/FormField.svelte';
	import FormSection from '$lib/components/patterns/FormSection.svelte';
	import { untrack } from 'svelte';
	import { api, type ExitDescriptor, type HubDecodedInvite, type HubStatusView, type HubViaMode } from '$lib/api';
	import { app } from '$lib/app.svelte';
	import { hubStore } from '$lib/hub.svelte';
	import InfoTip from '$lib/components/InfoTip.svelte';
	import Modal from '$lib/components/ui/Modal.svelte';
	import { getErrorMessage } from '$lib/utils/errors';
	import { isAscActive, profileLabel, ROUTE_MODE_TIP, toggleSubnet, VIA_TARGET_TIP } from './asc';

	/**
	 * Единая модалка подключения к Хабу (`mode='join'`, 2 шага) и редактирования подключения Узла (`mode='edit'`, 2 таба).
	 */
	let {
		open = $bindable(false),
		mode = 'join',
		status = null
	}: {
		open: boolean;
		mode: 'join' | 'edit';
		status: HubStatusView | null;
	} = $props();

	const isEdit = $derived(mode === 'edit');
	const spoke = $derived(status?.spoke);

	let step = $state<1 | 2>(1);
	let tab = $state<'main' | 'net'>('main');

	let inviteInput = $state('');
	let decoded = $state<HubDecodedInvite | null>(null);
	let replaceInvite = $state('');

	let selectedSubnets = $state<string[]>([]);
	let allowAdmin = $state(true);
	let useVirtual = $state(false);
	let virtualSubnet = $state('');
	let routeMode = $state<'direct' | 'tunnel'>('direct');
	let viaExitIface = $state('');
	let viaMode = $state<HubViaMode>('gateway');
	let endpointOverride = $state('');
	let exits = $state<ExitDescriptor[]>([]);

	let busy = $state(false);

	const localSubnets = $derived(isEdit ? (status?.localSubnets ?? []) : (decoded?.localSubnets ?? []));
	const conflictCidrs = $derived(isEdit ? (spoke?.hubSubnets ?? []) : (decoded?.conflictingCidrs ?? []));
	const availableExits = $derived(isEdit ? exits : (decoded?.availableExits ?? []));
	const keenloomExits = $derived(availableExits.filter((x) => x.engine !== 'ndms'));
	const ndmsExits = $derived(availableExits.filter((x) => x.engine === 'ndms'));
	const savedViaMissing = $derived(
		Boolean(isEdit && spoke?.viaExitIface) &&
			!availableExits.some((x) => x.ndmsIface === spoke?.viaExitIface)
	);
	const hubHost = $derived(isEdit ? (spoke?.hubHost ?? '') : (decoded?.invite.host ?? ''));
	const selectedExit = $derived(availableExits.find((x) => x.ndmsIface === viaExitIface) ?? null);
	const selectedExitGateway = $derived(
		selectedExit?.gatewayIp ||
			deriveGatewayFromLocal(selectedExit?.localAddr) ||
			(isEdit && spoke?.viaExitIface === viaExitIface && spoke?.viaMode === 'gateway' ? (spoke.endpointOverride ?? '') : '')
	);

	function deriveGatewayFromLocal(localAddr?: string): string {
		if (!localAddr) return '';
		const ip = localAddr.split('/')[0].trim();
		const parts = ip.split('.');
		if (parts.length !== 4 || parts.some((p) => !/^\d+$/.test(p))) return '';
		return `${parts[0]}.${parts[1]}.${parts[2]}.1`;
	}

	function normalizeViaMode(raw?: string, hasCustomEP = false): HubViaMode {
		if (raw === 'gateway' || raw === 'transit' || raw === 'custom') return raw;
		return hasCustomEP ? 'custom' : 'gateway';
	}

	function defaultViaModeForExit(ex: ExitDescriptor | null): HubViaMode {
		if (!ex || ex.engine === 'ndms') return 'transit';
		const gw = ex.gatewayIp || deriveGatewayFromLocal(ex.localAddr);
		return gw ? 'gateway' : 'transit';
	}

	function handleRouteModeChange() {
		if (routeMode !== 'tunnel') return;
		if (!viaExitIface && availableExits.length > 0) {
			viaExitIface = availableExits[0].ndmsIface;
		}
		const ex = availableExits.find((x) => x.ndmsIface === viaExitIface) ?? null;
		if (ex?.engine === 'ndms' && viaMode === 'gateway') {
			viaMode = 'transit';
		} else if (viaMode === 'gateway' && !ex?.gatewayIp && !deriveGatewayFromLocal(ex?.localAddr)) {
			viaMode = 'transit';
		}
	}

	function handleExitChange() {
		const ex = availableExits.find((x) => x.ndmsIface === viaExitIface) ?? null;
		const gw = ex?.gatewayIp || deriveGatewayFromLocal(ex?.localAddr);
		if (ex?.engine === 'ndms') {
			if (viaMode === 'gateway') {
				viaMode = 'transit';
			}
			return;
		}
		if (viaMode === 'gateway' && !gw) {
			viaMode = 'transit';
		} else if (viaMode === 'transit' && gw && (!ex?.remoteHost || ex.remoteHost === hubHost)) {
			viaMode = 'gateway';
		}
	}

	async function loadExitsForEdit() {
		try {
			const list = await api.hubExits();
			exits = (list ?? []).filter((x) => x.ndmsIface);
		} catch {
			const cached = app.systemInfo?.exits ?? [];
			if (cached.length > 0) {
				exits = cached.filter((x) => x.ndmsIface);
			} else {
				try {
					const info = await api.systemInfo();
					exits = (info.exits ?? []).filter((x) => x.ndmsIface);
				} catch {
					// ignore
				}
			}
		}
		if (!viaExitIface && exits.length > 0) {
			viaExitIface = exits[0].ndmsIface;
		}
		if (routeMode === 'tunnel' && viaMode === 'gateway' && !selectedExitGateway) {
			viaMode = 'transit';
		}
	}

	function initForm() {
		tab = 'main';
		busy = false;
		decoded = null;
		inviteInput = '';
		replaceInvite = '';

		if (isEdit && spoke) {
			step = 2;
			selectedSubnets = [...(spoke.localSubnets ?? [])];
			allowAdmin = spoke.allowRemoteAdmin;
			virtualSubnet = spoke.virtualSubnet || '';
			useVirtual = Boolean(spoke.virtualSubnet);
			routeMode = spoke.viaExitIface ? 'tunnel' : 'direct';
			viaExitIface = spoke.viaExitIface || '';
			viaMode = spoke.viaExitIface
				? normalizeViaMode(spoke.viaMode, Boolean(spoke.endpointOverride))
				: 'gateway';
			endpointOverride = viaMode === 'custom' ? (spoke.endpointOverride || '') : '';
		} else {
			step = 1;
			selectedSubnets = [];
			allowAdmin = true;
			useVirtual = false;
			virtualSubnet = '';
			routeMode = 'direct';
			viaExitIface = '';
			viaMode = 'gateway';
			endpointOverride = '';
		}
	}

	let wasOpen = false;
	$effect(() => {
		const isOpen = open;
		if (isOpen && !wasOpen) {
			untrack(() => {
				initForm();
				if (isEdit) {
					void loadExitsForEdit();
				}
			});
		}
		wasOpen = isOpen;
	});

	async function handleDecodeInvite() {
		if (!inviteInput.trim() || busy) return;
		busy = true;
		try {
			const res = await api.hubDecodeInvite(inviteInput.trim());
			decoded = res;
			selectedSubnets = [...(res.suggestedSubnets ?? [])];
			virtualSubnet = res.suggestedVirtualSubnet || '';
			useVirtual = Boolean(res.conflictingCidrs?.length && res.suggestedVirtualSubnet);
			endpointOverride = '';
			if (res.availableExits && res.availableExits.length > 0 && !viaExitIface) {
				viaExitIface = res.availableExits[0].ndmsIface;
				viaMode = defaultViaModeForExit(res.availableExits[0]);
			} else {
				viaMode = 'gateway';
			}
			tab = 'main';
			step = 2;
		} catch (err) {
			decoded = null;
			app.notifyError(getErrorMessage(err));
		} finally {
			busy = false;
		}
	}

	async function handleSubmit(e: SubmitEvent) {
		e.preventDefault();
		if (busy) return;
		busy = true;
		try {
			const selectedExit = availableExits.find((x) => x.ndmsIface === viaExitIface);
			if (isEdit) {
				const next = await api.hubUpdateSpoke({
					...(replaceInvite.trim() ? { invite: replaceInvite.trim() } : {}),
					localSubnets: selectedSubnets,
					hasLocalSubnets: true,
					allowRemoteAdmin: allowAdmin,
					virtualSubnet: useVirtual ? virtualSubnet.trim() : '',
					viaExitIface: routeMode === 'tunnel' ? viaExitIface : '',
					viaExitName: routeMode === 'tunnel' ? (selectedExit?.name ?? '') : '',
					viaMode: routeMode === 'tunnel' ? viaMode : '',
					endpointOverride: routeMode === 'tunnel' && viaMode === 'custom' ? endpointOverride.trim() : ''
				});
				hubStore.setStatus(next);
				open = false;
				app.notifySuccess(replaceInvite.trim() ? 'Подключение и настройки узла обновлены' : 'Настройки узла обновлены');
			} else {
				const next = await api.hubConnectSpoke({
					invite: inviteInput.trim(),
					localSubnets: selectedSubnets,
					allowRemoteAdmin: allowAdmin,
					virtualSubnet: useVirtual && virtualSubnet.trim() ? virtualSubnet.trim() : undefined,
					viaExitIface: routeMode === 'tunnel' ? viaExitIface : undefined,
					viaExitName: routeMode === 'tunnel' ? selectedExit?.name : undefined,
					viaMode: routeMode === 'tunnel' ? viaMode : undefined,
					endpointOverride: routeMode === 'tunnel' && viaMode === 'custom' ? endpointOverride.trim() : undefined
				});
				hubStore.setStatus(next);
				open = false;
				app.notifySuccess('Роутер подключён к Хабу');
				void app.refreshComponents();
			}
		} catch (err) {
			app.notifyError(getErrorMessage(err));
		} finally {
			busy = false;
		}
	}
</script>

<Modal
	bind:open
	title={isEdit ? 'Настройки подключения' : 'Подключиться к хабу'}
	width={isEdit ? '560px' : '600px'}
	top={true}
>
	{#snippet headerExtra()}
		{#if isEdit && spoke}
			<span class="kl-proto-tag">{isAscActive(spoke.asc) ? 'AmneziaWG' : 'WireGuard'}</span>
		{/if}
	{/snippet}

	{#snippet subheader()}
		{#if !isEdit}
			<div class="kl-stepper" aria-label="Шаги подключения">
				<span class="kl-step" class:is-active={step === 1} class:is-done={step === 2}>
					<span class="kl-step-num">1</span>
					<span>Ссылка</span>
				</span>
				<span class="kl-step-line"></span>
				<span class="kl-step" class:is-active={step === 2}>
					<span class="kl-step-num">2</span>
					<span>Параметры</span>
				</span>
			</div>
		{/if}

		{#if step === 2 && (isEdit || decoded)}
			<div class="kl-tablist px-5 !mb-0" role="tablist" aria-label="Разделы настройки подключения">
				<button type="button" role="tab" class="kl-tab" aria-selected={tab === 'main'} aria-controls="sp-panel-main" onclick={() => (tab = 'main')}>
					{isEdit ? 'Подсети и доступ' : 'Основные'}
				</button>
				<button type="button" role="tab" class="kl-tab" aria-selected={tab === 'net'} aria-controls="sp-panel-net" onclick={() => (tab = 'net')}>
					{isEdit ? 'Подключение' : 'Сеть и транспорт'}
				</button>
			</div>
		{/if}
	{/snippet}

	{#if !isEdit && (step === 1 || !decoded)}
		<div class="p-5 flex flex-col gap-3">
			<div class="flex flex-col gap-1.5">
				<label for="inviteBox" class="kl-label">Ссылка-приглашение (<code class="mono">klhub://…</code>)</label>
				<textarea
					id="inviteBox"
					class="kl-input mono"
					rows="3"
					placeholder="Вставьте ссылку klhub://..."
					bind:value={inviteInput}
				></textarea>
				<span class="kl-hint">Скопируйте ссылку узла, созданного на главном роутере.</span>
			</div>
			<div class="flex justify-between items-center pt-2 border-t border-border">
				<button type="button" class="kl-btn" onclick={() => (open = false)}>Отмена</button>
				<button type="button" class="kl-btn kl-btn-primary" disabled={busy || !inviteInput.trim()} onclick={() => void handleDecodeInvite()}>
					{busy ? 'Проверка…' : 'Далее →'}
				</button>
			</div>
		</div>
	{:else}
		<form class="kl-dialog-form" onsubmit={handleSubmit}>
			<div class="kl-dialog-body">
				{#if tab === 'main'}
					<div id="sp-panel-main" role="tabpanel" class="flex flex-col gap-3.5">
						{#if !isEdit && decoded}
							<div class="px-3.5 py-2.5 rounded-lg border border-accent-border bg-accent-soft flex flex-col gap-2">
								<div class="flex items-center justify-between gap-3">
									<div class="min-w-0">
										<div class="font-semibold text-[14px] truncate">{decoded.invite.hubName}</div>
										<div class="mono text-[12px] truncate text-muted">
											{decoded.invite.host}:{decoded.invite.port} · {isAscActive(decoded.invite.asc) ? 'AmneziaWG' : 'WireGuard'}
										</div>
									</div>
									<button type="button" class="kl-btn kl-btn-sm shrink-0" onclick={() => (step = 1)}>Изменить</button>
								</div>
								<div class="flex items-start sm:items-center justify-between gap-3 pt-2 border-t border-accent-border text-[12.5px]">
									<div>
										<span class="text-muted block sm:inline">Мой IP в хабе:</span>
										<strong class="mono block sm:inline sm:ml-1">{decoded.invite.nodeTunIp}</strong>
									</div>
									<div class="text-right">
										<span class="text-muted block sm:inline">Режим доступа:</span>
										<strong class="block sm:inline sm:ml-1 whitespace-nowrap">{profileLabel(decoded.invite.profile)}</strong>
									</div>
								</div>
							</div>
						{/if}

						<FormSection title={isEdit ? 'Домашняя сеть этого роутера' : 'Домашняя сеть и доступ'}>
							{#snippet action()}
								{#if isEdit}
									<InfoTip text="Выбранные сегменты будут доступны со стороны Хаба. Если подсеть совпадает с Хабом, используется виртуальная подсеть 1:1." />
								{/if}
							{/snippet}

							{#if !isEdit && decoded?.conflictingCidrs && decoded.conflictingCidrs.length > 0}
								<div class="kl-callout-warn flex flex-col gap-2.5">
									<div class="flex flex-col sm:flex-row sm:items-center items-start gap-1.5 sm:gap-2 text-[13px] leading-snug">
										<span class="kl-badge kl-badge-warn shrink-0">Совпадают адреса</span>
										<span><code class="mono">{decoded.conflictingCidrs.join(', ')}</code> совпадает с сетью хаба.</span>
									</div>
									{#if decoded.suggestedVirtualSubnet}
										<div class="pt-2 border-t flex flex-col gap-1" style="border-color: color-mix(in srgb, var(--warn) 25%, transparent);">
											<label class="flex items-center justify-between gap-3 cursor-pointer">
												<span class="text-[13px] font-medium">
													Автоматически развести адреса (<code class="mono">{virtualSubnet}</code>)
												</span>
												<input type="checkbox" switch bind:checked={useVirtual} />
											</label>
											<span class="text-[12px] leading-snug text-muted">
												Устройства этого роутера будут открываться из хаба по адресам <code class="mono">{virtualSubnet.replace(/\.0\/\d+$/, '.X')}</code>.
											</span>
										</div>
									{/if}
								</div>
							{/if}

							<div class="flex flex-col gap-2">
								{#if !isEdit}
									<div class="kl-label-row">
										<span class="kl-label">Домашняя сеть этого роутера</span>
										<InfoTip text="Выбранные сети будут автоматически переданы хабу после подключения." />
									</div>
								{/if}
								<div class="flex flex-col gap-2.5">
									{#each localSubnets as sub (sub.cidr)}
										{@const isConflict = conflictCidrs.includes(sub.cidr)}
										{@const mappedVirt = isConflict && useVirtual && Boolean(virtualSubnet)}
										<label class="flex items-start gap-2.5 text-sm px-3 py-2 rounded-md border border-border cursor-pointer min-w-0">
											<input
												type="checkbox"
												class="mt-0.5"
												disabled={isConflict}
												checked={mappedVirt ? true : selectedSubnets.includes(sub.cidr)}
												onchange={() => (selectedSubnets = toggleSubnet(selectedSubnets, sub.cidr))}
											/>
											<div class="flex flex-col gap-1 min-w-0 flex-1">
												<span class="font-medium leading-tight truncate">{sub.description?.trim() || sub.name}</span>
												<div class="flex flex-wrap items-center gap-1.5">
													<code class="mono text-[12.5px] text-muted">{sub.cidr}</code>
													{#if mappedVirt}
														<span class="kl-badge kl-badge-ok mono">→ {virtualSubnet}</span>
													{:else if isConflict}
														<span class="kl-badge kl-badge-warn">Конфликт</span>
													{/if}
												</div>
											</div>
										</label>
									{/each}
								</div>
							</div>

							{#if isEdit}
								<div class="flex flex-col gap-2.5 pt-2 border-t border-border">
									<label class="flex items-center justify-between gap-3 cursor-pointer">
										<span class="inline-flex items-center gap-1.5 text-[14px]">
											<span>Автоматически развести адреса</span>
											<InfoTip text="Включается при совпадении домашней сети с хабом (например 10.100.2.0/24): устройства будут открываться по адресам 10.100.2.X." />
										</span>
										<input
											type="checkbox"
											switch
											checked={useVirtual}
											onchange={(e) => {
												useVirtual = e.currentTarget.checked;
												if (useVirtual && !virtualSubnet.trim()) {
													virtualSubnet = '10.100.2.0/24';
												}
											}}
										/>
									</label>
									{#if useVirtual}
										<input id="editSpokeVirt" class="kl-input mono" type="text" placeholder="10.100.2.0/24" bind:value={virtualSubnet} />
									{/if}
								</div>
							{/if}

							<div class="flex items-center justify-between gap-3 pt-2 border-t border-border">
								<div>
									<div class="text-[14px] font-medium">Удалённое управление</div>
									<div class="text-[12px] text-muted">Доступ к keenloom, Keenetic, SSH и Telnet со стороны хаба и других узлов</div>
								</div>
								<input type="checkbox" switch bind:checked={allowAdmin} aria-label="Удалённое управление" />
							</div>
						</FormSection>
					</div>
				{:else}
					<div id="sp-panel-net" role="tabpanel" class="flex flex-col gap-3.5">
						<FormSection title="Способ подключения">
							{#snippet action()}
								<InfoTip text={ROUTE_MODE_TIP} />
							{/snippet}

							<select class="kl-select" bind:value={routeMode} onchange={handleRouteModeChange}>
								<option value="direct">
									{isEdit && spoke ? `Напрямую (${spoke.hubHost}:${spoke.port})` : 'Напрямую (по умолчанию)'}
								</option>
								<option value="tunnel" disabled={isEdit && availableExits.length === 0}>
									Через туннель{isEdit && availableExits.length === 0 ? ' — нет активных туннелей' : ''}
								</option>
							</select>

							{#if routeMode === 'tunnel'}
								<div class="grid grid-cols-1 sm:grid-cols-2 gap-3 pt-1">
									<div class="flex flex-col gap-1.5">
										<label for="spokeViaExit" class="kl-label">Туннель</label>
										{#if availableExits.length > 0 || savedViaMissing}
											<select id="spokeViaExit" class="kl-select" bind:value={viaExitIface} onchange={handleExitChange} required>
												{#if savedViaMissing && spoke?.viaExitIface}
													<option value={spoke.viaExitIface}>
														{spoke.viaExitName ? `${spoke.viaExitName} (${spoke.viaExitIface})` : spoke.viaExitIface}
													</option>
												{/if}
												{#if keenloomExits.length > 0 && ndmsExits.length > 0}
													<optgroup label="Keenloom">
														{#each keenloomExits as ex (ex.ndmsIface)}
															<option value={ex.ndmsIface}>{ex.name} ({ex.ndmsIface})</option>
														{/each}
													</optgroup>
													<optgroup label="Другие туннели Keenetic">
														{#each ndmsExits as ex (ex.ndmsIface)}
															<option value={ex.ndmsIface}>{ex.name} ({ex.ndmsIface})</option>
														{/each}
													</optgroup>
												{:else}
													{#each availableExits as ex (ex.ndmsIface)}
														<option value={ex.ndmsIface}>{ex.name} ({ex.ndmsIface})</option>
													{/each}
												{/if}
											</select>
										{:else}
											<input id="spokeViaExit" class="kl-input mono" type="text" placeholder="OpkgTun5" bind:value={viaExitIface} required />
										{/if}
									</div>
									<FormField for="spokeViaMode" label="Куда ведёт туннель" hint={VIA_TARGET_TIP}>
										<select id="spokeViaMode" class="kl-select" bind:value={viaMode}>
											<option value="gateway" disabled={!selectedExitGateway}>
												На роутер-хаб{selectedExitGateway ? ` (${selectedExitGateway})` : ''}
											</option>
											<option value="transit">
												На другой сервер / VPS{hubHost ? ` (${hubHost})` : ''}
											</option>
											<option value="custom">Другой IP (вручную)…</option>
										</select>
									</FormField>
								</div>

								{#if selectedExit?.kind === 'proxy'}
									<span class="kl-hint">
										Для подключения Proxy нужен протокол SOCKS5 с поддержкой UDP — через HTTP-прокси WireGuard не подключится.
									</span>
								{/if}

								{#if viaMode === 'custom'}
									<div class="flex flex-col gap-1.5 pt-1">
										<label for="spokeEpOv" class="kl-label">IP-адрес хаба в туннеле</label>
										<input
											id="spokeEpOv"
											class="kl-input mono"
											type="text"
											placeholder="192.168.10.1"
											bind:value={endpointOverride}
											required
										/>
										<span class="kl-hint">Укажите IP, доступный через выбранный туннель (не должен совпадать с локальной сетью этого роутера).</span>
									</div>
								{/if}
							{/if}

							{#if isEdit && spoke}
								<div class="grid grid-cols-2 gap-3 pt-1">
									<div class="p-3 rounded-lg border border-border bg-subpanel">
										<div class="text-[12px] text-muted">Интерфейс NDMS</div>
										<div class="mono font-semibold mt-0.5">{spoke.ndmsIface || '—'}</div>
									</div>
									<div class="p-3 rounded-lg border border-border bg-subpanel">
										<div class="text-[12px] text-muted">IP в туннеле</div>
										<div class="mono font-semibold mt-0.5">{spoke.nodeTunIp}</div>
									</div>
								</div>
							{/if}
						</FormSection>

						{#if isEdit}
							<details class="kl-compact-import">
								<summary>
									<span>↻ Заменить параметры из новой ссылки</span>
									<InfoTip text="Применит новую ссылку с хаба (порт, режим WG/AWG или адрес), сохранив домашние сети, разведение адресов и маршрут через туннель." />
								</summary>
								<div class="kl-compact-import-body">
									<input
										id="editSpokeInviteInput"
										class="kl-input mono flex-1 min-w-0"
										type="text"
										placeholder="klhub://..."
										bind:value={replaceInvite}
									/>
								</div>
							</details>
						{/if}
					</div>
				{/if}
			</div>

			<div class="kl-dialog-footer">
				{#if isEdit}
					<button type="button" class="kl-btn" onclick={() => (open = false)}>Отмена</button>
				{:else}
					<button type="button" class="kl-btn" onclick={() => (step = 1)}>← Назад</button>
				{/if}
				<button type="submit" class="kl-btn kl-btn-primary" disabled={busy}>
					{#if busy}
						{isEdit ? 'Сохранение…' : 'Подключение…'}
					{:else}
						{isEdit ? 'Сохранить' : 'Подключиться'}
					{/if}
				</button>
			</div>
		</form>
	{/if}
</Modal>
