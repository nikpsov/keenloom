<script lang="ts">
	import FormField from '$lib/components/patterns/FormField.svelte';
	import ServiceIcon from './ServiceIcon.svelte';
	import { SERVICE_ICONS } from './icons';
	import { tick, untrack } from 'svelte';
	import { api, type HubNodeProfile, type NodeService, type HubNodeView } from '$lib/api';
	import { app } from '$lib/app.svelte';
	import Modal from '$lib/components/ui/Modal.svelte';
	import { getErrorMessage } from '$lib/utils/errors';
	import { ui } from '$lib/ui.svelte';
	import { detectedModel, ipv4, serviceLink } from './services';
	import { PROFILE_TIP } from './asc';

	/**
	 * Единая модалка добавления и редактирования узла на Хабе, а также ссылок самого Хаба.
	 */
	let {
		open = $bindable(false),
		node = null,
		hubLinks = null,
		initialTab = 0,
		addOnOpen = false,
		allowSpokeToSpoke = false,
		onCreated,
		onSaved
	}: {
		open: boolean;
		/** `null` = добавление нового узла (если не передан `hubLinks`). */
		node: HubNodeView | null;
		/** Редактирование ссылок самого Хаба («Дом»). */
		hubLinks?: { name: string; services: NodeService[]; tunnelIp: string } | null;
		initialTab?: 0 | 1;
		addOnOpen?: boolean;
		allowSpokeToSpoke: boolean;
		onCreated: (res: { node: HubNodeView; invite: string }) => Promise<void> | void;
		onSaved: () => Promise<void> | void;
	} = $props();

	const isHubLinks = $derived(hubLinks !== null);
	const isEdit = $derived(node !== null);

	let name = $state('');
	let modelOverride = $state('');
	let profile = $state<HubNodeProfile>('bidirectional');
	let allowS2S = $state(false);
	let virtualSubnet = $state('');
	let saving = $state(false);
	let services = $state<NodeService[]>([]);
	let tab = $state(0);
	let editing = $state<NodeService | null>(null);
	let pickerOpen = $state(false);
	let pickerTarget = $state<NodeService | null>(null);
	let form: HTMLFormElement;

	const previewNode = $derived<HubNodeView | null>(
		node
			? { ...node, profile, virtualSubnet: virtualSubnet.trim() }
			: hubLinks
				? {
						id: 'hub',
						name: hubLinks.name,
						enabled: true,
						online: true,
						transport: 'wg',
						tunnelIp: hubLinks.tunnelIp,
						profile: 'bidirectional',
						allowSpokeToSpoke: false
					}
				: null
	);

	function switchTab(event: KeyboardEvent) {
		if (isHubLinks || !['ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(event.key)) return;
		event.preventDefault();
		tab = event.key === 'Home' ? 0 : event.key === 'End' ? 1 : 1 - tab;
		form.querySelector<HTMLButtonElement>(`#node-tab-${tab}`)?.focus();
	}

	async function addService() {
		const next: NodeService = { name: '', port: 80, ip: '' };
		services.push(next);
		editing = next;
		await tick();
		form.querySelector<HTMLInputElement>(`#service-fields-${services.length - 1} input`)?.focus();
	}

	async function removeService(service: NodeService) {
		const ok = await ui.confirm({
			title: 'Удалить ссылку?',
			message: `Ссылка «${service.name || 'Новая ссылка'}» исчезнет после сохранения. Сама ссылка продолжит работать.`,
			confirmLabel: 'Удалить',
			danger: true
		});
		if (ok) {
			services = services.filter((item) => item !== service);
			if (editing === service) editing = null;
		}
	}

	function openIconPicker(service: NodeService) {
		pickerTarget = service;
		pickerOpen = true;
	}

	let wasOpen = false;
	$effect(() => {
		const isOpen = open;
		if (isOpen && !wasOpen) {
			untrack(() => {
				saving = false;
				pickerOpen = false;
				pickerTarget = null;
				tab = hubLinks ? 1 : initialTab;
				editing = null;
				const sourceServices = hubLinks?.services ?? node?.services ?? [];
				services = sourceServices.map((service) => ({ ...service, ip: service.ip ?? '' }));
				if (node) {
					name = node.name;
					modelOverride = node.modelOverride ?? '';
					profile =
						node.profile === 'admin_only' || node.profile === 'hub_to_spoke' || node.profile === 'bidirectional'
							? node.profile
							: 'admin_only';
					allowS2S = node.allowSpokeToSpoke;
					virtualSubnet = node.virtualSubnet || '';
				} else {
					name = '';
					modelOverride = '';
					profile = 'bidirectional';
					allowS2S = allowSpokeToSpoke;
					virtualSubnet = '';
				}
				if (addOnOpen) {
					void addService();
				}
			});
		}
		wasOpen = isOpen;
	});

	async function handleSubmit(e: SubmitEvent) {
		e.preventDefault();
		if (saving) return;
		for (const input of form.querySelectorAll<HTMLInputElement>('[data-service] input[inputmode="decimal"]')) {
			const ip = input.value.trim();
			input.setCustomValidity(ip && ipv4(ip) === null ? 'Введите IP устройства, например 192.168.1.80' : '');
		}
		for (const input of form.querySelectorAll<HTMLInputElement>('[data-target]')) {
			const target = input.value.trim();
			const link = target && previewNode ? serviceLink(previewNode, { name: '', port: 0, target }) : null;
			input.setCustomValidity(link?.error ?? '');
		}
		const invalid = form.querySelector<HTMLInputElement>('input:invalid');
		if (invalid) {
			const row = invalid.closest<HTMLElement>('[data-service]');
			tab = row || isHubLinks ? 1 : 0;
			if (row) editing = services[Number(row.dataset.service)];
			await tick();
			invalid.reportValidity();
			return;
		}
		const cleanedServices = services.map((s) => ({
			...s,
			name: s.name.trim(),
			ip: s.ip?.trim() || undefined,
			target: s.target?.trim() || undefined,
			icon: s.icon && s.icon !== 'Ссылка' ? s.icon : undefined
		}));
		saving = true;
		try {
			if (isHubLinks) {
				await api.hubUpdate({
					services: cleanedServices,
					hasServices: true
				});
				open = false;
				app.notifySuccess('Ссылки Хаба сохранены');
				await onSaved();
			} else if (node) {
				await api.hubUpdateNode(node.id, {
					services: cleanedServices,
					name: name.trim() !== node.name ? name.trim() : undefined,
					modelOverride: modelOverride.trim() !== (node.modelOverride ?? '') ? modelOverride.trim() : undefined,
					profile: profile !== node.profile ? profile : undefined,
					allowSpokeToSpoke: allowS2S !== node.allowSpokeToSpoke ? allowS2S : undefined,
					virtualSubnet: virtualSubnet.trim() !== (node.virtualSubnet ?? '') ? virtualSubnet.trim() : undefined
				});
				open = false;
				app.notifySuccess('Настройки узла сохранены');
				await onSaved();
			} else {
				const res = await api.hubAddNode({
					name: name.trim(),
					services: cleanedServices,
					profile,
					allowSpokeToSpoke: allowS2S
				});
				open = false;
				app.notifySuccess(`Узел «${res.node.name}» добавлен`);
				await onCreated(res);
			}
		} catch (err) {
			app.notifyError(getErrorMessage(err));
		} finally {
			saving = false;
		}
	}
</script>

<Modal
	bind:open
	title={isHubLinks ? 'Ссылки Хаба' : isEdit ? 'Настройки узла' : 'Добавить узел'}
	subtitle={hubLinks?.name ?? node?.name ?? ''}
	width="540px"
>
	<form bind:this={form} novalidate class="kl-dialog-form" onsubmit={handleSubmit}>
		<div class="kl-dialog-body">
			{#if !isHubLinks}
				<div class="kl-tablist shrink-0 mb-0" role="tablist" aria-label="Настройки узла">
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

			{#if !isHubLinks}
				<div role="tabpanel" id="node-panel-0" aria-labelledby="node-tab-0" hidden={tab !== 0}>
					<div class="flex flex-col gap-4">
						<label class="flex flex-col gap-1.5 kl-label">
							Имя узла
							<input class="kl-input" type="text" placeholder="Роутер-2" bind:value={name} required />
						</label>
						<label class="flex flex-col gap-1.5 kl-label">
							Модель роутера
							<input
								class="kl-input"
								type="text"
								maxlength="80"
								placeholder={(node && detectedModel({ meta: node.meta })) || 'Определится при подключении'}
								bind:value={modelOverride}
							/>
							<span class="text-[12px] font-normal text-muted">
								Оставьте поле пустым для автоматического определения модели.
							</span>
						</label>
						<FormField for="hubNodeProf" label="Доступ узла" hint={PROFILE_TIP}>
							<select id="hubNodeProf" class="kl-select" bind:value={profile}>
								<option value="admin_only">Только управление</option>
								<option value="hub_to_spoke">Только к узлу</option>
								<option value="bidirectional">Обмен сетями</option>
							</select>
						</FormField>
						{#if isEdit && profile !== 'admin_only'}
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
					</div>
				</div>
			{/if}

			<div role="tabpanel" id="node-panel-1" aria-labelledby="node-tab-1" hidden={!isHubLinks && tab !== 1}>
				<p class="text-sm text-muted mb-3">
					{isHubLinks
						? 'Для ссылки на сам роутер оставьте IP пустым. Для устройства в домашней сети укажите его локальный IP.'
						: 'Для ссылки на роутер оставьте IP пустым. Для устройства в сети узла укажите домашний IP. Хаб сам подставит виртуальный адрес, если сети совпадают.'}
				</p>
				<div class="flex flex-col">
					{#each services as service, i (service)}
						{@const link = previewNode ? serviceLink(previewNode, service) : null}
						{@const isExpanded = editing === service}
						<div class="border-t border-border py-2" data-service={i}>
							<button
								type="button"
								class="kl-link-row"
								aria-expanded={isExpanded}
								aria-controls="service-fields-{i}"
								onclick={() => (editing = isExpanded ? null : service)}
							>
								<span class="kl-link-icon"><ServiceIcon icon={service.icon} /></span>
								<span class="kl-link-text">
									<b>{service.name.trim() || 'Новая ссылка'}</b>
									<small>{link?.href ?? link?.copy ?? link?.error ?? `${service.ip || 'На роутере'}:${service.port ?? ''}`}</small>
								</span>
								<span class="kl-link-action">{isExpanded ? 'Свернуть' : 'Изменить'}</span>
							</button>
							<div hidden={!isExpanded} id="service-fields-{i}" class="kl-link-panel">
								<div class="kl-link-pair">
									<button
										type="button"
										class="kl-btn kl-icon-pick"
										title="Выбрать иконку"
										aria-label="Выбрать иконку"
										onclick={() => openIconPicker(service)}
									>
										<ServiceIcon icon={service.icon} />
									</button>
									<label class="kl-label flex flex-col gap-1.5 min-w-0">
										Название ссылки
										<input class="kl-input" required pattern=".*\S.*" placeholder="Камера" bind:value={service.name} />
									</label>
								</div>
								<div class="flex flex-wrap gap-2 mt-3">
									{#if !service.target?.trim()}
										<label class="kl-label flex flex-col gap-1 flex-1 basis-40 min-w-0">
											IP устройства
											<input class="kl-input" placeholder="На роутере" inputmode="decimal" bind:value={service.ip} />
										</label>
										<label class="kl-label flex flex-col gap-1 w-24">
											Порт
											<input class="kl-input" type="number" min="1" max="65535" required bind:value={service.port} />
										</label>
									{/if}
									<label class="kl-label flex flex-col gap-1 basis-full min-w-0">
										Свой адрес или команда
										<input class="kl-input" data-target placeholder="ssh://root@10.100.0.2:222" bind:value={service.target} />
										<span class="text-[12px] font-normal text-muted">
											Этот адрес заменит IP и порт. Для SSH нужна программа на вашем устройстве. Команду можно скопировать в терминал. Не вводите пароли.
										</span>
									</label>
								</div>
								<div class="flex justify-end mt-2.5">
									<button type="button" class="kl-btn kl-btn-sm is-danger" onclick={() => void removeService(service)}>
										Удалить ссылку
									</button>
								</div>
							</div>
						</div>
					{/each}
				</div>
				<button type="button" class="kl-btn kl-btn-sm mt-3" onclick={addService}>+ Добавить ссылку</button>
			</div>
		</div>
		<div class="kl-dialog-footer">
			<button type="button" class="kl-btn" onclick={() => (open = false)}>Отмена</button>
			<button type="submit" class="kl-btn kl-btn-primary" disabled={saving}>
				{saving ? 'Сохранение…' : isEdit || isHubLinks ? 'Сохранить' : 'Создать и получить ссылку'}
			</button>
		</div>
	</form>
</Modal>

<Modal bind:open={pickerOpen} title="Иконка ссылки" width="480px">
	<div class="kl-dialog-body kl-grid-icons">
		{#each SERVICE_ICONS as icon}
			<button
				type="button"
				aria-pressed={(pickerTarget?.icon || 'Ссылка') === icon}
				onclick={() => {
					if (pickerTarget) {
						pickerTarget.icon = icon === 'Ссылка' ? undefined : icon;
					}
					pickerOpen = false;
				}}
			>
				<ServiceIcon {icon} />
				{icon}
			</button>
		{/each}
	</div>
</Modal>

<style>
	.kl-link-row {
		display: flex;
		align-items: center;
		gap: 10px;
		width: 100%;
		padding: 4px 0;
		text-align: left;
		cursor: pointer;
	}
	.kl-link-icon {
		width: 32px;
		height: 32px;
		border-radius: var(--radius-md);
		background: var(--bg-subpanel);
		color: var(--text-muted);
		display: grid;
		place-items: center;
		flex: none;
	}
	.kl-link-text {
		flex: 1;
		min-width: 0;
		display: flex;
		flex-direction: column;
		gap: 2px;
	}
	.kl-link-text b {
		font-size: 14px;
		font-weight: 500;
		color: var(--text);
		overflow-wrap: anywhere;
	}
	.kl-link-text small {
		font-size: 12px;
		color: var(--text-muted);
		overflow-wrap: anywhere;
	}
	.kl-link-action {
		font-size: var(--fs-sub);
		color: var(--accent-nav);
		font-weight: 500;
		flex: none;
	}
	.kl-link-panel {
		margin-top: 10px;
		padding: 12px;
		background: var(--bg-subpanel);
		border-radius: var(--radius-md);
		border: 1px solid var(--border);
	}
	.kl-link-pair {
		display: grid;
		grid-template-columns: auto minmax(0, 1fr);
		align-items: end;
		gap: 12px;
	}
	.kl-icon-pick {
		width: 38px;
		height: 38px;
		padding: 0;
		justify-content: center;
		flex: none;
	}
	.kl-grid-icons {
		display: grid;
		grid-template-columns: repeat(auto-fit, minmax(78px, 1fr));
		gap: 8px;
	}
	.kl-grid-icons button {
		display: grid;
		justify-items: center;
		gap: 8px;
		padding: 12px 0;
		border: 1px solid var(--border);
		border-radius: var(--radius-md);
		font-size: 12px;
		cursor: pointer;
	}
	.kl-grid-icons button:hover,
	.kl-grid-icons button[aria-pressed='true'] {
		border-color: var(--accent);
		background: var(--accent-soft);
		color: var(--accent-nav);
	}
</style>
