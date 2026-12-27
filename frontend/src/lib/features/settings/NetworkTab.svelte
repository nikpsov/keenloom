<script lang="ts">
	import { onMount } from 'svelte';
	import {
		api,
		type KeenDNSCloudData,
		type KeenDNSCloudMode,
		type UpdateConnectionMode,
		type UpdateRouteStatus
	} from '$lib/api';
	import { app } from '$lib/app.svelte';
	import InfoTip from '$lib/components/InfoTip.svelte';
	import StatusBadge from '$lib/components/ui/StatusBadge.svelte';
	import { getErrorMessage } from '$lib/utils/errors';

	/**
	 * Вкладка «Сеть»: направление облака KeenDNS через туннель и выбор подключения для обновлений.
	 */
	const KDNS_MODE_TIP =
		'• Напрямую — обычный доступ через провайдера.\n• Авто — туннель включается при сбое прямого доступа и отключается после восстановления.\n• Всегда через туннель — идёт через туннель, откатывается напрямую при сбое туннеля.\n\nПри смене маршрута облачный агент перезапускается (~15–20 с).';

	const UPDATE_MODE_TIP =
		'• Напрямую — системное подключение роутера.\n• Авто — сначала пробует напрямую, при ошибке переключается на выбранное подключение.\n• Всегда через подключение — все запросы обновлений идут через выбранное подключение.';

	let kdnsData = $state<KeenDNSCloudData | null>(null);
	let kdnsMode = $state<KeenDNSCloudMode>('off');
	let kdnsTarget = $state('');
	let kdnsDirty = $state(false);
	let kdnsLoading = $state(false);
	let kdnsSaving = $state(false);
	let kdnsErr = $state('');

	let connections = $state<Awaited<ReturnType<typeof api.listUpdateConnections>>>([]);
	let updateMode = $state<UpdateConnectionMode>('off');
	let connection = $state('');
	let proxy = $state('');
	let dns = $state('');
	let routeStatus = $state<UpdateRouteStatus | null>(null);
	let loadingConnections = $state(false);
	let savingConnection = $state(false);
	let connectionDirty = $state(false);
	let connectionErr = $state('');

	const showKeenDNS = $derived(Boolean(kdnsData?.supported));
	const kdnsConnections = $derived(kdnsData?.connections ?? []);
	const kdnsGroups = $derived([...new Set(kdnsConnections.map((item) => item.group))]);
	const kdnsTargetMissing = $derived(
		Boolean(kdnsTarget) && !kdnsConnections.some((item) => item.id === kdnsTarget)
	);
	const kdnsBadge = $derived.by<{ text: string; variant: 'neutral' | 'ok' | 'warn' | 'err' | 'blue' }>(() => {
		const st = kdnsData?.status;
		if (!st || !st.enabled || st.route === 'off') return { text: 'Напрямую', variant: 'neutral' };
		if (st.error) return { text: 'Ошибка', variant: 'err' };
		if (st.route === 'direct') return { text: 'Напрямую (доступно)', variant: 'ok' };
		if (st.route === 'tunnel' || st.active) return { text: 'Через туннель', variant: 'blue' };
		return { text: 'Резерв (основной канал)', variant: 'warn' };
	});

	const kdnsBadgeTitle = $derived.by(() => {
		const st = kdnsData?.status;
		if (!st) return undefined;
		const parts: string[] = [];
		if (st.reason) parts.push(st.reason);
		if (st.active && st.interface) parts.push(`${st.interface}, адресов: ${st.addresses}`);
		return parts.length > 0 ? parts.join(' — ') : undefined;
	});

	const updateGroups = $derived([...new Set(connections.map((item) => item.group))]);
	const usesInterface = $derived(connection.startsWith('exit:') || connection.startsWith('iface:'));
	const updateCanApply = $derived(
		connectionDirty &&
			!savingConnection &&
			Boolean(app.settings) &&
			(updateMode === 'off' ||
				(connection !== '' && (connection !== 'proxy' || proxy.trim() !== '')))
	);
	const routeBadge = $derived.by<{ text: string; variant: 'neutral' | 'ok' | 'blue' }>(() => {
		if (routeStatus?.lastRoute === 'direct') return { text: 'Последний запрос напрямую', variant: 'ok' };
		if (routeStatus?.lastRoute === 'proxy') return { text: 'Последний запрос через прокси', variant: 'blue' };
		if (routeStatus?.lastRoute === 'tunnel') return { text: 'Последний запрос через туннель', variant: 'blue' };
		return { text: 'Запросов ещё не было', variant: 'neutral' };
	});

	function parseMode(raw: string): KeenDNSCloudMode {
		return raw === 'auto' || raw === 'always' ? raw : 'off';
	}

	function resolveSavedUpdateMode(): UpdateConnectionMode {
		const savedMode = app.settings?.updateMode;
		if (savedMode === 'off' || savedMode === 'auto' || savedMode === 'always') return savedMode;
		const savedConn = app.settings?.updateConnection ?? '';
		if (!savedConn) return 'off';
		return app.settings?.updateFallbackOnly ? 'auto' : 'always';
	}

	$effect(() => {
		if (!connectionDirty) {
			const saved = app.settings?.updateConnection ?? '';
			updateMode = resolveSavedUpdateMode();
			connection = saved.startsWith('proxy:') ? 'proxy' : saved;
			proxy = saved.startsWith('proxy:') ? saved.slice(6) : '';
			dns = app.settings?.updateDns ?? '';
		}
	});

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
			const nextConn =
				connection === 'proxy' ? (proxy.trim() ? 'proxy:' + proxy.trim() : '') : connection;
			const { settings } = await api.patchSettings({
				updateMode,
				updateConnection: nextConn,
				updateDns: usesInterface ? dns : '',
				updateFallbackOnly: updateMode === 'auto'
			});
			app.settings = settings;
			app.updateInfo = null;
			connectionDirty = false;
			const msg =
				updateMode === 'off'
					? 'Обновления переключены на системное подключение'
					: updateMode === 'auto'
						? 'Включён авто-режим подключения для обновлений'
						: 'Подключение для обновлений сохранено';
			app.notifySuccess(msg);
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
	{#if showKeenDNS}
		<!-- KeenDNS Cloud -->
		<form class="kl-card p-5 min-w-0 flex flex-col gap-3.5" onsubmit={saveKeenDNSCloud}>
			<div class="flex items-start justify-between gap-3">
				<div class="flex items-start gap-3 min-w-0">
					<span class="kl-card-icon blue">
						<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true">
							<path d="M18 10h-1.26A8 8 0 1 0 9 20h9a5 5 0 0 0 0-10z" />
						</svg>
					</span>
					<div class="min-w-0">
						<h2 class="text-[16px] font-semibold m-0">KeenDNS через туннель</h2>
						<p class="text-[13px] m-0 mt-0.5 text-muted">
							Облачный доступ KeenDNS, приложение Keenetic и RMM.
						</p>
					</div>
				</div>
				<div class="flex-none" title={kdnsBadgeTitle}>
					<StatusBadge text={kdnsBadge.text} variant={kdnsBadge.variant} dot />
				</div>
			</div>

			<div class="flex flex-col sm:flex-row sm:items-center justify-between gap-3 pt-3.5 border-t border-border">
				<div class="flex items-center gap-1.5 min-w-0 flex-1">
					<label for="selKdnsMode" class="text-[14px] font-medium">Режим работы</label>
					<InfoTip text={KDNS_MODE_TIP} />
				</div>
				<select
					id="selKdnsMode"
					name="kdnsMode"
					class="kl-select flex-none w-full sm:w-auto"
					value={kdnsMode}
					disabled={kdnsSaving}
					onchange={(e) => {
						kdnsMode = parseMode(e.currentTarget.value);
						kdnsDirty = true;
					}}
				>
					<option value="off">Напрямую</option>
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
						disabled={kdnsLoading || kdnsSaving || kdnsMode === 'off'}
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
					disabled={kdnsSaving || kdnsMode === 'off'}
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

			{#if kdnsData?.prereqs && (!kdnsData.prereqs.netfilterReady || !kdnsData.prereqs.ipsetBin)}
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

			<div class="flex items-center justify-between gap-2 pt-2">
				<span class="text-[12.5px] text-muted min-w-0 truncate">
					{#if kdnsData?.status.active && kdnsData.status.interface}
						<span class="mono">{kdnsData.status.interface}</span> · адресов: {kdnsData.status.addresses}
					{/if}
				</span>
				<button
					type="submit"
					class="kl-btn kl-btn-primary kl-btn-sm flex-none"
					disabled={(!kdnsDirty && !kdnsData?.status.error) || kdnsSaving || (kdnsMode !== 'off' && !kdnsTarget.trim())}
				>
					{kdnsSaving ? 'Применение…' : 'Применить'}
				</button>
			</div>
		</form>
	{/if}

	<!-- Update connection -->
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
						Проверка и загрузка обновлений Keenloom и ядер.
					</p>
				</div>
			</div>
			<div class="flex-none" title={routeStatus?.detail || undefined}>
				<StatusBadge text={routeBadge.text} variant={routeBadge.variant} dot />
			</div>
		</div>

		<div class="flex flex-col sm:flex-row sm:items-center justify-between gap-3 pt-3.5 border-t border-border">
			<div class="flex items-center gap-1.5 min-w-0 flex-1">
				<label for="selUpdateMode" class="text-[14px] font-medium">Режим работы</label>
				<InfoTip text={UPDATE_MODE_TIP} />
			</div>
			<select
				id="selUpdateMode"
				name="updateMode"
				class="kl-select flex-none w-full sm:w-auto"
				value={updateMode}
				disabled={savingConnection || !app.settings}
				onchange={(e) => {
					updateMode = parseMode(e.currentTarget.value);
					connectionDirty = true;
				}}
			>
				<option value="off">Напрямую</option>
				<option value="auto">Авто (при сбое напрямую)</option>
				<option value="always">Всегда через подключение</option>
			</select>
		</div>

		<div class="flex flex-col gap-2 pt-3.5 border-t border-border">
			<div class="flex items-center justify-between gap-2">
				<label for="updateConnection" class="text-[14px] font-medium">Подключение</label>
				<button
					type="button"
					class="kl-btn kl-btn-sm"
					disabled={loadingConnections || savingConnection || updateMode === 'off'}
					onclick={() => void loadConnections()}
				>
					{loadingConnections ? 'Обновление…' : 'Обновить список'}
				</button>
			</div>
			<select
				id="updateConnection"
				class="kl-select w-full min-w-0"
				bind:value={connection}
				onchange={() => (connectionDirty = true)}
				disabled={savingConnection || !app.settings || updateMode === 'off'}
			>
				<option value="">Выберите подключение…</option>
				{#if connection && connection !== 'proxy' && !connections.some((item) => item.id === connection)}
					<option value={connection}>
						{connection.slice(connection.indexOf(':') + 1)}{loadingConnections ? '' : ' (недоступно)'}
					</option>
				{/if}
				{#each updateGroups as group (group)}
					<optgroup label={group}>
						{#each connections.filter((item) => item.group === group) as item (item.id)}
							<option value={item.id}>{item.label}{item.available ? '' : ' (недоступно)'}</option>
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
					disabled={savingConnection || updateMode === 'off'}
					required={updateMode !== 'off'}
				/>
			{:else if usesInterface}
				<label for="updateDns" class="text-[13px] text-muted">DNS через выбранное подключение</label>
				<input
					id="updateDns"
					class="kl-input mono w-full"
					placeholder="1.1.1.1"
					bind:value={dns}
					oninput={() => (connectionDirty = true)}
					disabled={savingConnection || updateMode === 'off'}
				/>
			{/if}
		</div>

		{#if connectionErr}
			<p class="text-[13px] text-err m-0" role="alert">{connectionErr}</p>
		{/if}

		<div class="flex items-center justify-between gap-2 pt-2">
			<span class="text-[12.5px] text-muted min-w-0 truncate">
				{#if (routeStatus?.lastRoute === 'tunnel' || routeStatus?.lastRoute === 'proxy') && routeStatus.detail}
					{routeStatus.detail}
				{/if}
			</span>
			<button
				type="submit"
				class="kl-btn kl-btn-primary kl-btn-sm flex-none"
				disabled={!updateCanApply}
			>
				{savingConnection ? 'Применение…' : 'Применить'}
			</button>
		</div>
	</form>
</div>
