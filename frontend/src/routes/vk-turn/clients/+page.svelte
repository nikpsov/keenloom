<script lang="ts">
	import { onMount } from 'svelte';
	import { api, type InstanceView } from '$lib/api';
	import { app } from '$lib/app.svelte';
	import { ui } from '$lib/ui.svelte';
	import { vkTurn } from '$lib/vkturn.svelte';
	import CopyButton from '$lib/components/ui/CopyButton.svelte';
	import Icon from '$lib/components/ui/Icon.svelte';
	import LiveLogModal from '$lib/components/ui/LiveLogModal.svelte';
	import ListState from '$lib/components/patterns/ListState.svelte';
	import MoreMenu from '$lib/components/ui/MoreMenu.svelte';
	import ClientFormModal from '$lib/features/vkturn/ClientFormModal.svelte';
	import { archDefaultWorkers, isCoreInstalled } from '$lib/features/vkturn/helpers';
	import { getErrorMessage } from '$lib/utils/errors';

	const clients = $derived(vkTurn.clients);
	const accounts = $derived(vkTurn.accounts);
	const policies = $derived(vkTurn.policies);
	const wans = $derived(vkTurn.wans);
	const loading = $derived(!vkTurn.loaded && vkTurn.loading);

	const policyMap = $derived(new Map(policies.map((p) => [p.id, p.description?.trim() || p.id])));
	const onlineCount = $derived(clients.filter((c) => c.runtime.state === 'up').length);

	let modalOpen = $state(false);
	let editingClient = $state<InstanceView | null>(null);

	let logOpen = $state(false);
	let logClientId = $state('');
	const logClient = $derived(clients.find((c) => c.id === logClientId) ?? null);

	/** Вычисляет отображаемые метаданные клиента один раз на элемент (используется и в desktop, и в mobile). */
	function clientMeta(c: InstanceView) {
		const coreReady = isCoreInstalled(c.engine, 'client');
		const workers = Number(c.config?.workers ?? archDefaultWorkers());
		const transport = String(c.config?.turnTransport ?? 'udp').toUpperCase();
		const obfsRaw = String(c.config?.obfs ?? '');
		const obfsLabel = obfsRaw === 'video' ? 'видео' : obfsRaw === 'unified' ? 'универс.' : 'аудио';
		const tuningStr = `${workers} пот. · ${transport} · ${obfsLabel}`;

		const protoSub =
			c.engine === 'qwdtt'
				? c.config?.mode === 'wg'
					? c.config?.noTls
						? 'qWDTT · WG Direct'
						: 'qWDTT · WG DTLS'
					: 'qWDTT · RAW'
				: 'MRTT';

		const hostStr = String(c.config?.host ?? '').trim();
		const portVal =
			c.engine === 'qwdtt' && c.config?.mode === 'wg'
				? c.config?.noTls
					? Number(c.config?.directPort || c.config?.peerPort || 0)
					: Number(c.config?.dtlsPort || c.config?.peerPort || 0)
				: Number(c.config?.peerPort || 0);
		const endpoint = hostStr ? (portVal > 0 ? `${hostStr}:${portVal}` : hostStr) : '—';

		const isUp = c.runtime.state === 'up';
		const isStandby = c.runtime.state === 'standby';
		const tunStateText = !c.enabled
			? 'Выключен'
			: isStandby
				? 'Ожидание (резерв)'
				: c.runtime.ip
					? c.runtime.ip
					: 'Подключение…';
		const authName =
			c.authMode === 'server_binding'
				? 'Server-Binding'
				: c.authMode === 'vk_teams'
					? 'VK Teams'
					: c.accountIds?.length
						? `TURN Broker · ${c.accountIds.join(', ')}`
						: 'TURN Broker';

		return { coreReady, tuningStr, protoSub, endpoint, isUp, isStandby, tunStateText, authName };
	}

	async function load() {
		await vkTurn.refreshInstances();
	}

	function openAdd() {
		editingClient = null;
		modalOpen = true;
	}

	function openEdit(c: InstanceView) {
		editingClient = c;
		modalOpen = true;
	}

	function openLogs(c: InstanceView) {
		logClientId = c.id;
		logOpen = true;
	}

	async function toggleEnabled(c: InstanceView) {
		try {
			if (c.enabled) await api.stopInstance(c.id);
			else await api.startInstance(c.id);
			await load();
		} catch (e) {
			app.notifyError(getErrorMessage(e, 'Ошибка переключения'));
			await load();
		}
	}

	async function restartClient(c: InstanceView) {
		try {
			await api.restartInstance(c.id);
			await load();
		} catch (e) {
			app.notifyError(getErrorMessage(e, 'Ошибка перезапуска'));
			await load();
		}
	}

	async function removeClient(c: InstanceView) {
		const ok = await ui.confirm({
			title: 'Удалить клиент?',
			message: `Клиентский туннель «${c.name}» будет удалён.`,
			confirmLabel: 'Удалить',
			danger: true
		});
		if (!ok) return;
		try {
			await api.deleteInstance(c.id);
			app.notify('Клиент удалён');
			await load();
		} catch (e) {
			app.notifyError(getErrorMessage(e, 'Ошибка удаления'));
		}
	}

	onMount(() => {
		void vkTurn.ensureLoaded();
	});
