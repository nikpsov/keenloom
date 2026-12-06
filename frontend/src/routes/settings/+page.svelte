<script lang="ts">
	import { onMount } from 'svelte';
	import { api, APIError, type BranchInfo, type UpdateInfo } from '$lib/api';
	import { app } from '$lib/app.svelte';
	import { theme, type ThemeMode } from '$lib/theme.svelte';
	import { ui } from '$lib/ui.svelte';

	type SettingsTab = 'general' | 'updates' | 'access' | 'system';

	const tabs: { id: SettingsTab; label: string }[] = [
		{ id: 'general', label: 'Общие' },
		{ id: 'updates', label: 'Обновления' },
		{ id: 'access', label: 'Доступ' },
		{ id: 'system', label: 'Система' }
	];

	let activeTab = $state<SettingsTab>('general');
	let tabButtons = $state<(HTMLButtonElement | null)[]>([]);

	let listenPort = $state(app.settings?.listenPort ?? 7780);
	let feedUrl = $state(app.settings?.feedUrl ?? '');
	let coresManifestUrl = $state(app.settings?.coresManifestUrl ?? '');
	let githubRepo = $state(app.settings?.githubRepo || 'nikpsov/keenloom');
	let selectedBranch = $state(app.settings?.updateBranch || 'main');
	let customBranch = $state('');

	let saving = $state(false);
	let errorMsg = $state('');
	let restartNote = $state(false);
	let restartingSvc = $state(false);

	let branches = $state<BranchInfo[]>([]);
	let loadingBranches = $state(false);
	let branchesErr = $state('');

	let checkingUpd = $state(false);
	let applyingUpd = $state(false);
	let updProgress = $state(0);
	let updStage = $state('');
	let updInfo = $state<UpdateInfo | null>(null);
	let updErr = $state('');

	$effect(() => {
		if (app.settings) {
			listenPort = app.settings.listenPort;
			feedUrl = app.settings.feedUrl;
			coresManifestUrl = app.settings.coresManifestUrl;
			githubRepo = app.settings.githubRepo || 'nikpsov/keenloom';
			if (!selectedBranch) {
				selectedBranch = app.settings.updateBranch || 'main';
			}
		}
	});

	const effectiveBranch = $derived(customBranch.trim() || selectedBranch || 'main');
	const selectedBranchMeta = $derived(branches.find((b) => b.name === effectiveBranch) ?? null);
	const savedBranch = $derived(app.settings?.updateBranch || 'main');

	const hasNativeFocusgroup = $derived(
		typeof HTMLElement !== 'undefined' && Object.hasOwn(HTMLElement.prototype, 'focusGroup')
	);

	function selectTab(id: SettingsTab, shouldFocus = false) {
		activeTab = id;
		const idx = tabs.findIndex((t) => t.id === id);
		const btn = tabButtons[idx];
		if (btn) {
			if (shouldFocus) btn.focus();
			try {
				(btn as HTMLElement).scrollIntoView({ block: 'nearest', inline: 'nearest' });
			} catch {
				// ignore
			}
		}
		if (id === 'updates' && branches.length === 0 && !loadingBranches) {
			void loadBranches();
		}
	}

	function onTabKeydown(e: KeyboardEvent, idx: number) {
		if (hasNativeFocusgroup) return;
		let next: number | null = null;
		if (e.key === 'ArrowRight') next = (idx + 1) % tabs.length;
		else if (e.key === 'ArrowLeft') next = (idx - 1 + tabs.length) % tabs.length;
		else if (e.key === 'Home') next = 0;
		else if (e.key === 'End') next = tabs.length - 1;
		if (next !== null) {
			e.preventDefault();
			selectTab(tabs[next].id, true);
		}
	}

	function syncBeforeMatch(node: HTMLElement, tabId: SettingsTab) {
		const onBeforeMatch = () => {
			activeTab = tabId;
		};
		node.addEventListener('beforematch', onBeforeMatch);
		return {
			destroy() {
				node.removeEventListener('beforematch', onBeforeMatch);
			}
		};
	}

	async function loadBranches() {
		loadingBranches = true;
		branchesErr = '';
		try {
			const res = await api.listUpdateBranches();
			branches = res.branches ?? [];
			if (!selectedBranch) {
				selectedBranch = res.activeBranch || 'main';
			}
		} catch (err) {
			branchesErr = err instanceof APIError ? err.message : 'Не удалось получить список веток с GitHub';
		} finally {
			loadingBranches = false;
		}
	}

	onMount(() => {
		selectedBranch = app.settings?.updateBranch || 'main';
		void loadBranches();
	});

	async function saveSettings(e: SubmitEvent) {
		e.preventDefault();
		saving = true;
		errorMsg = '';
		restartNote = false;
		try {
			const normBranch = effectiveBranch === 'main' ? '' : effectiveBranch;
			const res = await api.patchSettings({
				listenPort: Number(listenPort),
				feedUrl,
				coresManifestUrl,
				githubRepo: githubRepo.trim(),
				updateBranch: normBranch
			});
			app.settings = res.settings;
			restartNote = res.restartRequired;
			app.notify('Настройки сохранены в settings.json');
		} catch (err) {
			errorMsg = err instanceof APIError ? err.message : 'Ошибка сохранения';
		} finally {
			saving = false;
		}
	}

	async function checkUpdate() {
		checkingUpd = true;
		updErr = '';
		try {
			updInfo = await api.checkSelfUpdate(effectiveBranch);
			if (updInfo.updateAvailable) {
				app.notify(`Ветка ${updInfo.branch}: доступна сборка ${updInfo.latestVersion}`);
			} else {
				app.notify(`Ветка ${updInfo.branch}: установлена актуальная сборка (${updInfo.latestVersion})`);
			}
		} catch (err) {
			updInfo = null;
			updErr = err instanceof APIError ? err.message : 'Ошибка проверки обновлений';
			app.notify(updErr);
		} finally {
			checkingUpd = false;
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
				updProgress = Math.min(92, 45 + Math.round((i / 40) * 45));
				try {
					const r = await fetch('/api/system/info', { credentials: 'same-origin', cache: 'no-store' });
					if (r.ok) {
						const info = (await r.json()) as { version?: string };
						const ver = info.version ?? '';
						if ((targetVer && ver === targetVer && sawOffline) || (targetVer && ver === targetVer && ver !== prevVer) || (sawOffline && i >= 3)) {
							updProgress = 100;
							updStage = `Установлено (${ver || targetVer})! Перезагрузка интерфейса…`;
							setTimeout(() => location.reload(), 600);
							return;
						}
					} else if (r.status === 401 && sawOffline) {
						updProgress = 100;
						updStage = 'Панель перезапустилась! Перезагрузка интерфейса…';
						setTimeout(() => location.reload(), 600);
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
			updProgress = 0;
			updStage = '';
			applyingUpd = false;
			updErr = err instanceof APIError ? err.message : 'Ошибка обновления';
			app.notify(updErr);
		}
	}

	async function restartKeenloom() {
		restartingSvc = true;
		try {
			const res = await api.restartService();
			app.notify(res.message);
			setTimeout(() => location.reload(), 3500);
		} catch (err) {
			restartingSvc = false;
			app.notify(err instanceof APIError ? err.message : 'Не удалось перезапустить службу');
		}
	}

	function formatSize(bytes?: number): string {
		if (!bytes) return '—';
		return `${(bytes / (1024 * 1024)).toFixed(2)} МБ`;
	}

	function formatUptime(sec: number): string {
		if (sec < 60) return `${sec}с`;
		const m = Math.floor(sec / 60);
		if (m < 60) return `${m}м`;
		const h = Math.floor(m / 60);
		return `${h}ч ${m % 60}м`;
	}
</script>

<div>
	<!-- Accessible Horizontal Underline Tabs -->
	<div
		class="kl-tablist kl-tablist-settings"
		role="tablist"
		focusgroup="tablist nomemory"
		aria-label="Разделы настроек"
	>
		{#each tabs as t, i (t.id)}
			{@const selected = activeTab === t.id}
			<button
				bind:this={tabButtons[i]}
				type="button"
				role="tab"
				id="set-tab-{t.id}"
				class="kl-tab"
				aria-selected={selected}
				focusgroupstart={selected ? '' : undefined}
				tabindex={hasNativeFocusgroup ? undefined : selected ? 0 : -1}
				onclick={() => selectTab(t.id)}
				onfocus={() => {
					if (activeTab !== t.id) selectTab(t.id);
				}}
				onkeydown={(e) => onTabKeydown(e, i)}
			>
				<span>{t.label}</span>
				{#if t.id === 'updates' && updInfo?.updateAvailable}
					<span class="kl-tab-count">1</span>
				{/if}
			</button>
		{/each}
	</div>

	<div class="kl-tabpanels">
		<!-- TAB 1: ОБЩИЕ -->
		<div
			role="tabpanel"
			id="set-panel-general"
			aria-labelledby="set-tab-general"
			hidden={activeTab === 'general' ? undefined : ('until-found' as unknown as boolean)}
			use:syncBeforeMatch={'general'}
		>
			<div class="kl-tabpanel-body">
				<div class="grid grid-cols-1 lg:grid-cols-2 gap-4 items-start">
					<!-- Left column -->
					<div class="flex flex-col gap-4">
						<div class="kl-card p-5 flex flex-col gap-4">
							<div class="flex items-start gap-3">
								<span class="kl-card-icon err">
									<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
										<path d="M18.36 6.64a9 9 0 1 1-12.73 0" />
										<line x1="12" y1="2" x2="12" y2="12" />
									</svg>
								</span>
								<div>
									<h2 class="text-[14.5px] font-semibold m-0">Действия</h2>
									<p class="text-xs m-0 mt-0.5" style="color: var(--text-muted);">Управление фоновой службой keenloom на роутере.</p>
								</div>
							</div>

							<div class="flex items-center justify-between gap-4 pt-3 border-t" style="border-color: var(--border);">
								<div>
									<div class="text-[13.5px] font-medium">Перезапуск KeenLoom</div>
									<div class="text-xs" style="color: var(--text-muted);">Выполняет <span class="mono">S99keenloom restart</span></div>
								</div>
								<button type="button" class="kl-btn kl-btn-sm" disabled={restartingSvc} onclick={restartKeenloom}>
									{restartingSvc ? 'Перезапуск…' : 'Перезапустить'}
								</button>
							</div>
						</div>

						<div class="kl-card p-5 flex flex-col gap-3">
							<div class="flex items-start gap-3">
								<span class="kl-card-icon teal">
									<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
										<circle cx="12" cy="12" r="10" />
										<path d="M12 6v6l4 2" />
									</svg>
								</span>
								<div>
									<h2 class="text-[14.5px] font-semibold m-0">Текущая сборка</h2>
									<p class="text-xs m-0 mt-0.5" style="color: var(--text-muted);">
										Активная версия и ветка обновлений на этом роутере.
									</p>
								</div>
							</div>

							<div class="grid grid-cols-2 gap-3 text-xs pt-2 border-t" style="border-color: var(--border);">
								<div>
									<div style="color: var(--text-faint);">Версия</div>
									<div class="mono font-semibold mt-0.5">{app.systemInfo?.version ?? '—'}</div>
								</div>
								<div>
									<div style="color: var(--text-faint);">Ветка обновлений</div>
									<div class="mono font-semibold mt-0.5">{savedBranch}</div>
								</div>
							</div>

							<div>
								<button type="button" class="kl-btn kl-btn-sm" onclick={() => selectTab('updates')}>
									Перейти к выбору ветки и обновлениям →
								</button>
							</div>
						</div>
					</div>

					<!-- Right column: Appearance (awg-manager style) -->
					<div class="kl-card p-5 flex flex-col gap-4">
						<div class="flex items-start gap-3">
							<span class="kl-card-icon indigo">
								<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
									<circle cx="13.5" cy="6.5" r=".5" fill="currentColor" />
									<circle cx="17.5" cy="10.5" r=".5" fill="currentColor" />
									<circle cx="8.5" cy="7.5" r=".5" fill="currentColor" />
									<circle cx="6.5" cy="12.5" r=".5" fill="currentColor" />
									<path d="M12 2C6.5 2 2 6.5 2 12s4.5 10 10 10c.926 0 1.648-.746 1.648-1.688 0-.437-.18-.835-.437-1.125-.29-.289-.438-.652-.438-1.125a1.64 1.64 0 0 1 1.668-1.668h1.996c3.051 0 5.555-2.503 5.555-5.554C21.965 6.012 17.461 2 12 2z" />
								</svg>
							</span>
							<div>
								<h2 class="text-[14.5px] font-semibold m-0">Внешний вид</h2>
								<p class="text-xs m-0 mt-0.5" style="color: var(--text-muted);">Применяется сразу и сохраняется локально в этом браузере.</p>
							</div>
						</div>

						<div class="flex flex-col gap-1.5">
							<label for="selTheme" class="text-xs font-semibold">Цветовая схема</label>
							<select
								id="selTheme"
								class="kl-input"
								value={theme.mode}
								onchange={(e) => theme.set((e.currentTarget as HTMLSelectElement).value as ThemeMode)}
							>
								<option value="dark">KeeneticOS — Тёмная</option>
								<option value="light">KeeneticOS — Светлая</option>
								<option value="system">Системная (сейчас: {theme.systemDark ? 'тёмная' : 'светлая'})</option>
							</select>
						</div>

						<div class="flex items-center justify-between gap-4 pt-3 border-t" style="border-color: var(--border);">
							<div>
								<div class="text-[13.5px] font-medium">Окраска иконок</div>
								<div class="text-xs" style="color: var(--text-muted);">Цветовые акценты карточек настроек</div>
							</div>
							<div class="kl-segmented" role="group" aria-label="Окраска иконок">
								<button type="button" aria-pressed={ui.iconStyle === 'strict'} onclick={() => ui.setIconStyle('strict')}>
									Строгая
								</button>
								<button type="button" aria-pressed={ui.iconStyle === 'color'} onclick={() => ui.setIconStyle('color')}>
									Красочная
								</button>
							</div>
						</div>

						<div class="flex items-center justify-between gap-4 pt-3 border-t" style="border-color: var(--border);">
							<div>
								<div class="text-[13.5px] font-medium">Компактный режим</div>
								<div class="text-xs" style="color: var(--text-muted);">Сужает рабочую область по центру на широких мониторах</div>
							</div>
							<input
								type="checkbox"
								switch
								checked={ui.compact}
								onchange={(e) => ui.setCompact((e.currentTarget as HTMLInputElement).checked)}
								aria-label="Компактный режим"
							/>
						</div>

						<div class="flex items-center justify-between gap-4 pt-3 border-t" style="border-color: var(--border);">
							<div>
								<div class="text-[13.5px] font-medium">Отображать summary</div>
								<div class="text-xs" style="color: var(--text-muted);">Плашка KPI-статистики наверху вкладок клиентов и серверов</div>
							</div>
							<input
								type="checkbox"
								switch
								checked={ui.showSummary}
								onchange={(e) => ui.setShowSummary((e.currentTarget as HTMLInputElement).checked)}
								aria-label="Отображать summary"
							/>
						</div>

						<div class="flex items-center justify-between gap-4 pt-3 border-t" style="border-color: var(--border);">
							<div>
								<div class="text-[13.5px] font-medium">Свернутое боковое меню</div>
								<div class="text-xs" style="color: var(--text-muted);">Компактная панель иконок на десктопе</div>
							</div>
							<input
								type="checkbox"
								switch
								checked={ui.sidebarCollapsed}
								onchange={(e) => ui.setSidebarCollapsed((e.currentTarget as HTMLInputElement).checked)}
								aria-label="Свернутое боковое меню"
							/>
						</div>
					</div>
				</div>
			</div>
		</div>

		<!-- TAB 2: ОБНОВЛЕНИЯ (Поддержка ЛЮБОЙ ветки GitHub!) -->
		<div
			role="tabpanel"
			id="set-panel-updates"
			aria-labelledby="set-tab-updates"
			hidden={activeTab === 'updates' ? undefined : ('until-found' as unknown as boolean)}
			use:syncBeforeMatch={'updates'}
		>
			<div class="kl-tabpanel-body">
				<div class="grid grid-cols-1 lg:grid-cols-2 gap-4 items-start">
					<!-- Branch & Self-Update Card -->
					<div class="kl-card p-5 flex flex-col gap-4">
						<div class="flex items-start justify-between gap-3">
							<div class="flex items-start gap-3">
								<span class="kl-card-icon ok">
									<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
										<path d="M6 3v12" />
										<circle cx="18" cy="6" r="3" />
										<circle cx="6" cy="18" r="3" />
										<path d="M18 9a9 9 0 0 1-9 9" />
									</svg>
								</span>
								<div>
									<h2 class="text-[14.5px] font-semibold m-0">Обновление KeenLoom (любая ветка GitHub)</h2>
									<p class="text-xs m-0 mt-0.5" style="color: var(--text-muted);">
										Выберите <span class="mono">main</span> для стабильного релиза или любую ветку (<span class="mono">dev</span>, <span class="mono">feat/...</span>) для локального теста на роутере.
									</p>
								</div>
							</div>
						</div>

						<div class="flex flex-col gap-1.5">
							<div class="flex items-center justify-between gap-2">
								<label for="selBranch" class="text-xs font-semibold">Ветка обновлений</label>
								<button type="button" class="kl-btn kl-btn-sm !py-0.5 !px-2 !text-[11px]" disabled={loadingBranches} onclick={loadBranches}>
									{loadingBranches ? 'Загрузка…' : 'Обновить список веток'}
								</button>
							</div>
							<select
								id="selBranch"
								class="kl-input mono"
								bind:value={selectedBranch}
								onchange={() => {
									customBranch = '';
									updInfo = null;
									updErr = '';
								}}
							>
								{#if branches.length === 0}
									<option value="main">main (стабильный релиз · OPKG feed)</option>
									<option value="dev">dev (тестовая ветка)</option>
									{#if selectedBranch && selectedBranch !== 'main' && selectedBranch !== 'dev'}
										<option value={selectedBranch}>{selectedBranch}</option>
									{/if}
								{:else}
									{#each branches as b (b.name)}
										<option value={b.name}>
											{b.name}{b.name === 'main' ? ' — стабильный релиз (OPKG)' : b.hasBuild ? ` — сборка готова (${b.commit || b.tag})` : ' — нет сборки'}
										</option>
									{/each}
								{/if}
							</select>

							{#if branchesErr}
								<span class="text-[11.5px]" style="color: var(--warn);">{branchesErr}</span>
							{:else if selectedBranchMeta}
								<div class="flex items-center gap-2 flex-wrap text-[11.5px]">
									{#if selectedBranchMeta.hasBuild}
										<span class="kl-badge kl-badge-ok">Сборка готова</span>
									{:else}
										<span class="kl-badge kl-badge-warn">Сборка ещё не опубликована</span>
									{/if}
									{#if selectedBranchMeta.commit}
										<span class="mono" style="color: var(--text-muted);">коммит {selectedBranchMeta.commit}</span>
									{/if}
									{#if selectedBranchMeta.tag}
										<span class="mono" style="color: var(--text-faint);">тег {selectedBranchMeta.tag}</span>
									{/if}
								</div>
							{/if}
						</div>

						<div class="flex flex-col gap-1">
							<label for="customBranch" class="text-xs font-semibold">Или указать имя ветки вручную (опционально)</label>
							<input
								id="customBranch"
								class="kl-input mono"
								type="text"
								placeholder="Например: feat/my-test-branch"
								bind:value={customBranch}
								oninput={() => {
									updInfo = null;
									updErr = '';
								}}
							/>
						</div>

						{#if updErr}
							<div class="text-xs px-3 py-2 rounded-md" style="background: var(--err-soft); color: var(--err);">
								{updErr}
							</div>
						{/if}

						{#if updInfo}
							<div class="p-3 rounded-md border text-xs flex flex-col gap-1.5" style="background: var(--surface-2); border-color: var(--border);">
								<div class="flex items-center justify-between flex-wrap gap-2">
									<span class="font-semibold">
										Ветка: <span class="mono">{updInfo.branch}</span>
										<span class="kl-badge ml-1">{updInfo.source === 'feed' ? 'OPKG Feed' : 'GitHub Branch'}</span>
									</span>
									<span class="kl-badge {updInfo.updateAvailable ? 'kl-badge-warn' : 'kl-badge-ok'}">
										{updInfo.updateAvailable ? 'Доступна новая сборка' : 'Совпадает с текущей'}
									</span>
								</div>
								<div class="mono" style="color: var(--text-muted);">
									Текущая: {updInfo.currentVersion}{updInfo.currentCommit ? ` (${updInfo.currentCommit})` : ''}
								</div>
								<div class="mono" style="color: var(--text);">
									В ветке: {updInfo.latestVersion}{updInfo.latestCommit ? ` (${updInfo.latestCommit})` : ''} · {updInfo.arch} · {formatSize(updInfo.size)}
								</div>
							</div>
						{/if}

						{#if applyingUpd || updStage}
							<div class="flex flex-col gap-1.5">
								<div class="w-full h-2 rounded-full overflow-hidden" style="background: var(--bg-input); border: 1px solid var(--border);">
									<div
										class="h-full transition-all duration-300"
										style="width: {updProgress}%; background: var(--accent);"
									></div>
								</div>
								<div class="text-xs flex items-center justify-between" style="color: var(--text-muted);">
									<span>{updStage}</span>
									<span class="mono tabular">{updProgress}%</span>
								</div>
							</div>
						{/if}

						<div class="flex items-center gap-2 flex-wrap">
							<button type="button" class="kl-btn" disabled={checkingUpd || applyingUpd} onclick={checkUpdate}>
								{checkingUpd ? 'Проверка…' : `Проверить (${effectiveBranch})`}
							</button>
							{#if updInfo}
								<button
									type="button"
									class="kl-btn kl-btn-primary"
									disabled={applyingUpd}
									onclick={() => applyUpdate(!updInfo?.updateAvailable)}
								>
									{#if applyingUpd}
										Установка…
									{:else if updInfo.updateAvailable}
										Установить {updInfo.latestVersion}
									{:else}
										Переустановить ({updInfo.latestVersion})
									{/if}
								</button>
							{/if}
						</div>
					</div>

					<!-- Sources Form -->
					<form onsubmit={saveSettings} class="kl-card p-5 flex flex-col gap-4">
						<div class="flex items-start gap-3">
							<span class="kl-card-icon">
								<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
									<path d="M4 14.899A7 7 0 1 1 15.71 8h1.79a4.5 4.5 0 0 1 2.5 8.242" />
									<path d="M12 12v9" />
									<path d="m8 17 4 4 4-4" />
								</svg>
							</span>
							<div>
								<h2 class="text-[14.5px] font-semibold m-0">Источники обновлений и манифест ядер</h2>
								<p class="text-xs m-0 mt-0.5" style="color: var(--text-muted);">
									Репозиторий GitHub для сборок веток, стабильный OPKG-фид и манифест бинарников ядер.
								</p>
							</div>
						</div>

						<div class="flex flex-col gap-1">
							<label for="githubRepo" class="text-xs font-semibold">GitHub репозиторий (owner/repo)</label>
							<input id="githubRepo" class="kl-input mono" type="text" bind:value={githubRepo} required />
						</div>

						<div class="flex flex-col gap-1">
							<label for="feedUrl" class="text-xs font-semibold">URL стабильного opkg-фида (main)</label>
							<input id="feedUrl" class="kl-input mono" type="text" bind:value={feedUrl} required />
						</div>

						<div class="flex flex-col gap-1">
							<label for="coresManifestUrl" class="text-xs font-semibold">URL манифеста ядер (cores-manifest.json)</label>
							<input id="coresManifestUrl" class="kl-input mono" type="text" bind:value={coresManifestUrl} required />
						</div>

						{#if errorMsg}
							<div class="text-xs px-3 py-2 rounded-md" style="background: var(--err-soft); color: var(--err);">
								{errorMsg}
							</div>
						{/if}

						<div class="flex justify-end">
							<button type="submit" class="kl-btn kl-btn-primary" disabled={saving}>
								{saving ? 'Сохранение…' : 'Сохранить источники и ветку'}
							</button>
						</div>
					</form>
				</div>
			</div>
		</div>

		<!-- TAB 3: ДОСТУП -->
		<div
			role="tabpanel"
			id="set-panel-access"
			aria-labelledby="set-tab-access"
			hidden={activeTab === 'access' ? undefined : ('until-found' as unknown as boolean)}
			use:syncBeforeMatch={'access'}
		>
			<div class="kl-tabpanel-body">
				<div class="grid grid-cols-1 lg:grid-cols-2 gap-4 items-start">
					<form onsubmit={saveSettings} class="kl-card p-5 flex flex-col gap-4">
						<div class="flex items-start gap-3">
							<span class="kl-card-icon">
								<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
									<rect x="3" y="11" width="18" height="11" rx="2" />
									<path d="M7 11V7a5 5 0 0 1 10 0v4" />
								</svg>
							</span>
							<div>
								<h2 class="text-[14.5px] font-semibold m-0">Веб-интерфейс</h2>
								<p class="text-xs m-0 mt-0.5" style="color: var(--text-muted);">Порт HTTP-сервера панели на роутере (0.0.0.0).</p>
							</div>
						</div>

						<div class="flex flex-col gap-1">
							<label for="listenPort" class="text-xs font-semibold">Порт Web UI</label>
							<input id="listenPort" class="kl-input mono" type="number" min="1024" max="65535" bind:value={listenPort} required />
							<span class="text-[11.5px]" style="color: var(--text-muted);">По умолчанию 7780</span>
						</div>

						{#if restartNote}
							<div class="text-xs px-3 py-2 rounded-md" style="background: var(--warn-soft); color: var(--warn);">
								Порт изменён — выполните перезапуск службы на вкладке «Общие».
							</div>
						{/if}

						<div class="flex justify-end">
							<button type="submit" class="kl-btn kl-btn-primary" disabled={saving}>
								{saving ? 'Сохранение…' : 'Сохранить порт'}
							</button>
						</div>
					</form>

					<div class="kl-card p-5 flex flex-col gap-4">
						<div class="flex items-start gap-3">
							<span class="kl-card-icon ok">
								<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
									<path d="M12 22s8-4 8-10V5l-8-3-8 3v7c0 6 8 10 8 10z" />
								</svg>
							</span>
							<div>
								<h2 class="text-[14.5px] font-semibold m-0">Авторизация KeeneticOS</h2>
								<p class="text-xs m-0 mt-0.5" style="color: var(--text-muted);">
									Проксирование через локальный RCI <span class="mono">/auth</span> (x-ndw2 / x-ndw4-interactive).
								</p>
							</div>
						</div>

						<div class="p-3 rounded-md border text-xs" style="background: var(--surface-2); border-color: var(--border);">
							<div class="font-semibold">Текущая сессия: <span class="mono">{app.auth.login ?? 'admin'}</span></div>
							<div class="mono mt-1" style="color: var(--text-muted);">
								Режим: {app.auth.devMode ? 'dev-no-auth' : 'HttpOnly Cookie (24ч)'}
							</div>
						</div>

						{#if !app.auth.devMode}
							<div>
								<button type="button" class="kl-btn kl-btn-danger" onclick={() => app.logout()}>
									Выйти из сессии
								</button>
							</div>
						{/if}
					</div>
				</div>
			</div>
		</div>

		<!-- TAB 4: СИСТЕМА -->
		<div
			role="tabpanel"
			id="set-panel-system"
			aria-labelledby="set-tab-system"
			hidden={activeTab === 'system' ? undefined : ('until-found' as unknown as boolean)}
			use:syncBeforeMatch={'system'}
		>
			<div class="kl-tabpanel-body">
				<div class="kl-card overflow-hidden">
					<div class="px-4 py-3.5 border-b flex items-center justify-between flex-wrap gap-2" style="border-color: var(--border);">
						<div>
							<h2 class="text-[14.5px] font-semibold m-0">Диагностика окружения KeeneticOS / Entware</h2>
							<p class="text-xs m-0 mt-0.5" style="color: var(--text-muted);">Параметры роутера, архитектуры и сборки keenloom.</p>
						</div>
						<button type="button" class="kl-btn kl-btn-sm" onclick={() => app.refreshSystemInfo()}>Обновить</button>
					</div>
					<div class="kl-table-wrap">
						<table class="kl-table">
							<tbody>
								<tr>
									<td style="color: var(--text-muted); width: 38%;">Модель роутера</td>
									<td><strong>{app.systemInfo?.router?.model || app.systemInfo?.hostname || '—'}</strong></td>
								</tr>
								<tr>
									<td style="color: var(--text-muted);">Версия KeeneticOS</td>
									<td class="mono">{app.systemInfo?.router?.release || '—'}</td>
								</tr>
								<tr>
									<td style="color: var(--text-muted);">Архитектура / ОС</td>
									<td class="mono">{app.systemInfo?.router?.arch || app.systemInfo?.goArch || '—'} ({app.systemInfo?.goOS ?? '—'})</td>
								</tr>
								<tr>
									<td style="color: var(--text-muted);">Версия / Коммит keenloom</td>
									<td class="mono">{app.systemInfo?.version ?? '—'} · {app.systemInfo?.commit ?? '—'} ({app.systemInfo?.buildDate ?? '—'})</td>
								</tr>
								<tr>
									<td style="color: var(--text-muted);">RCI транспорт</td>
									<td>
										<span class="kl-badge {app.systemInfo?.ndmsReady ? 'kl-badge-ok' : 'kl-badge-warn'}">
											{app.systemInfo?.ndmsReady ? `${app.systemInfo.router.transportMode.toUpperCase()} · OK` : 'Офлайн'}
										</span>
									</td>
								</tr>
								<tr>
									<td style="color: var(--text-muted);">Хуки Firewall (netfilter.d)</td>
									<td>
										<span class="kl-badge {app.systemInfo?.hooksInstalled ? 'kl-badge-ok' : 'kl-badge-warn'}">
											{app.systemInfo?.hooksInstalled ? 'Установлены' : 'Не установлены'}
										</span>
									</td>
								</tr>
								<tr>
									<td style="color: var(--text-muted);">Время работы службы</td>
									<td class="mono">{app.systemInfo ? formatUptime(app.systemInfo.uptimeSec) : '—'}</td>
								</tr>
							</tbody>
						</table>
					</div>
				</div>
			</div>
		</div>
	</div>
</div>
