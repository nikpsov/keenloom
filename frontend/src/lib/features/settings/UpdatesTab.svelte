<script lang="ts">
	import { onDestroy, onMount } from 'svelte';
	import { api, type BranchInfo, type UpdateInfo, type UpdateRouteStatus } from '$lib/api';
	import { app } from '$lib/app.svelte';
	import StatusBadge from '$lib/components/ui/StatusBadge.svelte';
	import { getErrorMessage } from '$lib/utils/errors';
	import { formatSizeMB } from '$lib/utils/format';
	import ChangelogModal from './ChangelogModal.svelte';

	/**
	 * Вкладка «Обновления»: выбор ветки GitHub/OPKG, проверка, установка с отслеживанием перезапуска
	 * и просмотр списка изменений (`CHANGELOG.md`).
	 */
	let {
		onOpenBackups
	}: {
		onOpenBackups?: () => void;
	} = $props();

	let selectedBranch = $state(app.settings?.updateBranch || 'main');
	let branches = $state<BranchInfo[]>([]);
	let loadingBranches = $state(false);
	let branchesErr = $state('');
	let branchesRequest = 0;
	let connections = $state<Awaited<ReturnType<typeof api.listUpdateConnections>>>([]);
	let connection = $state('');
	let proxy = $state('');
	let fallbackOnly = $state(false);
	let routeStatus = $state<UpdateRouteStatus | null>(null);
	let groups = $derived([...new Set(connections.map((item) => item.group))]);
	let usesInterface = $derived(connection.startsWith('exit:') || connection.startsWith('iface:'));
	let dns = $state('');
	let loadingConnections = $state(false);
	let savingConnection = $state(false);
	let connectionDirty = $state(false);
	let connectionErr = $state('');

	let checkingUpd = $state(false);
	let applyingUpd = $state(false);
	let updProgress = $state(0);
	let updStage = $state('');
	let updInfo = $state<UpdateInfo | null>(null);
	let updErr = $state('');

	let changelogOpen = $state(false);
	let destroyed = false;
	let reloadTimer: ReturnType<typeof setTimeout> | null = null;

	const effectiveBranch = $derived(selectedBranch || 'main');
	const selectedBranchMeta = $derived(branches.find((b) => b.name === effectiveBranch) ?? null);

	$effect(() => {
		if (!connectionDirty) {
			const saved = app.settings?.updateConnection ?? '';
			connection = saved.startsWith('proxy:') ? 'proxy' : saved;
			proxy = saved.startsWith('proxy:') ? saved.slice(6) : '';
			dns = app.settings?.updateDns ?? '';
			fallbackOnly = Boolean(app.settings?.updateFallbackOnly);
		}
	});

	const routeBadge = $derived.by<{ text: string; variant: 'neutral' | 'ok' | 'blue' } | null>(() => {
		if (!routeStatus?.lastRoute) return null;
		if (routeStatus.lastRoute === 'direct') return { text: 'Напрямую (доступно)', variant: 'ok' };
		if (routeStatus.lastRoute === 'proxy') return { text: 'Через прокси', variant: 'blue' };
		return { text: 'Через туннель', variant: 'blue' };
	});

	async function loadRouteStatus() {
		try {
			routeStatus = await api.getUpdateRouteStatus();
		} catch {
			// ignore
		}
	}

	$effect(() => {
		if (!updInfo && app.updateInfo && app.updateInfo.branch === effectiveBranch) {
			updInfo = app.updateInfo;
		}
	});

	async function loadBranches() {
		const request = ++branchesRequest;
		loadingBranches = true;
		branchesErr = '';
		try {
			const res = await api.listUpdateBranches();
			if (request !== branchesRequest) return;
			branches = res.branches ?? [];
			if (!selectedBranch) {
				selectedBranch = res.activeBranch || 'main';
			}
		} catch (err) {
			if (request === branchesRequest) {
				branchesErr = getErrorMessage(err, 'Не удалось получить список веток с GitHub');
			}
		} finally {
			if (request === branchesRequest) loadingBranches = false;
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
			updInfo = null;
			updErr = '';
			connectionDirty = false;
			app.notifySuccess('Подключение для обновлений сохранено');
			void loadBranches().finally(() => void loadRouteStatus());
		} catch (err) {
			connectionErr = getErrorMessage(err, 'Не удалось сохранить подключение для обновлений');
		} finally {
			savingConnection = false;
		}
	}

	async function checkUpdate() {
		checkingUpd = true;
		updErr = '';
		try {
			updInfo = await api.checkSelfUpdate(effectiveBranch, false);
			if (updInfo.branch === (app.settings?.updateBranch || 'main')) {
				app.updateInfo = updInfo;
			}
			if (updInfo.updateAvailable) {
				app.notify(`Ветка ${updInfo.branch}: доступна сборка ${updInfo.latestVersion}`);
			} else {
				app.notify(`Ветка ${updInfo.branch}: установлена актуальная сборка (${updInfo.latestVersion})`);
			}
		} catch (err) {
			updInfo = null;
			updErr = getErrorMessage(err, 'Ошибка проверки обновлений');
			app.notifyError(updErr);
		} finally {
			checkingUpd = false;
			void loadRouteStatus();
		}
	}

	async function applyUpdate(force = false) {
		const targetVer = updInfo?.latestVersion ?? '';
		const prevVer = updInfo?.currentVersion ?? app.systemInfo?.version ?? '';
		const branchToInstall = effectiveBranch;
		applyingUpd = true;
		updErr = '';
		updProgress = 15;
		updStage = `Скачивание .ipk из ветки ${branchToInstall} и проверка SHA-256…`;
		try {
			const res = await api.applySelfUpdate({
				branch: branchToInstall,
				force,
				saveBranch: true
			});
			if (destroyed) return;
			if (!res.updated) {
				updProgress = 0;
				updStage = '';
				applyingUpd = false;
				app.notify(res.message);
				return;
			}
			updProgress = 45;
			updStage = 'Установка через opkg и перезапуск keenloom…';

			let sawOffline = false;
			for (let i = 0; i < 40; i++) {
				await new Promise((r) => setTimeout(r, 1500));
				if (destroyed) return;
				updProgress = Math.min(92, 45 + Math.round((i / 40) * 45));
				try {
					const r = await fetch('/api/system/info', { credentials: 'same-origin', cache: 'no-store' });
					if (destroyed) return;
					if (r.ok) {
						const info = (await r.json()) as { version?: string };
						const ver = info.version ?? '';
						if (
							(targetVer && ver === targetVer && sawOffline) ||
							(targetVer && ver === targetVer && ver !== prevVer) ||
							(sawOffline && i >= 3)
						) {
							updProgress = 100;
							updStage = `Установлено (${ver || targetVer})! Перезагрузка интерфейса…`;
							reloadTimer = setTimeout(() => location.reload(), 600);
							return;
						}
					} else if (r.status === 401 && sawOffline) {
						updProgress = 100;
						updStage = 'Панель перезапустилась! Перезагрузка интерфейса…';
						reloadTimer = setTimeout(() => location.reload(), 600);
						return;
					}
				} catch {
					sawOffline = true;
					updStage = 'Перезапуск сервиса keenloom на роутере…';
				}
			}
			updStage = 'Таймаут ожидания — обновите страницу вручную.';
			applyingUpd = false;
		} catch (err) {
			if (destroyed) return;
			updProgress = 0;
			updStage = '';
			applyingUpd = false;
			updErr = getErrorMessage(err, 'Ошибка обновления');
			app.notifyError(updErr);
		}
	}

	onMount(() => {
		void loadBranches().finally(() => void loadRouteStatus());
		void loadConnections();
		void loadRouteStatus();
	});

	onDestroy(() => {
		destroyed = true;
		if (reloadTimer) {
			clearTimeout(reloadTimer);
			reloadTimer = null;
		}
	});
