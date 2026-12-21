<script lang="ts">
	import FormField from '$lib/components/patterns/FormField.svelte';
	import Icon from '$lib/components/ui/Icon.svelte';
	import { tick, untrack } from 'svelte';
	import { api, type HubNodeProfile, type NodeService, type HubNodeView } from '$lib/api';
	import { app } from '$lib/app.svelte';
	import Modal from '$lib/components/ui/Modal.svelte';
	import { getErrorMessage } from '$lib/utils/errors';
	import MoreMenu from '$lib/components/ui/MoreMenu.svelte';
	import { ui } from '$lib/ui.svelte';
	import { ipv4, serviceLink } from './services';
	import { PROFILE_TIP } from './asc';

	/**
	 * Единая модалка добавления и редактирования узла на Хабе.
	 */
	let {
		open = $bindable(false),
		node = null,
		serviceIndex = -1,
		allowSpokeToSpoke = false,
		onCreated,
		onSaved
	}: {
		open: boolean;
		/** `null` = добавление нового узла, объект `HubNodeView` = редактирование. */
		node: HubNodeView | null;
		serviceIndex?: number;
		allowSpokeToSpoke: boolean;
		onCreated: (res: { node: HubNodeView; invite: string }) => Promise<void> | void;
		onSaved: () => Promise<void> | void;
	} = $props();

	const isEdit = $derived(node !== null);

	let name = $state('');
	let profile = $state<HubNodeProfile>('bidirectional');
	let allowS2S = $state(false);
	let virtualSubnet = $state('');
	let saving = $state(false);
	let services = $state<NodeService[]>([]);
	let tab = $state(0);
	let editing = $state<NodeService | null>(null);
	let form: HTMLFormElement;

	function switchTab(event: KeyboardEvent) {
		if (!['ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(event.key)) return;
		event.preventDefault();
		tab = event.key === 'Home' ? 0 : event.key === 'End' ? 1 : 1 - tab;
		form.querySelector<HTMLButtonElement>(`#node-tab-${tab}`)?.focus();
	}

	async function addService() {
		services.push({ name: '', port: 80, ip: '' });
		editing = services[services.length - 1];
		await tick();
		form.querySelector<HTMLInputElement>(`#service-fields-${services.length - 1} input`)?.focus();
	}

	async function removeService(service: NodeService) {
		const ok = await ui.confirm({
			title: 'Удалить ссылку?',
			message: `Ссылка «${service.name || 'Новый сервис'}» исчезнет после сохранения. Сам сервис продолжит работать.`,
			confirmLabel: 'Удалить', danger: true
		});
		if (ok) services = services.filter(item => item !== service);
	}

	let wasOpen = false;
	$effect(() => {
		const isOpen = open;
		if (isOpen && !wasOpen) {
			untrack(() => {
				saving = false;
				tab = serviceIndex >= 0 ? 1 : 0;
				services = (node?.services ?? []).map(service => ({ ...service, ip: service.ip ?? '' }));
				editing = services[serviceIndex] ?? null;
				if (editing) void tick().then(() => form?.querySelector<HTMLInputElement>(`#service-fields-${serviceIndex} input`)?.focus());
				if (node) {
					name = node.name;
					profile =
						node.profile === 'admin_only' || node.profile === 'hub_to_spoke' || node.profile === 'bidirectional'
							? node.profile
							: 'admin_only';
					allowS2S = node.allowSpokeToSpoke;
					virtualSubnet = node.virtualSubnet || '';
				} else {
					name = '';
					profile = 'bidirectional';
					allowS2S = allowSpokeToSpoke;
					virtualSubnet = '';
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
			const link = target && node ? serviceLink(node, { name: '', port: 0, target }) : null;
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
		saving = true;
		try {
			if (node) {
				await api.hubUpdateNode(node.id, {
					services,
					name: name.trim() !== node.name ? name.trim() : undefined,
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
					services,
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

<Modal bind:open title={isEdit ? 'Настройки узла' : 'Добавить узел'} width="540px">
	<form bind:this={form} novalidate class="kl-dialog-form" onsubmit={handleSubmit}>
		<div class="kl-dialog-body">
			<div class="kl-tablist shrink-0 mb-0" role="tablist" aria-label="Настройки узла">
				{#each ['Общее', 'Ссылки'] as label, i}
					<button type="button" class="kl-tab" role="tab" id="node-tab-{i}" aria-selected={tab === i}
						aria-controls="node-panel-{i}" tabindex={tab === i ? 0 : -1}
						onclick={() => tab = i} onkeydown={switchTab}>
						{label}
						{#if i === 1 && services.length}<span class="kl-tab-count tabular">{services.length}</span>{/if}
					</button>
				{/each}
			</div>
			<div role="tabpanel" id="node-panel-0" aria-labelledby="node-tab-0" hidden={tab !== 0}>
				<div class="flex flex-col gap-4">
					<label class="flex flex-col gap-1.5 kl-label">
						Имя узла
						<input class="kl-input" type="text" placeholder="Роутер-2" bind:value={name} required />
					</label>
					<FormField for="hubNodeProf" label="Доступ узла" hint={PROFILE_TIP}>
						<select id="hubNodeProf" class="kl-select" bind:value={profile}>
							<option value="admin_only">Только управление</option>
							<option value="hub_to_spoke">Только к узлу</option>
							<option value="bidirectional">Обмен сетями</option>
						</select>
					</FormField>
					{#if isEdit}
						<FormField for="hubNodeVS" label="Разведение адресов (необязательно)" hint="Запасная сеть при совпадении домашних адресов (например 192.168.1.0/24): устройства узла будут открываться по адресам 10.100.2.X.">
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
				<p class="text-sm text-muted mb-3">Для сервиса на роутере оставьте IP пустым. Для устройства в сети узла укажите домашний IP. Хаб сам подставит виртуальный адрес, если сети совпадают.</p>
				{#each services as service, i (service)}
					{@const link = node ? serviceLink({ ...node, profile, virtualSubnet: virtualSubnet.trim() }, service) : null}
					<div class="border-t border-border py-2">
						<div class="flex items-center gap-2">
							<button type="button" class="flex items-center gap-2 text-left flex-1 min-w-0 cursor-pointer"
								aria-expanded={editing === service} aria-controls="service-fields-{i}"
								onclick={() => editing = editing === service ? null : service}>
								<Icon name={editing === service ? 'chevron-down' : 'chevron-right'} size={16} />
								<span class="flex flex-col min-w-0 flex-1">
									<span class="font-medium truncate">{service.name.trim() || 'Новая ссылка'}</span>
									<span class="text-sm text-muted break-words">{link?.href ?? link?.copy ?? link?.error ?? `${service.ip || 'Сам узел'}:${service.port ?? ''}`}</span>
								</span>
							</button>
							<MoreMenu label="Действия со ссылкой {service.name || i + 1}">
								{#snippet children(close)}
									<button type="button" class="kl-more-menu-item is-danger" role="menuitem" onclick={() => { close(); void removeService(service); }}>Удалить ссылку</button>
								{/snippet}
							</MoreMenu>
						</div>
						<div hidden={editing !== service} id="service-fields-{i}" data-service={i}>
							<div class="flex flex-wrap gap-2 pt-2">
								<label class="kl-label flex flex-col gap-1 min-w-0 flex-1 basis-32">Название
									<input class="kl-input" required pattern=".*\S.*" placeholder="Имя ссылки" bind:value={service.name} />
								</label>
								{#if !service.target?.trim()}
								<label class="kl-label flex flex-col gap-1 w-24">Порт
									<input class="kl-input" type="number" min="1" max="65535" required bind:value={service.port} />
								</label>
								<label class="kl-label flex flex-col gap-1 flex-1 basis-40 min-w-0">IP устройства
									<input class="kl-input" placeholder="Сам узел" inputmode="decimal" bind:value={service.ip} />
								</label>
								{/if}
								<label class="kl-label flex flex-col gap-1 basis-full min-w-0">Свой адрес или команда
									<input class="kl-input" data-target placeholder="ssh://root@10.100.0.2:222" bind:value={service.target} />
									<span class="text-sm text-muted">Этот адрес заменит IP и порт. Для SSH нужна программа на вашем устройстве. Команду можно скопировать в терминал. Не вводите пароли.</span>
								</label>
							</div>
						</div>
					</div>
				{/each}
				<button type="button" class="kl-btn kl-btn-sm mt-3" onclick={addService}>+ Добавить ссылку</button>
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
