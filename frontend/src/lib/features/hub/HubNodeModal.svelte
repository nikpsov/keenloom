<script lang="ts">
	import FormField from '$lib/components/patterns/FormField.svelte';
	import { tick, untrack } from 'svelte';
	import { api, type HubNodeProfile, type NodeService, type HubNodeView } from '$lib/api';
	import { app } from '$lib/app.svelte';
	import Modal from '$lib/components/ui/Modal.svelte';
	import { getErrorMessage } from '$lib/utils/errors';
	import HubServicesEditor from './HubServicesEditor.svelte';
	import { detectedModel, ipv4, serviceLink } from './services';
	import { PROFILE_TIP } from './asc';

	/**
	 * Единая модалка добавления и редактирования узла на Хабе.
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
		/** `null` = добавление нового узла. */
		node: HubNodeView | null;
		initialTab?: 0 | 1;
		addOnOpen?: boolean;
		editServiceIndex?: number | null;
		allowSpokeToSpoke: boolean;
		onCreated: (res: { node: HubNodeView; invite: string }) => Promise<void> | void;
		onSaved: () => Promise<void> | void;
	} = $props();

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
	let form: HTMLFormElement;
	let servicesEditor: HubServicesEditor | undefined;

	const previewNode = $derived<HubNodeView | null>(
		node ? { ...node, profile, virtualSubnet: virtualSubnet.trim() } : null
	);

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
				tab = initialTab;
				editing = null;
				const sourceServices = node?.services ?? [];
				services = sourceServices.map((service) => ({ ...service, ip: service.ip ?? '' }));
				editing =
					editServiceIndex !== null && editServiceIndex >= 0 && editServiceIndex < services.length
						? services[editServiceIndex]
						: null;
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
					void tick().then(() => servicesEditor?.addService());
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
			tab = row ? 1 : 0;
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
			if (node) {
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
					...(modelOverride.trim() ? { modelOverride: modelOverride.trim() } : {}),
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
	title={isEdit ? 'Настройки узла' : 'Добавить узел'}
	subtitle={node?.name ?? ''}
	width="540px"
>
	{#snippet subheader()}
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
	{/snippet}

	<form bind:this={form} novalidate class="kl-dialog-form" onsubmit={handleSubmit}>
		<div class="kl-dialog-body">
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

			<div role="tabpanel" id="node-panel-1" aria-labelledby="node-tab-1" hidden={tab !== 1}>
				<HubServicesEditor
					bind:this={servicesEditor}
					bind:services
					bind:editing
					{previewNode}
					hint="Для ссылки на роутер оставьте IP пустым. Для устройства в сети узла укажите домашний IP. Хаб сам подставит виртуальный адрес, если сети совпадают."
				/>
			</div>
		</div>
		<div class="kl-dialog-footer">
			<button type="button" class="kl-btn" onclick={() => (open = false)}>Отмена</button>
			<button type="submit" class="kl-btn kl-btn-primary" disabled={saving}>
				{saving ? 'Сохранение…' : isEdit ? 'Сохранить' : 'Создать и получить ссылку'}
			</button>
		</div>
	</form>
</Modal>