</script>

<div class="flex flex-col gap-4">
	<div class="kl-toolbar-c">
		<div class="kl-summary-chips kl-summary-strip">
			<span class="kl-summary-chip">
				<span class="kl-status-dot" class:up={onlineCount > 0}></span>
				<span>Подключено</span>
				<strong class="tabular">{onlineCount} из {clients.length}</strong>
			</span>
		</div>
		<button type="button" class="kl-btn kl-btn-primary" onclick={openAdd}>
			+ Подключить по ссылке
		</button>
	</div>

	{#if loading || clients.length === 0}
		<ListState {loading}>
			Клиентов пока нет. Нажмите «+ Подключить по ссылке», чтобы вставить <span class="mono">mrtt://</span>, <span class="mono">qwdtt://</span> или <span class="mono">wdtt://</span>.
		</ListState>
	{:else}
		<div class="kl-card">
			<div class="kl-col-head-bar kl-cols-vk-clients">
				<div>Туннель</div>
				<div>IP в туннеле</div>
				<div>Параметры</div>
				<div>Для устройств (Keenetic)</div>
				<div class="text-right">Управление</div>
			</div>

			{#each clients as c (c.id)}
				{#snippet clientActions(close: () => void)}
					<button
						type="button"
						class="kl-more-menu-item is-danger"
						onclick={() => {
							close();
							void removeClient(c);
						}}
					>
						Удалить клиент
					</button>
				{/snippet}
				{@const m = clientMeta(c)}

				<div class="kl-entity-row kl-cols-vk-clients">
					<!-- Туннель + (на мобильном: switch + IP) -->
					<div class="flex items-start justify-between gap-2 min-w-0">
						<div class="space-y-0.5 min-w-0">
							<div class="flex items-center gap-2 min-w-0 flex-wrap">
								<span
									class="kl-status-dot"
									class:up={m.isUp}
									class:err={c.runtime.state === 'error'}
									class:warn={c.runtime.state === 'connecting' || c.runtime.state === 'starting'}
									title={c.runtime.state}
								></span>
								<strong class="text-[14px] font-semibold truncate">{c.name}</strong>
								<span class="kl-badge">{m.protoSub}</span>
							</div>
							<div class="pl-4 text-[12px] flex flex-wrap items-center gap-x-2 gap-y-0.5">
								{#if m.endpoint !== '—'}
									<CopyButton value={m.endpoint} sensitive />
								{:else}
									<span class="text-faint">—</span>
								{/if}
								<span class="kl-hub-only-mobile text-faint">·</span>
								<span class="kl-hub-only-mobile">
									{#if m.isUp && c.runtime.ip}
										<CopyButton value={c.runtime.ip} />
									{:else}
										<span class="text-faint">{m.tunStateText}</span>
									{/if}
								</span>
							</div>
						</div>
						<input
							type="checkbox"
							switch
							class="kl-hub-only-mobile"
							checked={c.enabled}
							disabled={!m.coreReady && !c.enabled}
							onchange={() => void toggleEnabled(c)}
							aria-label="Переключить {c.name}"
						/>
					</div>

					<!-- IP в туннеле (desktop) -->
					<div class="kl-hub-only-desktop text-[12px] space-y-0.5">
						{#if m.isUp && c.runtime.ip}
							<CopyButton value={c.runtime.ip} />
						{:else}
							<span class="text-faint" title={c.runtime.autoReason ?? ''}>{m.tunStateText}</span>
						{/if}
						{#if c.runtime.autoReason && (m.isStandby || c.activationMode === 'auto')}
							<div class="text-[11px] text-faint truncate" title={c.runtime.autoReason}>{c.runtime.autoReason}</div>
						{/if}
					</div>

					<!-- Параметры -->
					<div class="text-[12px] space-y-0.5 pl-4 md:pl-0">
						<div class="text-text">{m.authName}</div>
						<div class="tabular text-faint">{m.tuningStr}</div>
						{#if c.bindWan}
							<div class="text-[11px] text-faint">
								{c.activationMode === 'auto' ? 'Авто при ограничениях' : 'Через'} · {c.bindWan}
							</div>
						{/if}
					</div>

					<!-- Для устройств (Keenetic) -->
					<div class="pl-4 md:pl-0 flex items-center gap-1.5 flex-wrap">
						<span class="kl-hub-only-mobile text-[12px] text-faint">Keenetic:</span>
						{#if c.exposeInNdms === false}
							<span class="kl-badge">Не виден в Keenetic</span>
						{:else if c.policies?.length}
							{#each c.policies as pol (pol)}
								<span class="kl-badge">Политика «{policyMap.get(pol) ?? pol}»</span>
							{/each}
						{:else}
							<span class="kl-badge">Виден в Keenetic</span>
						{/if}
					</div>

					<!-- Desktop actions -->
					<div class="kl-hub-only-desktop flex items-center gap-0.5 justify-end">
						<button type="button" class="kl-icon-btn" title="Лог" aria-label="Логи {c.name}" onclick={() => openLogs(c)}>
							<Icon name="terminal" size={15} />
						</button>
						<button
							type="button"
							class="kl-icon-btn"
							disabled={!m.coreReady}
							title={m.coreReady ? 'Перезапустить' : `Установите ядро ${c.engine.toUpperCase()}`}
							aria-label="Перезапустить {c.name}"
							onclick={() => void restartClient(c)}
						>
							<Icon name="refresh" size={15} />
						</button>
						<button type="button" class="kl-icon-btn" title="Изменить" aria-label="Изменить {c.name}" onclick={() => openEdit(c)}>
							<Icon name="edit" size={15} />
						</button>
						<MoreMenu label="Ещё действия {c.name}" children={clientActions} />
						<input
							type="checkbox"
							switch
							class="ml-1.5"
							checked={c.enabled}
							disabled={!m.coreReady && !c.enabled}
							title={!m.coreReady && !c.enabled ? `Ядро ${c.engine.toUpperCase()} не установлено — установите в «Настройки → Компоненты»` : `Переключить ${c.name}`}
							onchange={() => void toggleEnabled(c)}
							aria-label="Переключить {c.name}"
						/>
					</div>

					<!-- Mobile actions -->
					<div class="kl-hub-only-mobile kl-mob-actions">
						<button type="button" class="kl-btn kl-btn-sm flex-1" onclick={() => openLogs(c)}>
							<Icon name="terminal" size={14} />
							Лог
						</button>
						<button type="button" class="kl-btn kl-btn-sm flex-1" onclick={() => openEdit(c)}>
							<Icon name="edit" size={14} />
							Изменить
						</button>
						<button
							type="button"
							class="kl-btn kl-btn-sm kl-btn-icon-only"
							disabled={!m.coreReady}
							title="Перезапустить"
							aria-label="Перезапустить {c.name}"
							onclick={() => void restartClient(c)}
						>
							<Icon name="refresh" size={14} />
						</button>
						<MoreMenu label="Ещё действия {c.name}" buttonClass="kl-btn kl-btn-sm kl-btn-icon-only" children={clientActions} />
					</div>
				</div>

				{#if !m.coreReady}
					<div class="px-4 py-2 border-t border-border bg-warn-soft text-warn text-[12.5px] flex items-center justify-between gap-2 flex-wrap">
						<span>Клиент <strong class="uppercase">{c.engine}</strong> не установлен — включение недоступно.</span>
						<a href="/settings?tab=components" class="underline font-semibold text-warn">Установить в Компонентах →</a>
					</div>
				{/if}

				{#if c.runtime.lastError}
					<div class="px-4 py-2 text-[12.5px] border-t border-border bg-err-soft text-err">
						{c.runtime.lastError}
					</div>
				{/if}
			{/each}
		</div>
	{/if}
</div>

<ClientFormModal
	bind:open={modalOpen}
	client={editingClient}
	existingClients={clients}
	{accounts}
	{policies}
	{wans}
	onSaved={load}
/>

<LiveLogModal
	bind:open={logOpen}
	title={logClient ? `Живой лог: ${logClient.name} (${logClient.engine.toUpperCase()})` : 'Живой лог'}
	statusText={logClient?.runtime.state ?? ''}
	statusVariant={logClient?.runtime.state === 'up' ? 'ok' : logClient?.runtime.state === 'error' ? 'err' : 'neutral'}
	pid={logClient?.runtime.pid}
	sseInstanceId={logClient?.id}
	clearLogs={async () => { if (logClient) await api.clearInstanceLogs(logClient.id); }}
	fetchLogs={async () => (logClient ? (await api.instanceLogs(logClient.id, 200)).lines ?? [] : [])}
	emptyText="Лог пока пуст"
/>
