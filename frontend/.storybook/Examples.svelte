<script lang="ts">
	import { ui } from '$lib/ui.svelte';
	import { app } from '$lib/app.svelte';
	import Icon from '$lib/components/ui/Icon.svelte';
	import LiveLogModal from '$lib/components/ui/LiveLogModal.svelte';
	import ConfirmDialog from '$lib/components/ui/ConfirmDialog.svelte';
	import Modal from '$lib/components/ui/Modal.svelte';
	import ToastHost from '$lib/components/layout/ToastHost.svelte';
	import Sidebar from '$lib/components/layout/Sidebar.svelte';
	import ListState from '$lib/components/patterns/ListState.svelte';
	import FormField from '$lib/components/patterns/FormField.svelte';
	import ServerFormModal from '$lib/features/vkturn/ServerFormModal.svelte';
	import ServerUserModal from '$lib/features/vkturn/ServerUserModal.svelte';
	import HubNodeModal from '$lib/features/hub/HubNodeModal.svelte';
	import SpokeFormModal from '$lib/features/hub/SpokeFormModal.svelte';

	let { example }: {
		example: 'tokens' | 'inputs' | 'loading' | 'empty' | 'error' | 'toast' | 'modal'
			| 'confirm' | 'logs' | 'server' | 'sidebar' | 'table' | 'tabs'
			| 'node' | 'spoke' | 'user'
	} = $props();
	let open = $state(true);
	let answer = $state('');
	let tab = $state('Основные');
	const colors = ['bg', 'surface', 'surface-2', 'border', 'text', 'text-muted', 'accent', 'err'];
</script>

{#if example === 'tokens'}
	<div class="flex flex-col gap-3.5">
		<div class="flex flex-wrap gap-2">
			{#each colors as color}
				<div class="kl-card p-5">
					<div style:background={'var(--' + color + ')'} class="p-5"></div>
					<code>--{color}</code>
				</div>
			{/each}
		</div>
		<div class="flex flex-wrap gap-2">
			{#each ['sm', 'md', 'lg', 'xl'] as radius}
				<div class="kl-card p-5" style:border-radius={'var(--radius-' + radius + ')'}>--radius-{radius}</div>
			{/each}
		</div>
		<h1>Заголовок страницы</h1>
		<p>Основной текст · <span class="text-muted">пояснение</span> · <code>router.example</code></p>
		<div class="flex gap-2"><Icon name="settings" /><Icon name="hub" /><Icon name="edit" /><Icon name="trash" /></div>
		<div class="flex flex-wrap gap-2"><Icon name="router" /><Icon name="tree" /><Icon name="office" /><Icon name="garage" /><Icon name="camera" /><Icon name="storage" /><Icon name="grid" /></div>
		{#each ['gap-1.5', 'gap-2', 'gap-3.5'] as gap}
			<div class="flex {gap}"><span class="kl-badge">{gap}</span><span class="kl-badge">Отступ</span></div>
		{/each}
	</div>
{:else if example === 'inputs'}
	<div class="flex flex-col gap-3.5">
		<FormField for="name" label="Название">
			<input id="name" class="kl-input" required aria-invalid="true" aria-describedby="error" />
			<span id="error" class="kl-hint">Укажите название</span>
		</FormField>
		<FormField for="notes" label="Описание"><textarea id="notes" class="kl-input"></textarea></FormField>
		<FormField for="policy" label="Политика">
			<select class="kl-select" id="policy"><option>Основная</option><option>Резервная</option></select>
		</FormField>
		<label><input type="checkbox" /> Сохранять настройки</label>
		<label><input type="checkbox" switch checked /> Включить</label>
	</div>
{:else if example === 'loading' || example === 'empty'}
	<ListState loading={example === 'loading'}>Клиентов пока нет. Нажмите «+ Подключить по ссылке».</ListState>
{:else if example === 'error'}
	<div class="kl-callout-warn" role="alert">Не удалось загрузить список. Проверьте подключение.</div>
{:else if example === 'toast'}
	<ToastHost />
	<button class="kl-btn" onclick={() => app.notify('Настройки сохранены')}>Показать уведомление</button>
{:else if example === 'tabs'}
	<nav class="kl-tablist" aria-label="Разделы примера">
		{#each ['Основные', 'Сеть и порты', 'Дополнительно'] as name}
			<a class="kl-tab" href={'#' + name} aria-current={tab === name ? 'page' : undefined} onclick={() => tab = name}>{name}</a>
		{/each}
	</nav>
	<p>{tab}</p>
{:else if example === 'table'}
	<div class="kl-card">
		<div class="kl-table-wrap">
			<table class="kl-table">
				<thead><tr><th>Название</th><th>Состояние</th></tr></thead>
				<tbody><tr><td>Домашний туннель</td><td>Остановлен</td></tr></tbody>
			</table>
		</div>
	</div>
{:else if example === 'confirm'}
	<ConfirmDialog />
	<button class="kl-btn kl-btn-danger" onclick={async () => {
		const ok = await ui.confirm({ title: 'Удалить пример?', message: 'Действие выполняется только в каталоге.', danger: true });
		answer = ok ? 'Подтверждено' : 'Отменено';
	}}>Удалить</button>
	<p>{answer}</p>
{:else}
	<button class="kl-btn" onclick={() => open = true}>Открыть</button>
	{#if example === 'logs'}
		<LiveLogModal bind:open title="Журнал" fetchLogs={async () => ['Служба запущена', 'Подключение установлено']} />
	{:else if example === 'sidebar'}
		<Sidebar bind:mobileOpen={open} />
	{:else if example === 'server'}
		<ServerFormModal bind:open server={null} accounts={[]} policies={[]} onSaved={() => {}} />
	{:else if example === 'user'}
		<ServerUserModal bind:open user={null} onSaved={() => {}} server={{
			id: 'demo', name: 'Домашний сервер', role: 'server', engine: 'mrtt',
			enabled: false, ifaceMode: 'tun', authMode: 'vk_teams', config: {},
			runtime: { id: 'demo', state: 'stopped' }
		}} />
	{:else if example === 'node'}
		<HubNodeModal bind:open node={null} allowSpokeToSpoke={false} onCreated={() => {}} onSaved={() => {}} />
	{:else if example === 'spoke'}
		<SpokeFormModal bind:open mode="edit" status={{
			role: 'spoke', hasWireGuard: true, localSubnets: [],
			spoke: {
				enabled: true, hubName: 'Домашний хаб', hubHost: 'router.example', transport: 'wg',
				port: 56000, hubTunIp: '10.0.0.1', nodeTunIp: '10.0.0.2', profile: 'bidirectional',
				allowRemoteAdmin: false, allowSpokeToSpoke: false, localSubnets: [], hubSubnets: [],
				remoteNodeSubnets: [], online: true
			}
		}} />
	{:else}
		<Modal bind:open title="Параметры">
			<div class="kl-dialog-body">Новые настройки применятся после сохранения.</div>
			{#snippet footer()}<button class="kl-btn" onclick={() => open = false}>Закрыть</button>{/snippet}
		</Modal>
	{/if}
{/if}
