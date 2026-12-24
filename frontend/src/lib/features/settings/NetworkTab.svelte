<script lang="ts">
	import { onMount } from 'svelte';
	import { api, type KeenDNSCloudData, type KeenDNSCloudMode, type UpdateRouteStatus } from '$lib/api';
	import { app } from '$lib/app.svelte';
	import InfoTip from '$lib/components/InfoTip.svelte';
	import StatusBadge from '$lib/components/ui/StatusBadge.svelte';
	import { getErrorMessage } from '$lib/utils/errors';

	/**
	 * Вкладка «Сеть»: направление облака KeenDNS через туннель и выбор подключения для обновлений.
	 */
	let kdnsData = $state<KeenDNSCloudData | null>(null);
	let kdnsMode = $state<KeenDNSCloudMode>('off');
	let kdnsTarget = $state('');
	let kdnsDirty = $state(false);
	let kdnsLoading = $state(false);
	let kdnsSaving = $state(false);
	let kdnsErr = $state('');

	let connections = $state<Awaited<ReturnType<typeof api.listUpdateConnections>>>([]);
	let connection = $state('');
	let proxy = $state('');
	let dns = $state('');
	let fallbackOnly = $state(false);
	let routeStatus = $state<UpdateRouteStatus | null>(null);
	let loadingConnections = $state(false);
	let savingConnection = $state(false);
	let connectionDirty = $state(false);
	let connectionErr = $state('');

	const kdnsConnections = $derived(kdnsData?.connections ?? []);
	const kdnsGroups = $derived([...new Set(kdnsConnections.map((item) => item.group))]);
	const kdnsTargetMissing = $derived(
		Boolean(kdnsTarget) && !kdnsConnections.some((item) => item.id === kdnsTarget)
	);
	const kdnsBadge = $derived.by<{ text: string; variant: 'neutral' | 'ok' | 'warn' | 'err' | 'blue' }>(() => {
		const st = kdnsData?.status;
		if (!st || !st.enabled || st.route === 'off') return { text: 'Выключено', variant: 'neutral' };
		if (st.error) return { text: 'Ошибка', variant: 'err' };
		if (st.route === 'direct') return { text: 'Напрямую (доступно)', variant: 'ok' };
		if (st.route === 'tunnel' || st.active) return { text: 'Через туннель', variant: 'blue' };
		return { text: 'Резерв (основной канал)', variant: 'warn' };
	});

	const updateGroups = $derived([...new Set(connections.map((item) => item.group))]);
	const usesInterface = $derived(connection.startsWith('exit:') || connection.startsWith('iface:'));
	const routeBadge = $derived.by<{ text: string; variant: 'neutral' | 'ok' | 'blue' } | null>(() => {
		if (!routeStatus?.lastRoute) return null;
		if (routeStatus.lastRoute === 'direct') return { text: 'Напрямую (доступно)', variant: 'ok' };
		if (routeStatus.lastRoute === 'proxy') return { text: 'Через прокси', variant: 'blue' };
		return { text: 'Через туннель', variant: 'blue' };
	});

	$effect(() => {
		if (!connectionDirty) {
			const saved = app.settings?.updateConnection ?? '';
			connection = saved.startsWith('proxy:') ? 'proxy' : saved;
			proxy = saved.startsWith('proxy:') ? saved.slice(6) : '';
			dns = app.settings?.updateDns ?? '';
			fallbackOnly = Boolean(app.settings?.updateFallbackOnly);
		}
	});

	function parseKeenDNSMode(raw: string): KeenDNSCloudMode {
		return raw === 'auto' || raw === 'always' ? raw : 'off';
	}

	async function loadKeenDNSCloud() {
		kdnsLoading = true;
		kdnsErr = '';
		try {
			const data = await api.getKeenDNSCloud();
			kdnsData = data;
			if (!kdnsDirty) {
				kdnsMode = data.mode;
				kdnsTarget = data.target;
			}
		} catch (err) {
			kdnsErr = getErrorMessage(err, 'Не удалось загрузить настройки KeenDNS');
		} finally {
			kdnsLoading = false;
		}
	}

	async function saveKeenDNSCloud(event: SubmitEvent) {
		event.preventDefault();
		kdnsSaving = true;
		kdnsErr = '';
		try {
			const data = await api.putKeenDNSCloud({
				mode: kdnsMode,
				target: kdnsTarget.trim()
			});
			kdnsData = data;
			kdnsMode = data.mode;
			kdnsTarget = data.target;
			kdnsDirty = false;
			if (app.settings) {
				app.settings = {
					...app.settings,
					keenDnsCloudMode: data.mode,
					keenDnsCloudEnabled: data.enabled,
					keenDnsCloudTarget: data.target
				};
			}
			const msg =
				data.mode === 'off'
					? 'Облако KeenDNS переключено на обычный интернет'
					: data.mode === 'auto'
						? 'Включён авто-режим облака KeenDNS'
						: 'Облако KeenDNS направлено через туннель';
			app.notifySuccess(msg);
		} catch (err) {
			kdnsErr = getErrorMessage(err, 'Не удалось применить настройку KeenDNS');
			app.notifyError(kdnsErr);
		} finally {
			kdnsSaving = false;
		}
	}

	async function loadConnections() {
		loadingConnections = true;
		connectionErr = '';
		try {
			connections = await api.listUpdateConnections();
		} catch (err) {
			connectionErr = getErrorMessage(err, 'Не удалось получить список подключений');
		} finally {
			loadingConnections = false;
		}
	}

	async function loadRouteStatus() {
		try {
			routeStatus = await api.getUpdateRouteStatus();
		} catch {
			// ignore
		}
	}

	async function saveConnection(event: SubmitEvent) {
		event.preventDefault();
		savingConnection = true;
		connectionErr = '';
		try {
			const { settings } = await api.patchSettings({
				updateConnection: connection === 'proxy' ? 'proxy:' + proxy.trim() : connection,
				updateDns: usesInterface ? dns : '',
				updateFallbackOnly: connection !== '' ? fallbackOnly : false
			});
			app.settings = settings;
			app.updateInfo = null;
			connectionDirty = false;
			app.notifySuccess('Подключение для обновлений сохранено');
			void loadRouteStatus();
		} catch (err) {
			connectionErr = getErrorMessage(err, 'Не удалось сохранить подключение для обновлений');
		} finally {
			savingConnection = false;
		}
	}

	onMount(() => {
		void loadKeenDNSCloud();
		void loadConnections();
		void loadRouteStatus();
	});
