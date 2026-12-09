<script lang="ts">
	import { onMount, tick } from 'svelte';
	import { page } from '$app/state';
	import { api, APIError, type BranchInfo, type ComponentInfo, type UpdateInfo } from '$lib/api';
	import { app } from '$lib/app.svelte';
	import { copyText } from '$lib/clipboard';
	import { theme, type ThemeMode } from '$lib/theme.svelte';
	import { ui } from '$lib/ui.svelte';

	type SettingsTab = 'general' | 'components' | 'updates' | 'access' | 'system';

	const tabs: { id: SettingsTab; label: string }[] = [
		{ id: 'general', label: 'Общие' },
		{ id: 'components', label: 'Компоненты' },
		{ id: 'updates', label: 'Обновления' },
		{ id: 'access', label: 'Доступ' },
		{ id: 'system', label: 'Система' }
	];

	let activeTab = $state<SettingsTab>('general');
	let tabButtons = $state<(HTMLButtonElement | null)[]>([]);

	let busyCompId = $state<string | null>(null);
	let busyArtifactKey = $state<string | null>(null);
	let refreshingComps = $state(false);
	let autoRefreshedManifest = $state(false);
	let installWizardId = $state<string | null>(null);
	let selectedArtifacts = $state<Record<string, boolean>>({});
	let confirmUninstallId = $state<string | null>(null);
	let uninstallPurgeData = $state(false);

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

	let svcLogDlg: HTMLDialogElement | undefined;
	let svcLogLines = $state<string[]>([]);
	let svcLogLoading = $state(false);
	let svcLogPreEl: HTMLPreElement | undefined;

	function componentsSummary(): string {
		const installed = app.components.filter((c) => c.installed);
		if (installed.length === 0) return 'нет установленных';
		return installed
			.map((c) => {
				const cores = (c.cores ?? [])
					.filter((cr) => cr.installed)
					.map((cr) => `${cr.engine.toUpperCase()} ${cr.version || 'local'}`)
					.join(', ');
				return cores ? `${c.name} (${cores})` : c.name;
			})
			.join('; ');
	}

	async function copySystemInfoForIssue() {
		const si = app.systemInfo;
		const lines = [
			`- **Модель роутера:** ${si?.router?.model || si?.hostname || '—'}`,
			`- **KeeneticOS:** ${si?.router?.release || '—'}`,
			`- **Ядро Linux:** ${si?.kernelRelease || '—'}`,
			`- **Архитектура:** ${si?.entwareArch || si?.router?.arch || si?.goArch || '—'} (${si?.goOS ?? '—'}/${si?.goArch ?? '—'})`,
			`- **KeenLoom:** ${si?.version ?? '—'} · \`${si?.commit ?? '—'}\` (ветка: \`${si?.updateBranch || 'main'}\`)`,
			`- **Память (RAM):** свободно ${si?.memFreeMB ?? 0} / ${si?.memTotalMB ?? 0} МБ (KeenLoom: ${si?.appAllocMB ?? 0} МБ)`,
			`- **Компоненты и ядра:** ${componentsSummary()}`,
			`- **NDMS / Хуки:** ${si?.ndmsReady ? `${si.router.transportMode.toUpperCase()} OK` : 'Офлайн'} · хуки ${si?.hooksInstalled ? 'установлены' : 'не установлены'}`
		];
		const ok = await copyText(lines.join('\n'));
		app.notify(ok ? 'Диагностика скопирована — вставьте в GitHub Issue' : 'Не удалось скопировать');
	}

	async function refreshServiceLogs() {
		svcLogLoading = true;
		try {
			const res = await api.systemLogs(300);
			svcLogLines = res.lines ?? [];
			await tick();
			if (svcLogPreEl) svcLogPreEl.scrollTop = svcLogPreEl.scrollHeight;
		} catch (e) {
			app.notifyError(e instanceof APIError ? e.message : 'Ошибка загрузки лога службы');
		} finally {
			svcLogLoading = false;
		}
	}

	async function openServiceLogs() {
		svcLogDlg?.showModal();
		await refreshServiceLogs();
	}

	async function copyServiceLogs() {
		const ok = await copyText(svcLogLines.join('\n'), svcLogDlg);
		app.notify(ok ? 'Лог службы скопирован' : 'Не удалось скопировать лог');
	}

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
		if (id === 'components') {
			void ensureComponentsManifest();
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
		const urlTab = page.url.searchParams.get('tab') as SettingsTab | null;
		if (urlTab && tabs.some((t) => t.id === urlTab)) {
			activeTab = urlTab;
		}
		selectedBranch = app.settings?.updateBranch || 'main';
		void loadBranches();
		void app.refreshComponents().then(() => {
			if (activeTab === 'components') {
				void ensureComponentsManifest();
			}
		});
	});

	async function ensureComponentsManifest() {
		if (autoRefreshedManifest || refreshingComps) return;
		const hasLatest = app.components.some((c) => c.cores?.some((k) => Boolean(k.latestVersion)));
		if (hasLatest) {
			autoRefreshedManifest = true;
			return;
		}
		autoRefreshedManifest = true;
		refreshingComps = true;
		try {
			app.components = await api.refreshComponents();
		} catch {
			// silent background check on first open
		} finally {
			refreshingComps = false;
		}
	}

	function categoryLabel(cat: string): string {
		switch (cat) {
			case 'tunnels':
				return 'Туннели';
			case 'routing':
				return 'Маршрутизация';
			default:
				return 'Инструменты';
		}
	}

	async function refreshComponentsCatalog() {
		refreshingComps = true;
		try {
			app.components = await api.refreshComponents();
			app.notifySuccess('Список версий ядер обновлён');
		} catch (err) {
			app.notifyError(err instanceof APIError ? err.message : 'Не удалось проверить обновления ядер');
		} finally {
			refreshingComps = false;
		}
	}

	function openInstallWizard(comp: ComponentInfo) {
		if (!comp.cores || comp.cores.length === 0) {
			void installComp(comp, []);
			return;
		}
		const sel: Record<string, boolean> = {};
		for (const core of comp.cores) {
			sel[core.engine] = true;
		}
		selectedArtifacts = sel;
		installWizardId = comp.id;
		void ensureComponentsManifest();
	}

	async function installComp(comp: ComponentInfo, artifacts?: string[]) {
		busyCompId = comp.id;
		try {
			await api.installComponent(comp.id, artifacts);
			await app.refreshComponents();
			installWizardId = null;
			app.notifySuccess(`Компонент «${comp.name}» установлен`);
		} catch (err) {
			app.notifyError(err instanceof APIError ? err.message : 'Ошибка установки компонента');
		} finally {
			busyCompId = null;
		}
	}

	async function installArtifact(comp: ComponentInfo, engine: string) {
		const key = `${comp.id}:${engine}`;
		busyArtifactKey = key;
		try {
			await api.installComponentArtifact(comp.id, engine);
			await app.refreshComponents();
			app.notifySuccess(`Ядро ${engine.toUpperCase()} установлено`);
		} catch (err) {
			app.notifyError(err instanceof APIError ? err.message : `Ошибка установки ядра ${engine}`);
		} finally {
			busyArtifactKey = null;
		}
	}

	async function uploadArtifact(comp: ComponentInfo, engine: string, e: Event) {
		const input = e.currentTarget as HTMLInputElement;
		const file = input.files?.[0];
		if (!file) return;
		const key = `${comp.id}:${engine}`;
		busyArtifactKey = key;
		try {
			const fd = new FormData();
			fd.append('file', file);
			const res = await fetch(
				`/api/components/${encodeURIComponent(comp.id)}/artifacts/${encodeURIComponent(engine)}/upload`,
				{
					method: 'POST',
					credentials: 'same-origin',
					body: fd
				}
			);
			const data = await res.json().catch(() => ({}));
			if (!res.ok) throw new Error(data.error || `HTTP ${res.status}`);
			await app.refreshComponents();
			app.notifySuccess(`Архив ядра ${engine.toUpperCase()} загружен и распакован`);
		} catch (err) {
			app.notifyError(err instanceof Error ? err.message : 'Ошибка загрузки архива ядра');
		} finally {
			busyArtifactKey = null;
			input.value = '';
		}
	}

	async function deleteArtifact(comp: ComponentInfo, engine: string) {
		const key = `${comp.id}:${engine}`;
		busyArtifactKey = key;
		try {
			await api.deleteComponentArtifact(comp.id, engine);
			await app.refreshComponents();
			app.notify(`Ядро ${engine.toUpperCase()} удалено`);
		} catch (err) {
			app.notifyError(err instanceof APIError ? err.message : `Ошибка удаления ядра ${engine}`);
		} finally {
			busyArtifactKey = null;
		}
	}

	async function toggleComp(comp: ComponentInfo) {
		busyCompId = comp.id;
		try {
			if (comp.enabled) {
				await api.disableComponent(comp.id);
				app.notify(`Компонент «${comp.name}» отключён`);
			} else {
				await api.enableComponent(comp.id);
				app.notifySuccess(`Компонент «${comp.name}» включён`);
			}
			await app.refreshComponents();
		} catch (err) {
			app.notifyError(err instanceof APIError ? err.message : 'Ошибка переключения компонента');
		} finally {
			busyCompId = null;
		}
	}

	async function confirmUninstall(comp: ComponentInfo) {
		busyCompId = comp.id;
		try {
			await api.uninstallComponent(comp.id, uninstallPurgeData);
			await app.refreshComponents();
			confirmUninstallId = null;
			uninstallPurgeData = false;
			app.notify(`Компонент «${comp.name}» удалён`);
		} catch (err) {
			app.notifyError(err instanceof APIError ? err.message : 'Ошибка удаления компонента');
		} finally {
			busyCompId = null;
		}
	}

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
			app.notifyError(updErr);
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
			app.notifyError(updErr);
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
			app.notifyError(err instanceof APIError ? err.message : 'Не удалось перезапустить службу');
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
				{#if t.id === 'components' && app.activeComponents.length > 0}
					<span class="kl-tab-count tabular">{app.activeComponents.length}</span>
				{/if}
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
									<h2 class="text-[16px] font-semibold m-0">Действия</h2>
									<p class="text-[13px] m-0 mt-0.5" style="color: var(--text-muted);">Управление фоновой службой keenloom на роутере.</p>
								</div>
							</div>

							<div class="flex items-center justify-between gap-4 pt-3.5 border-t" style="border-color: var(--border);">
								<div>
									<div class="text-[14px] font-medium">Перезапуск KeenLoom</div>
									<div class="text-[13px]" style="color: var(--text-muted);">Перезапускает фоновую службу на роутере</div>
								</div>
								<button type="button" class="kl-btn" disabled={restartingSvc} onclick={restartKeenloom}>
									{restartingSvc ? 'Перезапуск…' : 'Перезапустить'}
								</button>
							</div>
						</div>

						<div class="kl-card p-5 flex flex-col gap-3.5">
							<div class="flex items-start gap-3">
								<span class="kl-card-icon teal">
									<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
										<circle cx="12" cy="12" r="10" />
										<path d="M12 6v6l4 2" />
									</svg>
								</span>
								<div>
									<h2 class="text-[16px] font-semibold m-0">Текущая сборка</h2>
									<p class="text-[13px] m-0 mt-0.5" style="color: var(--text-muted);">
										Активная версия и ветка обновлений на этом роутере.
									</p>
								</div>
							</div>

							<div class="grid grid-cols-2 gap-3 text-[14px] pt-3 border-t" style="border-color: var(--border);">
								<div>
									<div class="text-[12px]" style="color: var(--text-faint);">Версия</div>
									<div class="mono font-semibold mt-0.5">{app.systemInfo?.version ?? '—'}</div>
								</div>
								<div>
									<div class="text-[12px]" style="color: var(--text-faint);">Ветка обновлений</div>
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

					<!-- Right column: Clean Appearance (Theme + Show Summary only) -->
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
								<h2 class="text-[16px] font-semibold m-0">Внешний вид</h2>
								<p class="text-[13px] m-0 mt-0.5" style="color: var(--text-muted);">Применяется сразу и сохраняется локально в этом браузере.</p>
							</div>
						</div>

						<div class="flex flex-col gap-1.5">
							<label for="selTheme" class="kl-label">Цветовая схема</label>
							<select
								id="selTheme"
								name="theme"
								class="kl-select"
								value={theme.mode}
								onchange={(e) => theme.set((e.currentTarget as HTMLSelectElement).value as ThemeMode)}
							>
								<option value="dark">KeeneticOS — Тёмная</option>
								<option value="light">KeeneticOS — Светлая</option>
								<option value="system">Системная (сейчас: {theme.systemDark ? 'тёмная' : 'светлая'})</option>
							</select>
						</div>

						<div class="flex items-center justify-between gap-4 pt-3.5 border-t" style="border-color: var(--border);">
							<div>
								<div class="text-[14px] font-medium">Показывать сводку</div>
								<div class="text-[13px]" style="color: var(--text-muted);">Краткая статистика вверху вкладок «Клиенты» и «Серверы»</div>
							</div>
							<input
								type="checkbox"
								switch
								checked={ui.showSummary}
								onchange={(e) => ui.setShowSummary((e.currentTarget as HTMLInputElement).checked)}
								aria-label="Показывать сводку"
							/>
						</div>
					</div>
				</div>
			</div>
		</div>

		<!-- TAB 2: КОМПОНЕНТЫ -->
		<div
			role="tabpanel"
			id="set-panel-components"
			aria-labelledby="set-tab-components"
			hidden={activeTab === 'components' ? undefined : ('until-found' as unknown as boolean)}
			use:syncBeforeMatch={'components'}
		>
			<div class="kl-tabpanel-body">
				<div class="flex flex-col gap-4">
					<div class="kl-card p-4 flex items-center justify-between flex-wrap gap-3">
						<div>
							<div class="font-semibold text-[16px]">Компоненты KeenLoom</div>
							<div class="text-[13px] mt-0.5" style="color: var(--text-muted);">
								Устанавливайте только нужные инструменты и их ядра. Неустановленные компоненты скрыты из меню и не расходуют ресурсы роутера.
							</div>
						</div>
						<button
							type="button"
							class="kl-btn kl-btn-sm"
							title="Загружает актуальные версии ядер с GitHub"
							disabled={refreshingComps}
							onclick={refreshComponentsCatalog}
						>
							{refreshingComps ? 'Проверка…' : 'Проверить обновления'}
						</button>
					</div>

					<div class="grid grid-cols-1 gap-4">
						{#each app.components as comp (comp.id)}
							{@const busy = busyCompId === comp.id}
							<article class="kl-card overflow-hidden flex flex-col justify-between">
								<div class="p-4 flex flex-col gap-3">
									<div class="flex items-start justify-between gap-2 flex-wrap">
										<div class="flex items-center gap-2 flex-wrap">
											<h3 class="text-[16px] font-semibold m-0">{comp.name}</h3>
											{#if comp.badge}
												<span class="kl-badge kl-badge-blue">{comp.badge}</span>
											{/if}
											<span class="kl-badge">{categoryLabel(comp.category)}</span>
											{#if comp.requiresOsMajor}
												<span class="kl-badge mono">KeeneticOS {comp.requiresOsMajor}.x+</span>
											{/if}
										</div>
										<span
											class="kl-badge"
											class:kl-badge-ok={comp.state === 'active'}
											class:kl-badge-warn={comp.state === 'disabled'}
											class:kl-badge-err={comp.state === 'error'}
										>
											{#if comp.state === 'active'}
												Установлен
											{:else if comp.state === 'disabled'}
												Отключён
											{:else if comp.state === 'error'}
												Ошибка
											{:else}
												Не установлен
											{/if}
										</span>
									</div>

									<p class="text-[13px] m-0" style="color: var(--text-muted);">{comp.description}</p>

									{#if comp.lastError}
										<div class="text-[12px] px-3 py-2 rounded-md" style="background: var(--err-soft); color: var(--err);">
											{comp.lastError}
										</div>
									{/if}

									{#if !comp.installed && installWizardId === comp.id && comp.cores && comp.cores.length > 0}
										<div class="p-3.5 rounded-md border flex flex-col gap-2.5" style="background: var(--surface-2); border-color: var(--border);">
											<div class="text-[13px] font-semibold">Выберите ядра для установки вместе с «{comp.name}»</div>
											<div class="text-[12px]" style="color: var(--text-muted);">
												Можно установить только нужное ядро сейчас, а остальные добавить позже.
											</div>
											<div class="flex flex-col gap-2 mt-0.5">
												{#each comp.cores as core (core.engine)}
													<label class="flex items-center justify-between gap-3 p-2 rounded border text-[13px] cursor-pointer" style="border-color: var(--border); background: var(--surface-1);">
														<span class="flex items-center gap-2">
															<input
																type="checkbox"
																checked={Boolean(selectedArtifacts[core.engine])}
																disabled={busy || core.requiresKeenloomUpdate}
																onchange={(e) => {
																	selectedArtifacts = {
																		...selectedArtifacts,
																		[core.engine]: (e.currentTarget as HTMLInputElement).checked
																	};
																}}
															/>
															<strong class="uppercase">{core.engine}</strong>
															{#if core.latestVersion}
																<span class="mono text-[12px]" style="color: var(--text-muted);">{core.latestVersion}</span>
															{/if}
														</span>
														<span class="mono text-[12px]" style="color: var(--text-faint);">
															{core.sizeBytes ? formatSize(core.sizeBytes) : core.arch}
														</span>
													</label>
													{#if app.coreProgress[core.engine] !== undefined}
														<div class="w-full h-1.5 rounded-full overflow-hidden" style="background: var(--bg-input);">
															<div class="h-full transition-all duration-200" style="width: {app.coreProgress[core.engine]}%; background: var(--accent);"></div>
														</div>
													{/if}
												{/each}
											</div>
											<div class="flex items-center gap-2 mt-1 flex-wrap">
												<button
													type="button"
													class="kl-btn kl-btn-sm kl-btn-primary"
													disabled={busy}
													onclick={() => {
														const chosen = Object.entries(selectedArtifacts)
															.filter(([, checked]) => checked)
															.map(([eng]) => eng);
														void installComp(comp, chosen);
													}}
												>
													{busy ? 'Установка…' : 'Установить'}
												</button>
												<button
													type="button"
													class="kl-btn kl-btn-sm"
													disabled={busy}
													onclick={() => (installWizardId = null)}
												>
													Отмена
												</button>
											</div>
										</div>
									{/if}

									{#if comp.installed && comp.cores && comp.cores.length > 0}
										<div class="pt-3 border-t flex flex-col gap-2" style="border-color: var(--border);">
											<div class="text-[12px] font-semibold uppercase tracking-wider" style="color: var(--text-faint);">
												Ядра компонента
											</div>
											<div class="grid grid-cols-1 md:grid-cols-2 gap-2.5">
												{#each comp.cores as core (core.engine)}
													{@const artKey = `${comp.id}:${core.engine}`}
													{@const artBusy = busyArtifactKey === artKey}
													{@const pct = app.coreProgress[core.engine]}
													<div class="p-3 rounded-md border flex flex-col gap-2" style="background: var(--surface-2); border-color: var(--border);">
														<div class="flex items-center justify-between gap-2 flex-wrap">
															<div class="flex items-center gap-2">
																<strong class="uppercase text-[14px]">{core.engine}</strong>
																<span
																	class="kl-badge"
																	class:kl-badge-warn={core.updateAvailable || core.requiresKeenloomUpdate}
																	class:kl-badge-ok={!core.updateAvailable && !core.requiresKeenloomUpdate && core.installed}
																>
																	{#if core.requiresKeenloomUpdate}
																		Нужен Keenloom ≥ {core.minKeenloomVersion}
																	{:else if core.updateAvailable}
																		Обновление {core.latestVersion}
																	{:else if core.installed}
																		{core.version || 'Установлено'}
																	{:else}
																		Не установлено
																	{/if}
																</span>
															</div>
															<span class="mono text-[11px]" style="color: var(--text-faint);">
																{core.sizeBytes ? formatSize(core.sizeBytes) : core.arch}
															</span>
														</div>

														{#if pct !== undefined}
															<div class="flex flex-col gap-1">
																<div class="w-full h-1.5 rounded-full overflow-hidden" style="background: var(--bg-input);">
																	<div class="h-full transition-all duration-200" style="width: {pct}%; background: var(--accent);"></div>
																</div>
																<div class="text-[11px] mono" style="color: var(--text-muted);">Загрузка: {pct}%</div>
															</div>
														{/if}

														<div class="flex items-center gap-1.5 flex-wrap mt-0.5">
															<button
																type="button"
																class="kl-btn kl-btn-sm {!core.installed || core.updateAvailable ? 'kl-btn-primary' : ''}"
																disabled={artBusy || core.requiresKeenloomUpdate}
																onclick={() => installArtifact(comp, core.engine)}
															>
																{#if artBusy}
																	Установка…
																{:else if !core.installed}
																	Установить
																{:else if core.updateAvailable}
																	Обновить
																{:else}
																	Переустановить
																{/if}
															</button>
															<label class="kl-btn kl-btn-sm">
																.tar.gz
																<input type="file" accept=".tar.gz,.tgz" class="hidden" disabled={artBusy} onchange={(e) => uploadArtifact(comp, core.engine, e)} />
															</label>
															{#if core.installed}
																<button
																	type="button"
																	class="kl-btn kl-btn-sm kl-btn-danger"
																	disabled={artBusy}
																	onclick={() => deleteArtifact(comp, core.engine)}
																>
																	Удалить
																</button>
															{/if}
														</div>
													</div>
												{/each}
											</div>
										</div>
									{/if}

									{#if confirmUninstallId === comp.id}
										<div class="p-3 rounded-md border flex flex-col gap-2.5" style="background: var(--surface-2); border-color: var(--border);">
											<div class="text-[13px] font-medium">Удалить компонент «{comp.name}»?</div>
											<div class="text-[12px]" style="color: var(--text-muted);">
												Процессы компонента будут остановлены, скачанные бинарники ядер удалены, а раздел скрыт из меню.
											</div>
											<label class="flex items-center gap-2 text-[12px] cursor-pointer">
												<input type="checkbox" bind:checked={uninstallPurgeData} />
												<span>Также удалить все настройки и данные компонента</span>
											</label>
											<div class="flex items-center gap-2">
												<button
													type="button"
													class="kl-btn kl-btn-sm kl-btn-danger"
													disabled={busy}
													onclick={() => confirmUninstall(comp)}
												>
													{busy ? 'Удаление…' : 'Подтвердить удаление'}
												</button>
												<button
													type="button"
													class="kl-btn kl-btn-sm"
													disabled={busy}
													onclick={() => {
														confirmUninstallId = null;
														uninstallPurgeData = false;
													}}
												>
													Отмена
												</button>
											</div>
										</div>
									{/if}
								</div>

								<div class="px-4 py-3 border-t flex items-center justify-between flex-wrap gap-2" style="background: color-mix(in srgb, var(--surface-2) 55%, transparent); border-color: var(--border);">
									{#if !comp.installed}
										{#if installWizardId !== comp.id}
											<button
												type="button"
												class="kl-btn kl-btn-sm kl-btn-primary"
												disabled={busy}
												onclick={() => openInstallWizard(comp)}
											>
												{busy ? 'Установка…' : 'Установить'}
											</button>
										{/if}
									{:else}
										<div class="flex items-center gap-2 flex-wrap">
											{#if comp.enabled && comp.nav}
												<a href={comp.nav.href} class="kl-btn kl-btn-sm kl-btn-primary no-underline">Открыть</a>
											{/if}
											<button
												type="button"
												class="kl-btn kl-btn-sm"
												disabled={busy}
												onclick={() => toggleComp(comp)}
											>
												{busy ? '…' : comp.enabled ? 'Отключить' : 'Включить'}
											</button>
											{#if confirmUninstallId !== comp.id}
												<button
													type="button"
													class="kl-btn kl-btn-sm kl-btn-danger"
													disabled={busy}
													onclick={() => {
														confirmUninstallId = comp.id;
														uninstallPurgeData = false;
													}}
												>
													Удалить
												</button>
											{/if}
										</div>
									{/if}
								</div>
							</article>
						{/each}
					</div>
				</div>
			</div>
		</div>

		<!-- TAB 3: ОБНОВЛЕНИЯ -->
		<div
			role="tabpanel"
			id="set-panel-updates"
			aria-labelledby="set-tab-updates"
			hidden={activeTab === 'updates' ? undefined : ('until-found' as unknown as boolean)}
			use:syncBeforeMatch={'updates'}
		>
			<div class="kl-tabpanel-body">
				<div class="grid grid-cols-1 lg:grid-cols-2 gap-4 items-start">
					<div class="kl-card p-5 flex flex-col gap-4">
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
								<h2 class="text-[16px] font-semibold m-0">Обновление KeenLoom (ветка GitHub)</h2>
								<p class="text-[13px] m-0 mt-0.5" style="color: var(--text-muted);">
									Выберите <span class="mono">main</span> для стабильного релиза или любую ветку (<span class="mono">dev</span>, <span class="mono">feat/...</span>) для тестов.
								</p>
							</div>
						</div>

						<div class="flex flex-col gap-1.5">
							<div class="flex items-center justify-between gap-2">
								<label for="selBranch" class="kl-label">Ветка обновлений</label>
								<button type="button" class="kl-btn kl-btn-sm" disabled={loadingBranches} onclick={loadBranches}>
									{loadingBranches ? 'Загрузка…' : 'Обновить список'}
								</button>
							</div>
							<select
								id="selBranch"
								name="updateBranch"
								class="kl-select mono"
								bind:value={selectedBranch}
								onchange={() => {
									customBranch = '';
									updInfo = null;
									updErr = '';
								}}
							>
								{#if branches.length === 0}
									<option value="main">main — стабильный релиз (OPKG)</option>
									<option value="dev">dev — тестовая ветка</option>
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
								<span class="kl-hint" style="color: var(--warn);">{branchesErr}</span>
							{:else if selectedBranchMeta}
								<div class="flex items-center gap-2 flex-wrap text-[13px]">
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

						<div class="flex flex-col gap-1.5">
							<label for="customBranch" class="kl-label">Или указать имя ветки вручную (опционально)</label>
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
							<div class="text-[13px] px-3 py-2 rounded-md" style="background: var(--err-soft); color: var(--err);">
								{updErr}
							</div>
						{/if}

						{#if updInfo}
							<div class="p-3.5 rounded-md border text-[13px] flex flex-col gap-1.5" style="background: var(--surface-2); border-color: var(--border);">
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
								<div class="text-[13px] flex items-center justify-between" style="color: var(--text-muted);">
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
								<h2 class="text-[16px] font-semibold m-0">Источники обновлений</h2>
								<p class="text-[13px] m-0 mt-0.5" style="color: var(--text-muted);">
									Репозиторий GitHub для сборок веток, стабильный OPKG-фид и манифест ядер.
								</p>
							</div>
						</div>

						<div class="flex flex-col gap-1.5">
							<label for="githubRepo" class="kl-label">GitHub репозиторий (owner/repo)</label>
							<input id="githubRepo" class="kl-input mono" type="text" bind:value={githubRepo} required />
						</div>

						<div class="flex flex-col gap-1.5">
							<label for="feedUrl" class="kl-label">URL стабильного opkg-фида (main)</label>
							<input id="feedUrl" class="kl-input mono" type="text" bind:value={feedUrl} required />
						</div>

						<div class="flex flex-col gap-1.5">
							<label for="coresManifestUrl" class="kl-label">URL манифеста ядер (cores-manifest.json)</label>
							<input id="coresManifestUrl" class="kl-input mono" type="text" bind:value={coresManifestUrl} required />
						</div>

						{#if errorMsg}
							<div class="text-[13px] px-3 py-2 rounded-md" style="background: var(--err-soft); color: var(--err);">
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
								<h2 class="text-[16px] font-semibold m-0">Веб-интерфейс</h2>
								<p class="text-[13px] m-0 mt-0.5" style="color: var(--text-muted);">Порт веб-панели на роутере.</p>
							</div>
						</div>

						<div class="flex flex-col gap-1.5">
							<label for="listenPort" class="kl-label">Порт Web UI</label>
							<input id="listenPort" class="kl-input mono" type="number" min="1024" max="65535" bind:value={listenPort} required />
							<span class="kl-hint">По умолчанию 7780</span>
						</div>

						{#if restartNote}
							<div class="text-[13px] px-3 py-2 rounded-md" style="background: var(--warn-soft); color: var(--warn);">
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
								<h2 class="text-[16px] font-semibold m-0">Авторизация KeeneticOS</h2>
								<p class="text-[13px] m-0 mt-0.5" style="color: var(--text-muted);">
									Вход выполняется по логину и паролю администратора роутера Keenetic.
								</p>
							</div>
						</div>

						<div class="p-3.5 rounded-md border text-[13px]" style="background: var(--surface-2); border-color: var(--border);">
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
							<h2 class="text-[16px] font-semibold m-0">Диагностика окружения KeeneticOS / Entware</h2>
							<p class="text-[13px] m-0 mt-0.5" style="color: var(--text-muted);">Параметры роутера, архитектуры, памяти и сборки keenloom для баг-репортов.</p>
						</div>
						<div class="flex items-center gap-1.5 flex-wrap">
							<button type="button" class="kl-btn kl-btn-primary kl-btn-sm" onclick={copySystemInfoForIssue}>
								Копировать для Issue
							</button>
							<a href="/api/system/diagnostics/logs" download class="kl-btn kl-btn-sm no-underline">
								Скачать логи
							</a>
							<button type="button" class="kl-btn kl-btn-sm" onclick={openServiceLogs}>
								Лог службы
							</button>
							<button type="button" class="kl-btn kl-btn-sm" onclick={() => app.refreshSystemInfo()}>
								Обновить
							</button>
						</div>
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
									<td style="color: var(--text-muted);">Ядро Linux</td>
									<td class="mono">{app.systemInfo?.kernelRelease || '—'}</td>
								</tr>
								<tr>
									<td style="color: var(--text-muted);">Архитектура Entware / Go</td>
									<td class="mono">
										{app.systemInfo?.entwareArch || app.systemInfo?.router?.arch || '—'} ({app.systemInfo?.goOS ?? '—'}/{app.systemInfo?.goArch ?? '—'})
									</td>
								</tr>
								<tr>
									<td style="color: var(--text-muted);">Версия / Коммит keenloom</td>
									<td class="mono">
										{app.systemInfo?.version ?? '—'} · {app.systemInfo?.commit ?? '—'} · ветка {app.systemInfo?.updateBranch || 'main'} ({app.systemInfo?.buildDate ?? '—'})
									</td>
								</tr>
								<tr>
									<td style="color: var(--text-muted);">Память (RAM)</td>
									<td class="mono">
										{#if app.systemInfo?.memTotalMB}
											свободно {app.systemInfo.memFreeMB} / {app.systemInfo.memTotalMB} МБ · KeenLoom {app.systemInfo.appAllocMB} МБ
										{:else}
											KeenLoom {app.systemInfo?.appAllocMB ?? 0} МБ
										{/if}
									</td>
								</tr>
								<tr>
									<td style="color: var(--text-muted);">Компоненты и ядра</td>
									<td class="mono">{componentsSummary()}</td>
								</tr>
								<tr>
									<td style="color: var(--text-muted);">Связь с роутером</td>
									<td>
										<span class="kl-badge {app.systemInfo?.ndmsReady ? 'kl-badge-ok' : 'kl-badge-warn'}">
											{app.systemInfo?.ndmsReady ? `${app.systemInfo.router.transportMode.toUpperCase()} · OK` : 'Офлайн'}
										</span>
									</td>
								</tr>
								<tr>
									<td style="color: var(--text-muted);">Правила межсетевого экрана</td>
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

<!-- Live Service Log Modal -->
<dialog
	bind:this={svcLogDlg}
	closedby="any"
	aria-labelledby="svcLogTitle"
	class="kl-dialog"
	style="width: min(700px, calc(100vw - 24px));"
	onclick={(e) => { if (e.target === svcLogDlg) svcLogDlg?.close(); }}
>
	<div class="px-5 py-3.5 border-b flex items-center justify-between gap-2" style="border-color: var(--border);">
		<div class="flex items-center gap-2 min-w-0">
			<h2 id="svcLogTitle" class="text-[16px] font-bold m-0 truncate">Лог службы keenloom</h2>
			<span class="kl-badge mono">tmpfs · ≤ 512 КБ</span>
		</div>
		<button type="button" class="kl-icon-btn" onclick={() => svcLogDlg?.close()} aria-label="Закрыть">✕</button>
	</div>
	<div class="p-0">
		<pre
			bind:this={svcLogPreEl}
			class="mono text-[13px] leading-relaxed p-4 overflow-auto max-h-[400px] m-0 whitespace-pre-wrap break-all"
			style="background: var(--bg-code); color: var(--text-muted);"
		>{svcLogLoading && svcLogLines.length === 0 ? 'Загрузка…' : svcLogLines.length ? svcLogLines.join('\n') : 'Лог службы пока пуст.'}</pre>
	</div>
	<div class="px-5 py-3 border-t flex items-center justify-between gap-2" style="background: var(--surface-2); border-color: var(--border);">
		<div class="flex items-center gap-2">
			<button type="button" class="kl-btn kl-btn-sm" disabled={svcLogLoading} onclick={refreshServiceLogs}>Обновить</button>
			<button type="button" class="kl-btn kl-btn-sm" onclick={copyServiceLogs}>Копировать</button>
			<a href="/api/system/diagnostics/logs" download class="kl-btn kl-btn-sm no-underline">Скачать диагностику</a>
		</div>
		<button type="button" class="kl-btn kl-btn-primary kl-btn-sm" onclick={() => svcLogDlg?.close()}>Закрыть</button>
	</div>
</dialog>