</script>

<div class="grid grid-cols-1 lg:grid-cols-2 gap-4 items-start">
	<section class="kl-card p-5 min-w-0 @container flex flex-col gap-3.5">
		<div class="flex items-start gap-3">
			<span class="kl-card-icon ok">
				<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true">
					<path d="M6 3v12" />
					<circle cx="18" cy="6" r="3" />
					<circle cx="6" cy="18" r="3" />
					<path d="M18 9a9 9 0 0 1-9 9" />
				</svg>
			</span>
			<div class="min-w-0">
				<h2 class="text-[16px] font-semibold m-0">Обновление Keenloom</h2>
				<p class="text-[13px] m-0 mt-0.5 text-muted">
					Стабильный релиз (<span class="mono">main</span>) или тестовая ветка.
				</p>
			</div>
		</div>

		<div class="pt-3.5 border-t border-border grid grid-cols-1 gap-2 @[480px]:grid-cols-[minmax(0,1fr)_280px] @[480px]:items-center @[480px]:gap-x-4 @[480px]:gap-y-0.5">
			<label for="selBranch" class="text-[14px] font-medium @[480px]:col-start-1 @[480px]:row-start-1">
				Ветка
			</label>

			<select
				id="selBranch"
				name="updateBranch"
				class="kl-select mono w-full min-w-0 overflow-hidden !whitespace-nowrap truncate @[480px]:col-start-2 @[480px]:row-start-1 @[480px]:row-span-2 @[480px]:!w-[280px]"
				bind:value={selectedBranch}
				onchange={() => {
					updInfo = null;
					updErr = '';
				}}
			>
				{#if branches.length === 0}
					<option value="main">main — стабильная</option>
					<option value="dev">dev — тестовая</option>
					{#if selectedBranch && selectedBranch !== 'main' && selectedBranch !== 'dev'}
						<option value={selectedBranch}>{selectedBranch}</option>
					{/if}
				{:else}
					{#each branches as b (b.name)}
						<option value={b.name}>
							{b.name}{b.name === 'main' ? ' — стабильная' : b.hasBuild ? ` — ${b.commit || b.tag}` : ' — нет сборки'}
						</option>
					{/each}
				{/if}
			</select>

			<div class="min-w-0 @[480px]:col-start-1 @[480px]:row-start-2">
				{#if branchesErr}
					<div class="text-[12px] text-warn">{branchesErr}</div>
				{:else if loadingBranches}
					<div class="text-[12px] text-muted">Загрузка списка веток…</div>
				{:else if selectedBranchMeta}
					<div class="flex items-center gap-1.5 flex-wrap text-[12px] text-muted">
						<span
							class="kl-status-dot"
							class:up={selectedBranchMeta.hasBuild}
							class:warn={!selectedBranchMeta.hasBuild}
						></span>
						<span>{selectedBranchMeta.hasBuild ? 'Сборка готова' : 'Нет сборки'}</span>
						{#if selectedBranchMeta.commit}
							<span class="mono text-faint">· {selectedBranchMeta.commit}</span>
						{/if}
					</div>
				{:else}
					<div class="text-[12px] text-muted">Канал обновлений</div>
				{/if}
			</div>
		</div>

		{#if updErr}
			<div class="text-[13px] px-3 py-2 rounded-md bg-err-soft text-err" role="alert">
				{updErr}
			</div>
		{/if}

		<div class="pt-3.5 border-t border-border flex items-center justify-between gap-4 flex-wrap">
			<div class="flex items-center gap-5 flex-wrap">
				<div>
					<div class="text-[12px] text-faint">Установлена</div>
					<div class="mono text-[13.5px] font-semibold mt-0.5">
						{updInfo?.currentVersion ?? app.systemInfo?.version ?? '—'}
					</div>
				</div>
				{#if updInfo}
					<div>
						<div class="text-[12px] text-faint">
							В ветке{updInfo.size ? ` · ${formatSizeMB(updInfo.size)}` : ''}
						</div>
						<div class="mono text-[13.5px] font-semibold mt-0.5">
							{updInfo.latestVersion}
						</div>
					</div>
				{/if}
			</div>
			{#if updInfo}
				<span class="text-[12px] font-medium flex-none {updInfo.updateAvailable ? 'text-warn' : 'text-ok'}">
					{updInfo.updateAvailable ? 'Доступно обновление' : 'Актуальна'}
				</span>
			{/if}
		</div>

		{#if applyingUpd || updStage}
			<div class="flex flex-col gap-1.5">
				<div class="w-full h-2 rounded-full overflow-hidden bg-input border border-border">
					<div class="h-full transition-all duration-300 bg-accent" style="width: {updProgress}%;"></div>
				</div>
				<div class="text-[12.5px] flex items-center justify-between text-muted gap-2">
					<span>{updStage}</span>
					<span class="mono tabular">{updProgress}%</span>
				</div>
			</div>
		{/if}

		<div class="pt-3.5 border-t border-border flex items-center justify-between gap-3 text-[12px] text-muted">
			<span class="min-w-0">
				{#if app.settings?.autoSnapshotOnUpdate === false}
					Снимок перед обновлением: выключен
				{:else if app.settings?.autoSnapshotIncludeBinaries === true}
					Снимок перед обновлением: с программой
				{:else}
					Снимок перед обновлением: только настройки
				{/if}
			</span>
			{#if onOpenBackups}
				<button
					type="button"
					class="underline text-accent bg-transparent border-0 p-0 cursor-pointer text-[12px] flex-none"
					onclick={onOpenBackups}
				>
					Бэкапы
				</button>
			{/if}
		</div>

		<div class="pt-3.5 border-t border-border flex flex-wrap flex-col items-end gap-2 @[480px]:flex-row @[480px]:items-center @[480px]:justify-between">
			<button type="button" class="kl-btn kl-btn-sm" onclick={() => (changelogOpen = true)}>
				Список изменений
			</button>
			<div class="flex flex-wrap items-center justify-end gap-2">
				<button type="button" class="kl-btn kl-btn-sm" disabled={checkingUpd || applyingUpd || savingConnection || connectionDirty} onclick={() => void checkUpdate()}>
					{checkingUpd ? 'Проверка…' : 'Проверить обновления'}
				</button>
				{#if updInfo}
					<button
						type="button"
						class="kl-btn kl-btn-sm kl-btn-primary"
						disabled={applyingUpd || savingConnection || connectionDirty}
						onclick={() => void applyUpdate(!updInfo?.updateAvailable)}
					>
						{#if applyingUpd}
							Установка…
						{:else if updInfo.updateAvailable}
							Установить
						{:else}
							Переустановить
						{/if}
					</button>
				{/if}
			</div>
		</div>
	</section>

	<section class="kl-card p-5 min-w-0">
		<form class="flex flex-col gap-2" onsubmit={saveConnection}>
			<div class="flex items-center justify-between gap-2 flex-wrap">
				<label for="updateConnection" class="text-[16px] font-semibold">Подключение для обновлений</label>
				{#if routeBadge}
					<StatusBadge text={routeBadge.text} variant={routeBadge.variant} dot />
				{/if}
			</div>
			<p class="text-[13px] text-muted m-0">
				{#if routeStatus?.detail}
					{routeStatus.detail}.
				{:else}
					Через это подключение Keenloom проверяет и загружает обновления программы и ядер компонентов.
				{/if}
			</p>
			<select
				id="updateConnection"
				class="kl-select w-full min-w-0"
				bind:value={connection}
				onchange={() => (connectionDirty = true)}
				disabled={savingConnection || applyingUpd || !app.settings}
			>
				<option value="">Системное подключение</option>
				{#if connection && connection !== 'proxy' && !connections.some((item) => item.id === connection)}
					<option value={connection}>
						{connection.slice(connection.indexOf(':') + 1)}{loadingConnections ? '' : ' — недоступно'}
					</option>
				{/if}
				{#each groups as group (group)}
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
					disabled={savingConnection || applyingUpd}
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
					disabled={savingConnection || applyingUpd}
				/>
			{/if}
			{#if connection !== ''}
				<div class="flex items-center justify-between gap-3 pt-2 border-t border-border">
					<div class="min-w-0">
						<div class="text-[13.5px] font-medium">Только если напрямую недоступно</div>
						<div class="text-[12.5px] text-muted">Сначала пробует GitHub напрямую; при ошибке переключается на выбранное подключение</div>
					</div>
					<input
						type="checkbox"
						switch
						checked={fallbackOnly}
						disabled={savingConnection || applyingUpd}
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
			<div class="flex flex-wrap gap-2">
				<button type="submit" class="kl-btn kl-btn-sm" disabled={!connectionDirty || savingConnection || checkingUpd || applyingUpd}>
					{savingConnection ? 'Сохранение…' : 'Сохранить подключение'}
				</button>
				<button type="button" class="kl-btn kl-btn-sm" disabled={loadingConnections || savingConnection} onclick={() => void loadConnections()}>
					{loadingConnections ? 'Загрузка…' : 'Обновить список'}
				</button>
			</div>
		</form>
	</section>
</div>

<ChangelogModal
	bind:open={changelogOpen}
	branch={effectiveBranch}
	{updInfo}
	{applyingUpd}
	onApplyUpdate={() => void applyUpdate(false)}
/>
