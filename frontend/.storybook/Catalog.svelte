<script lang="ts">
	import HubFormModal from '$lib/features/hub/HubFormModal.svelte';
	import ClientFormModal from '$lib/features/vkturn/ClientFormModal.svelte';
	import StatusBadge from '$lib/components/ui/StatusBadge.svelte';
	import FormField from '$lib/components/patterns/FormField.svelte';
	import FormSection from '$lib/components/patterns/FormSection.svelte';
	import PageHeader from '$lib/components/layout/PageHeader.svelte';
	import CopyButton from '$lib/components/ui/CopyButton.svelte';
	import RemoteAdminLinks from '$lib/features/hub/RemoteAdminLinks.svelte';
	import MoreMenu from '$lib/components/ui/MoreMenu.svelte';
	import type { InstanceView } from '$lib/api';

	import { app } from '$lib/app.svelte';
	import { onMount } from 'svelte';

	onMount(() => {
		if (example !== 'edit') return;
		const previous = app.components;
		app.components = [{
			id: 'vk-turn', name: 'VK TURN', description: '', category: 'tunnels',
			status: 'available', state: 'active', enabled: true, installed: true,
			cores: [{
				engine: 'mrtt', arch: 'aarch64', version: '1.8.0-kl7', installed: true,
				binaries: ['mrtt-client'], updateAvailable: false,
				wanBinding: { supported: true, minimum: '1.8.0-kl7' }
			}]
		}];
		return () => { app.components = previous; };
	});

	const sampleClient: InstanceView = {
		id: 'demo', name: 'Домашний туннель', role: 'client', engine: 'mrtt',
		enabled: false, ifaceMode: 'tun', exposeInNdms: true, authMode: 'vk_teams',
		config: { host: 'router.example' }, runtime: { id: 'demo', state: 'stopped' }
	};
	let { example }: {
		example: 'hub' | 'client' | 'edit' | 'fields' | 'buttons' | 'statuses' | 'header' | 'services' | 'menu' | 'copy'
	} = $props();
	let open = $state(true);
	let selected = $state('');
</script>

{#if example === 'header'}
	<PageHeader title="VK TURN" subtitle="Серверы, клиенты и аккаунты" badge="MRTT + qWDTT" />
{:else if example === 'copy'}
	<CopyButton value="router.example" title="Скопировать адрес" />
{:else if example === 'services'}
	<div class="flex items-center gap-1">
		<RemoteAdminLinks ip="10.100.0.3" targetName="Дача" node={{
			id: 'demo', name: 'Дача', tunnelIp: '10.100.0.3', enabled: true, online: true, transport: 'wg',
			profile: 'bidirectional', allowSpokeToSpoke: false, approvedSubnets: ['192.168.2.0/24'],
			services: [{ name: 'Камера', ip: '192.168.2.80', port: 80 }, { name: 'Панель', port: 2222 }]
		}} />
	</div>
{:else if example === 'menu'}
	<div class="flex justify-end">
		<MoreMenu label="Ещё действия для домашнего туннеля">
			{#snippet children(close)}
				{#each ['Изменить', 'Удалить'] as action}
					<button type="button" class="kl-more-menu-item" class:is-danger={action === 'Удалить'}
						role="menuitem" onclick={() => { selected = action; close(); }}>
						{action}
					</button>
				{/each}
			{/snippet}
		</MoreMenu>
	</div>
	{#if selected}<p>Выбрано действие «{selected}»</p>{/if}
{:else if example === 'hub' || example === 'client' || example === 'edit'}
	<button type="button" class="kl-btn" onclick={() => open = true}>Открыть форму</button>
	{#if example === 'hub'}
		<HubFormModal bind:open mode="create" status={null} suggest={null} />
	{:else}
		<ClientFormModal bind:open client={example === 'edit' ? sampleClient : null}
			existingClients={[]} accounts={[]} policies={[]} onSaved={() => {}} />
	{/if}
{:else if example === 'fields'}
	<FormSection title="Для устройств (Keenetic)">
		{#snippet action()}
			<input type="checkbox" switch aria-label="Показывать в Keenetic" />
		{/snippet}
		<FormField for="host" label="Внешний адрес роутера" hint="Введите адрес, по которому узлы подключатся к хабу.">
			<input id="host" class="kl-input mono" value="router.example" />
		</FormField>
		<label for="mode" class="kl-label">Режим</label>
		<select id="mode" class="kl-select" disabled><option>Автоматически</option></select>
	</FormSection>
{:else if example === 'buttons'}
	<div class="flex flex-wrap gap-2">
		<button type="button" class="kl-btn">Отмена</button>
		<button type="button" class="kl-btn kl-btn-primary">Сохранить</button>
		<button type="button" class="kl-btn kl-btn-danger">Удалить</button>
		<button type="button" class="kl-btn kl-btn-sm" disabled>Обновление…</button>
	</div>
{:else}
	<div class="flex flex-wrap gap-2">
		<StatusBadge text="Подключён" variant="ok" />
		<StatusBadge text="Ожидание" variant="warn" />
		<StatusBadge text="Ошибка" variant="err" />
		<StatusBadge text="Остановлен" />
		<StatusBadge text="Клиент" variant="blue" dot={false} />
		<StatusBadge text="Сервер" variant="teal" dot={false} />
	</div>
{/if}