</script>

<div class="grid grid-cols-1 lg:grid-cols-2 gap-4 items-start">
	<!-- Left column: KeenDNS Cloud -->
	<form class="kl-card p-5 min-w-0 flex flex-col gap-3.5" onsubmit={saveKeenDNSCloud}>
		<div class="flex items-start justify-between gap-3">
			<div class="flex items-start gap-3 min-w-0">
				<span class="kl-card-icon blue">
					<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true">
						<path d="M18 10h-1.26A8 8 0 1 0 9 20h9a5 5 0 0 0 0-10z" />
					</svg>
				</span>
				<div class="min-w-0">
					<div class="flex items-center gap-1.5 flex-wrap">
						<h2 class="text-[16px] font-semibold m-0">KeenDNS через туннель</h2>
						<InfoTip
							text={"Направляет облачный доступ роутера (KeenDNS, приложение Keenetic, RMM) через выбранный туннель.\n\n• Выключено — всегда напрямую через провайдера.\n• Авто (при сбое напрямую) — туннель включается сам, только если прямой доступ к облаку пропал, и отключается после восстановления.\n• Всегда через туннель — всегда идёт через туннель, но автоматически откатывается на обычный интернет, если туннель перестал отвечать."}
						/>
					</div>
					<p class="text-[13px] m-0 mt-0.5 text-muted">
						{#if kdnsData?.status.reason}
							{kdnsData.status.reason}
							{#if kdnsData.status.active && kdnsData.status.interface}
								(<span class="mono">{kdnsData.status.interface}</span>, адресов: {kdnsData.status.addresses})
							{/if}
						{:else}
							Сохраняет работу облачного KeenDNS и приложения Keenetic при ограничениях у провайдера.
						{/if}
					</p>
				</div>
			</div>
			<div class="flex-none">
				<StatusBadge text={kdnsBadge.text} variant={kdnsBadge.variant} dot />
			</div>
		</div>

		<div class="flex flex-col sm:flex-row sm:items-center justify-between gap-3 pt-3.5 border-t border-border">
			<label for="selKdnsMode" class="min-w-0 flex-1">
				<div class="text-[14px] font-medium">Режим работы</div>
				<div class="text-[13px] text-muted">
					При переключении маршрута облачный агент перезапускается (~15–20 с)
				</div>
			</label>
			<select
				id="selKdnsMode"
				name="kdnsMode"
				class="kl-select flex-none w-full sm:w-auto"
				value={kdnsMode}
				disabled={kdnsSaving}
				onchange={(e) => {
					kdnsMode = parseKeenDNSMode(e.currentTarget.value);
					kdnsDirty = true;
				}}
			>
				<option value="off">Выключено</option>
				<option value="auto">Авто (при сбое напрямую)</option>
				<option value="always">Всегда через туннель</option>
			</select>
		</div>

		<div class="flex flex-col gap-2 pt-3.5 border-t border-border">
			<div class="flex items-center justify-between gap-2">
				<label for="selKdnsTarget" class="text-[14px] font-medium">Туннель для облака</label>
				<button
					type="button"
					class="kl-btn kl-btn-sm"
					disabled={kdnsLoading}
					onclick={() => void loadKeenDNSCloud()}
				>
					{kdnsLoading ? 'Обновление…' : 'Обновить список'}
				</button>
			</div>
			<select
				id="selKdnsTarget"
				name="kdnsTarget"
				class="kl-select"
				value={kdnsTarget}
				disabled={kdnsSaving}
				onchange={(e) => {
					kdnsTarget = e.currentTarget.value;
					kdnsDirty = true;
				}}
			>
				<option value="">Выберите туннель…</option>
				{#if kdnsTargetMissing}
					<option value={kdnsTarget}>{kdnsTarget} (недоступен)</option>
				{/if}
				{#each kdnsGroups as group (group)}
					<optgroup label={group}>
						{#each kdnsConnections.filter((item) => item.group === group) as item (item.id)}
							<option value={item.id}>
								{item.label}{item.available ? '' : ' (неактивен)'}
							</option>
						{/each}
					</optgroup>
				{/each}
			</select>
		</div>

		{#if kdnsData?.supported && kdnsData.prereqs && (!kdnsData.prereqs.netfilterReady || !kdnsData.prereqs.ipsetBin)}
			<div class="text-[12.5px] text-warn bg-warn/10 border border-warn/30 rounded-lg px-3 py-2 flex flex-col gap-1">
				{#if !kdnsData.prereqs.netfilterReady}
					<div>
						Требуется компонент KeeneticOS <strong>«Модули ядра подсистемы Netfilter»</strong> (настройки роутера Keenetic → Общие настройки → Изменить набор компонентов).
					</div>
				{/if}
				{#if !kdnsData.prereqs.ipsetBin}
					<div>
						Требуется пакет Entware <span class="mono">ipset</span> — установите по SSH: <span class="mono">opkg update &amp;&amp; opkg install ipset</span>
					</div>
				{/if}
			</div>
		{/if}

		{#if kdnsErr || kdnsData?.status.error}
			<div class="text-[13px] text-err" role="alert">{kdnsErr || kdnsData?.status.error}</div>
		{/if}

		<div class="flex items-center justify-end gap-2 pt-2">
			<button
				type="submit"
				class="kl-btn kl-btn-primary kl-btn-sm"
				disabled={(!kdnsDirty && !kdnsData?.status.error) || kdnsSaving || (kdnsMode !== 'off' && !kdnsTarget.trim())}
			>
				{kdnsSaving ? 'Применение…' : 'Применить'}
			</button>
		</div>
	</form>

	<!-- Right column: Update connection -->
	<form class="kl-card p-5 min-w-0 flex flex-col gap-3.5" onsubmit={saveConnection}>
		<div class="flex items-start justify-between gap-3">
			<div class="flex items-start gap-3 min-w-0">
				<span class="kl-card-icon teal">
					<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true">
						<path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4" />
						<polyline points="7 10 12 15 17 10" />
						<line x1="12" y1="15" x2="12" y2="3" />
					</svg>
				</span>
				<div class="min-w-0">
					<h2 class="text-[16px] font-semibold m-0">Подключение для обновлений</h2>
					<p class="text-[13px] m-0 mt-0.5 text-muted">
						{#if routeStatus?.detail}
							{routeStatus.detail}.
						{:else}
							Через это подключение Keenloom проверяет и загружает обновления программы и ядер компонентов.
						{/if}
					</p>
				</div>
			</div>
			{#if routeBadge}
				<div class="flex-none">
					<StatusBadge text={routeBadge.text} variant={routeBadge.variant} dot />
				</div>
			{/if}
		</div>

		<div class="flex flex-col gap-2 pt-3.5 border-t border-border">
			<div class="flex items-center justify-between gap-2">
				<label for="updateConnection" class="text-[14px] font-medium">Подключение</label>
				<button
					type="button"
					class="kl-btn kl-btn-sm"
					disabled={loadingConnections || savingConnection}
					onclick={() => void loadConnections()}
				>
					{loadingConnections ? 'Загрузка…' : 'Обновить список'}
				</button>
			</div>
			<select
				id="updateConnection"
				class="kl-select w-full min-w-0"
				bind:value={connection}
				onchange={() => (connectionDirty = true)}
				disabled={savingConnection || !app.settings}
			>
				<option value="">Системное подключение</option>
				{#if connection && connection !== 'proxy' && !connections.some((item) => item.id === connection)}
					<option value={connection}>
						{connection.slice(connection.indexOf(':') + 1)}{loadingConnections ? '' : ' — недоступно'}
					</option>
				{/if}
				{#each updateGroups as group (group)}
					<optgroup label={group}>
						{#each connections.filter((item) => item.group === group) as item (item.id)}
							<option value={item.id}>{item.label}{item.available ? '' : ' — недоступно'}</option>
						{/each}
					</optgroup>
				{/each}
				<optgroup label="Дополнительно">
					<option value="proxy">Указать прокси вручную…</option>
				</optgroup>
			</select>
			{#if connection === 'proxy'}
				<label for="updateProxy" class="text-[13px] text-muted">Адрес SOCKS5 или HTTP без логина и пароля</label>
				<input
					id="updateProxy"
					class="kl-input mono w-full"
					placeholder="socks5://127.0.0.1:1080"
					bind:value={proxy}
					oninput={() => (connectionDirty = true)}
					disabled={savingConnection}
					required
				/>
			{:else if usesInterface}
				<label for="updateDns" class="text-[13px] text-muted">DNS через выбранное подключение</label>
				<input
					id="updateDns"
					class="kl-input mono w-full"
					placeholder="1.1.1.1"
					bind:value={dns}
					oninput={() => (connectionDirty = true)}
					disabled={savingConnection}
				/>
			{/if}
		</div>

		{#if connection !== ''}
			<div class="flex items-center justify-between gap-3 pt-3.5 border-t border-border">
				<div class="min-w-0">
					<div class="text-[14px] font-medium">Только если напрямую недоступно</div>
					<div class="text-[13px] text-muted">
						Сначала пробует GitHub напрямую; при ошибке переключается на выбранное подключение
					</div>
				</div>
				<input
					type="checkbox"
					switch
					checked={fallbackOnly}
					disabled={savingConnection}
					onchange={(e) => {
						fallbackOnly = e.currentTarget.checked;
						connectionDirty = true;
					}}
					aria-label="Использовать подключение для обновлений только если напрямую недоступно"
				/>
			</div>
		{/if}

		{#if connectionErr}
			<p class="text-[13px] text-err m-0" role="alert">{connectionErr}</p>
		{/if}

		<div class="flex items-center justify-end gap-2 pt-2">
			<button
				type="submit"
				class="kl-btn kl-btn-primary kl-btn-sm"
				disabled={!connectionDirty || savingConnection}
			>
				{savingConnection ? 'Сохранение…' : 'Сохранить подключение'}
			</button>
		</div>
	</form>
</div>
