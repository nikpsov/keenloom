<script lang="ts">
	import { tick } from 'svelte';
	import type { HubNodeView, NodeService } from '$lib/api';
	import Modal from '$lib/components/ui/Modal.svelte';
	import { ui } from '$lib/ui.svelte';
	import { SERVICE_ICONS } from './icons';
	import ServiceIcon from './ServiceIcon.svelte';
	import { serviceLink } from './services';

	let {
		services = $bindable<NodeService[]>([]),
		editing = $bindable<NodeService | null>(null),
		previewNode = null,
		hint = 'Для ссылки на сам роутер оставьте IP пустым. Для устройства в домашней сети укажите его локальный IP.'
	}: {
		services: NodeService[];
		editing: NodeService | null;
		previewNode: HubNodeView | null;
		hint?: string;
	} = $props();

	let pickerOpen = $state(false);
	let pickerTarget = $state<NodeService | null>(null);
	let listEl = $state<HTMLDivElement | null>(null);

	export async function addService() {
		services = [...services, { name: '', port: 80, ip: '' }];
		editing = services[services.length - 1];
		await tick();
		listEl?.querySelector<HTMLInputElement>(`[data-service="${services.length - 1}"] input`)?.focus();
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
</script>

<p class="text-[12.5px] text-muted m-0">{hint}</p>
<div bind:this={listEl} class="mt-3">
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
						<input class="kl-input" required pattern=".*\S.*" placeholder="Имя ссылки" bind:value={service.name} />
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
					<button type="button" class="kl-btn kl-btn-sm kl-btn-danger" onclick={() => void removeService(service)}>
						Удалить ссылку
					</button>
				</div>
			</div>
		</div>
	{/each}
</div>
<button type="button" class="kl-btn kl-btn-sm mt-3" onclick={() => void addService()}>+ Добавить ссылку</button>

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
