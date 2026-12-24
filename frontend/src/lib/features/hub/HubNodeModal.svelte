<script lang="ts">
	import FormField from '$lib/components/patterns/FormField.svelte';
	import { tick, untrack } from 'svelte';
	import {
		api,
		type HubClientScope,
		type HubNodeKind,
		type HubNodeProfile,
		type NodeService,
		type HubNodeView
	} from '$lib/api';
	import { app } from '$lib/app.svelte';
	import Modal from '$lib/components/ui/Modal.svelte';
	import { getErrorMessage } from '$lib/utils/errors';
	import HubServicesEditor from './HubServicesEditor.svelte';
	import { detectedModel, ipv4, serviceLink } from './services';
	import { PROFILE_TIP } from './asc';

	const KIND_TIP = [
		'Роутер с Keenloom — автоматическая синхронизация подсетей, маршрутов и 24-часовой статус по ссылке klhub://.',
		'Телефон или ПК — выдача QR-кода и файла .conf для приложения WireGuard или AmneziaWG.',
		'Роутер без Entware — файл .conf и команды CLI для Keenetic, OpenWrt или MikroTik без установки Keenloom.'
	].join('\n');

	const CLIENT_SCOPE_TIP = [
		'Только домашняя сеть Хаба — доступ к роутеру Хаба и устройствам в его локальной сети.',
		'Вся сеть Хаба — доступ к домашней сети Хаба и ко всем подключённым удалённым узлам.',
		'Весь интернет через Хаб — весь трафик устройства пойдёт через интернет Хаба, плюс доступ ко всей сети Хаба.'
	].join('\n');

	/**
	 * Единая модалка добавления и редактирования узла / устройства на Хабе.
	 */
	let {
		open = $bindable(false),
		node = null,
		initialTab = 0,
		addOnOpen = false,
		editServiceIndex = null,
		allowSpokeToSpoke = false,
		onCreated,
		onSaved
	}: {
		open: boolean;
		/** `null` = добавление нового узла или устройства. */
		node: HubNodeView | null;
		initialTab?: 0 | 1;
		addOnOpen?: boolean;
		editServiceIndex?: number | null;
		allowSpokeToSpoke: boolean;
		onCreated: (res: { node: HubNodeView; invite: string }) => Promise<void> | void;
		onSaved: () => Promise<void> | void;
	} = $props();

	const isEdit = $derived(node !== null);

	let kind = $state<HubNodeKind>('keenloom');
	let name = $state('');
	let modelOverride = $state('');
	let profile = $state<HubNodeProfile>('bidirectional');
	let clientScope = $state<HubClientScope>('hub_lan');
	let clientDns = $state('');
	let portalAccess = $state(true);
	let portalAdminLinks = $state(true);
	let manualSubnetsText = $state('');
	let customPubKey = $state('');
	let allowS2S = $state(false);
	let virtualSubnet = $state('');
	let saving = $state(false);
	let services = $state<NodeService[]>([]);
	let tab = $state(0);
	let editing = $state<NodeService | null>(null);
	let form: HTMLFormElement;
	let servicesEditor = $state<HubServicesEditor | undefined>(undefined);

	const isDevice = $derived(kind === 'device');
	const isManualRouter = $derived(kind === 'manual_router');
	const showLinksTab = $derived(!isDevice);

	const previewNode = $derived<HubNodeView | null>(
		node ? { ...node, profile, virtualSubnet: virtualSubnet.trim() } : null
	);

	function parseSubnetsInput(raw: string): string[] {
		return raw
			.split(/[\s,;]+/)
			.map((s) => s.trim())
			.filter(Boolean);
	}

	function normalizeNodeKind(k?: string): HubNodeKind {
		if (k === 'device' || k === 'manual_router') return k;
		return 'keenloom';
	}

	function normalizeScope(s?: string): HubClientScope {
		if (s === 'all_hub' || s === 'internet') return s;
		return 'hub_lan';
	}

	function switchTab(event: KeyboardEvent) {
		if (!['ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(event.key)) return;
		event.preventDefault();
		tab = event.key === 'Home' ? 0 : event.key === 'End' ? 1 : 1 - tab;
		document.getElementById(`node-tab-${tab}`)?.focus();
	}

	let wasOpen = false;
	$effect(() => {
		const isOpen = open;
		if (isOpen && !wasOpen) {
			untrack(() => {
				saving = false;
				editing = null;
				const sourceServices = node?.services ?? [];
				services = sourceServices.map((service) => ({ ...service, ip: service.ip ?? '' }));
				editing =
					editServiceIndex !== null && editServiceIndex >= 0 && editServiceIndex < services.length
						? services[editServiceIndex]
						: null;
				if (node) {
					kind = normalizeNodeKind(node.kind);
					name = node.name;
					modelOverride = node.modelOverride ?? '';
					profile =
						node.profile === 'admin_only' || node.profile === 'hub_to_spoke' || node.profile === 'bidirectional'
							? node.profile
							: 'admin_only';
					clientScope = normalizeScope(node.clientScope);
					clientDns = node.clientDns ?? '';
					portalAccess = node.portalAccess ?? true;
					portalAdminLinks = node.portalAdminLinks ?? true;
					manualSubnetsText = (node.approvedSubnets ?? []).join(', ');
					customPubKey = '';
					allowS2S = node.allowSpokeToSpoke;
					virtualSubnet = node.virtualSubnet || '';
					tab = kind === 'device' ? 0 : initialTab;
				} else {
					kind = 'keenloom';
					name = '';
					modelOverride = '';
					profile = 'bidirectional';
					clientScope = 'hub_lan';
					clientDns = '';
					portalAccess = true;
					portalAdminLinks = true;
					manualSubnetsText = '';
					customPubKey = '';
					allowS2S = allowSpokeToSpoke;
					virtualSubnet = '';
					tab = initialTab;
				}
				if (addOnOpen && kind !== 'device') {
					void tick().then(() => servicesEditor?.addService());
				}
			});
		}
		wasOpen = isOpen;
	});

	$effect(() => {
		if (isDevice && tab !== 0) {
			tab = 0;
		}
	});

	async function handleSubmit(e: SubmitEvent) {
		e.preventDefault();
		if (saving) return;
		if (!isDevice) {
			for (const input of form.querySelectorAll<HTMLInputElement>('[data-service] input[inputmode="decimal"]')) {
				const ip = input.value.trim();
				input.setCustomValidity(ip && ipv4(ip) === null ? 'Введите IP устройства, например 192.168.1.80' : '');
			}
			for (const input of form.querySelectorAll<HTMLInputElement>('[data-target]')) {
				const target = input.value.trim();
				const link = target && previewNode ? serviceLink(previewNode, { name: '', port: 0, target }) : null;
				input.setCustomValidity(link?.error ?? '');
			}
		}
		const invalid = form.querySelector<HTMLInputElement>('input:invalid');
		if (invalid) {
			const row = invalid.closest<HTMLElement>('[data-service]');
			tab = row ? 1 : 0;
			if (row) editing = services[Number(row.dataset.service)];
			await tick();
			invalid.reportValidity();
			return;
		}
		const cleanedServices = isDevice
			? []
			: services.map((s) => ({
					...s,
					name: s.name.trim(),
					ip: s.ip?.trim() || undefined,
					target: s.target?.trim() || undefined,
					icon: s.icon && s.icon !== 'Ссылка' ? s.icon : undefined
				}));
		const manualSubnets = isManualRouter ? parseSubnetsInput(manualSubnetsText) : undefined;
		saving = true;
		try {
			if (node) {
				const payload: Record<string, unknown> = {
					name: name.trim() !== node.name ? name.trim() : undefined
				};
				if (isDevice) {
					if (clientScope !== normalizeScope(node.clientScope)) payload.clientScope = clientScope;
					if (clientDns.trim() !== (node.clientDns ?? '')) payload.clientDns = clientDns.trim();
					if (portalAccess !== (node.portalAccess ?? true)) payload.portalAccess = portalAccess;
					if (portalAdminLinks !== (node.portalAdminLinks ?? true)) payload.portalAdminLinks = portalAdminLinks;
				} else {
					payload.services = cleanedServices;
					if (modelOverride.trim() !== (node.modelOverride ?? '')) payload.modelOverride = modelOverride.trim();
					if (profile !== node.profile) payload.profile = profile;
					if (allowS2S !== node.allowSpokeToSpoke) payload.allowSpokeToSpoke = allowS2S;
					if (!isManualRouter && virtualSubnet.trim() !== (node.virtualSubnet ?? '')) {
						payload.virtualSubnet = virtualSubnet.trim();
					}
					if (isManualRouter && manualSubnets) {
						payload.approvedSubnets = manualSubnets;
						payload.hasApproved = true;
					}
				}
				await api.hubUpdateNode(node.id, payload);
				open = false;
				app.notifySuccess(isDevice ? 'Настройки устройства сохранены' : 'Настройки узла сохранены');
				await onSaved();
			} else {
				const res = await api.hubAddNode({
					name: name.trim(),
					kind,
					...(isDevice
						? {
								clientScope,
								...(clientDns.trim() ? { clientDns: clientDns.trim() } : {}),
								portalAccess,
								portalAdminLinks
							}
						: {
								...(modelOverride.trim() ? { modelOverride: modelOverride.trim() } : {}),
								services: cleanedServices,
								profile,
								allowSpokeToSpoke: allowS2S,
								...(isManualRouter && manualSubnets?.length ? { approvedSubnets: manualSubnets } : {})
							}),
					...(!isEdit && kind !== 'keenloom' && customPubKey.trim() ? { wgPublicKey: customPubKey.trim() } : {})
				});
				open = false;
				app.notifySuccess(
					isDevice ? `Устройство «${res.node.name}» добавлено` : `Узел «${res.node.name}» добавлен`
				);
				await onCreated(res);
			}
		} catch (err) {
			app.notifyError(getErrorMessage(err));
		} finally {
			saving = false;
		}
	}

	const modalTitle = $derived(
		isEdit
			? isDevice
				? 'Настройки устройства'
				: 'Настройки узла'
			: isDevice
				? 'Добавить устройство'
				: 'Добавить узел'
	);

	const submitLabel = $derived(
		saving
			? 'Сохранение…'
			: isEdit
				? 'Сохранить'
				: isDevice
					? 'Создать и получить QR / .conf'
					: isManualRouter
						? 'Создать и получить .conf'
						: 'Создать и получить ссылку'
	);
</script>

<Modal bind:open title={modalTitle} subtitle={node?.name ?? ''} width="540px">
	{#snippet subheader()}
		{#if showLinksTab}
			<div class="kl-tablist px-5 !mb-0" role="tablist" aria-label="Настройки узла">
				{#each ['Общее', 'Ссылки'] as label, i}
					<button
						type="button"
						class="kl-tab"
						role="tab"
						id="node-tab-{i}"
						aria-selected={tab === i}
						aria-controls="node-panel-{i}"
						tabindex={tab === i ? 0 : -1}
						onclick={() => (tab = i)}
						onkeydown={switchTab}
					>
						{label}
						{#if i === 1 && services.length}<span class="kl-tab-count tabular">{services.length}</span>{/if}
					</button>
				{/each}
			</div>
		{/if}
	{/snippet}

	<form bind:this={form} novalidate class="kl-dialog-form" onsubmit={handleSubmit}>
		<div class="kl-dialog-body">
			<div role="tabpanel" id="node-panel-0" aria-labelledby="node-tab-0" hidden={tab !== 0}>
				<div class="flex flex-col gap-4">
					{#if !isEdit}
						<FormField for="hubNodeKind" label="Что подключаем" hint={KIND_TIP}>
							<select id="hubNodeKind" class="kl-select" bind:value={kind}>
								<option value="keenloom">Роутер с Keenloom (ссылка klhub://)</option>
								<option value="device">Телефон или ПК (QR-код и .conf)</option>
								<option value="manual_router">Роутер без Entware (.conf и CLI)</option>
							</select>
						</FormField>
					{/if}

					<label class="flex flex-col gap-1.5 kl-label">
						{isDevice ? 'Название устройства' : 'Имя узла'}
						<input
							class="kl-input"
							type="text"
							placeholder={isDevice ? 'Телефон Ивана' : isManualRouter ? 'Дача (Keenetic)' : 'Роутер-2'}
							bind:value={name}
							required
						/>
					</label>

					{#if isDevice}
						<FormField for="hubClientScope" label="Доступ устройства" hint={CLIENT_SCOPE_TIP}>
							<select id="hubClientScope" class="kl-select" bind:value={clientScope}>
								<option value="hub_lan">Только домашняя сеть Хаба</option>
								<option value="all_hub">Вся сеть Хаба (Хаб и узлы)</option>
								<option value="internet">Весь интернет через Хаб</option>
							</select>
						</FormField>

						<FormField
							for="hubClientDns"
							label="DNS-сервер (необязательно)"
							hint="По умолчанию подставляется туннельный IP Хаба — через него работает локальное имя (например hub.lan) и DNS роутера. При необходимости укажите свой IPv4 DNS."
						>
							<input
								id="hubClientDns"
								class="kl-input mono"
								type="text"
								inputmode="decimal"
								placeholder="По умолчанию — DNS Хаба"
								bind:value={clientDns}
							/>
						</FormField>

						<label class="flex items-center justify-between gap-3 pt-2 border-t border-border cursor-pointer">
							<div>
								<div class="text-[14px] font-medium">Портал «Моя сеть и Ссылки» без пароля</div>
								<div class="text-[12px] text-muted">Разрешить этому устройству открывать /portal только для просмотра по ключу WireGuard</div>
							</div>
							<input type="checkbox" switch bind:checked={portalAccess} aria-label="Доступ к порталу без пароля" />
						</label>

						{#if portalAccess}
							<label class="flex items-center justify-between gap-3 cursor-pointer">
								<div>
									<div class="text-[14px] font-medium">Показывать кнопки панелей роутеров</div>
									<div class="text-[12px] text-muted">Кнопки быстрого перехода KL и OS на вкладке «Моя сеть» в портале</div>
								</div>
								<input type="checkbox" switch bind:checked={portalAdminLinks} aria-label="Показывать кнопки панелей роутеров" />
							</label>
						{/if}
					{:else}
						<label class="flex flex-col gap-1.5 kl-label">
							Модель роутера
							<input
								class="kl-input"
								type="text"
								maxlength="80"
								placeholder={isManualRouter
									? 'Например, Keenetic Hopper'
									: (node && detectedModel({ meta: node.meta })) || 'Определится при подключении'}
								bind:value={modelOverride}
							/>
							{#if !isManualRouter}
								<span class="text-[12px] font-normal text-muted">
									Оставьте поле пустым для автоматического определения модели.
								</span>
							{/if}
						</label>

						<FormField for="hubNodeProf" label="Доступ узла" hint={PROFILE_TIP}>
							<select id="hubNodeProf" class="kl-select" bind:value={profile}>
								<option value="admin_only">Только управление</option>
								<option value="hub_to_spoke">Только к узлу</option>
								<option value="bidirectional">Обмен сетями</option>
							</select>
						</FormField>

						{#if isManualRouter && profile !== 'admin_only'}
							<FormField
								for="hubManualSubnets"
								label="Домашние подсети роутера"
								hint="Укажите через запятую локальные подсети за этим роутером (например 192.168.2.0/24). Если подсеть совпадает с домашней сетью Хаба, смените её на одном из роутеров — устройства Хаба при этом всё равно будут доступны по виртуальной сети 10.100.1.0/24."
							>
								<input
									id="hubManualSubnets"
									class="kl-input mono"
									type="text"
									placeholder="192.168.2.0/24"
									bind:value={manualSubnetsText}
								/>
							</FormField>
						{/if}

						{#if isEdit && !isManualRouter && profile !== 'admin_only'}
							<FormField
								for="hubNodeVS"
								label="Разведение адресов (необязательно)"
								hint="Запасная сеть при совпадении домашних адресов (например 192.168.1.0/24): устройства узла будут открываться по адресам 10.100.2.X."
							>
								<input id="hubNodeVS" class="kl-input mono" type="text" placeholder="10.100.2.0/24" bind:value={virtualSubnet} />
							</FormField>
						{/if}

						{#if allowSpokeToSpoke && profile === 'bidirectional'}
							<label class="flex items-center justify-between gap-3 pt-2 border-t border-border cursor-pointer">
								<div>
									<div class="text-[14px] font-medium">Видеть другие узлы</div>
									<div class="text-[12px] text-muted">Разрешить обмен сетями с другими узлами хаба</div>
								</div>
								<input type="checkbox" switch bind:checked={allowS2S} aria-label="Видеть другие узлы" />
							</label>
						{/if}
					{/if}

					{#if !isEdit && kind !== 'keenloom'}
						<details class="kl-disclosure">
							<summary>Дополнительно: свой публичный ключ WireGuard</summary>
							<div class="pt-2">
								<label class="flex flex-col gap-1.5 kl-label">
									Публичный ключ (необязательно)
									<input
										class="kl-input mono"
										type="text"
										placeholder="Оставьте пустым для автогенерации ключей и QR-кода"
										bind:value={customPubKey}
									/>
								</label>
							</div>
						</details>
					{/if}
				</div>
			</div>

			{#if showLinksTab}
				<div role="tabpanel" id="node-panel-1" aria-labelledby="node-tab-1" hidden={tab !== 1}>
					<HubServicesEditor
						bind:this={servicesEditor}
						bind:services
						bind:editing
						{previewNode}
						hint="Для ссылки на роутер оставьте IP пустым. Для устройства в сети узла укажите домашний IP. Хаб сам подставит виртуальный адрес, если сети совпадают."
					/>
				</div>
			{/if}
		</div>
		<div class="kl-dialog-footer">
			<button type="button" class="kl-btn" onclick={() => (open = false)}>Отмена</button>
			<button type="submit" class="kl-btn kl-btn-primary" disabled={saving}>
				{submitLabel}
			</button>
		</div>
	</form>
</Modal>
