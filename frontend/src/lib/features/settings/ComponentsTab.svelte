<script lang="ts">
	import { onMount } from 'svelte';
	import { api, type ComponentInfo } from '$lib/api';
	import { app } from '$lib/app.svelte';
	import { createVisibleRefresh } from '$lib/utils/async';
	import MoreMenu from '$lib/components/ui/MoreMenu.svelte';
	import { getErrorMessage } from '$lib/utils/errors';
	import { formatSizeMB } from '$lib/utils/format';
	import CoresModal from './CoresModal.svelte';

	/**
	 * Вкладка «Компоненты»: каталог модулей keenloom, установка/удаление и управление их ядрами.
	 */
	let busyCompId = $state<string | null>(null);
	let refreshingComps = $state(false);
	let autoRefreshedManifest = $state(false);

	let installWizardId = $state<string | null>(null);
	let selectedArtifacts = $state<Record<string, boolean>>({});
	let confirmUninstallId = $state<string | null>(null);
	let uninstallPurgeData = $state(false);

	let restartHintByComp = $state<Record<string, string[]>>({});
	let coresOpen = $state(false);
	let coresCompId = $state<string | null>(null);
	const coresComp = $derived(app.components.find((c) => c.id === coresCompId) ?? null);

	function categoryLabel(cat: string): string {
		if (cat === 'tunnels') return 'Туннели';
		if (cat === 'routing') return 'Маршрутизация';
		return 'Инструменты';
	}

	function compCoreUpdatesCount(comp: ComponentInfo): number {
		if (!comp.installed || !comp.cores) return 0;
		return comp.cores.filter((c) => c.installed && c.updateAvailable).length;
	}

	function formatCoresSummary(comp: ComponentInfo): string {
		if (!comp.cores || comp.cores.length === 0) return '';
		const installed = comp.cores.filter((c) => c.installed);
		if (installed.length === 0) return 'Ядра не установлены';
		return installed.map((c) => `${c.engine.toUpperCase()} ${c.version || ''}`.trim()).join(' · ');
	}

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

	async function refreshComponentsCatalog() {
		refreshingComps = true;
		try {
			app.components = await api.refreshComponents();
			app.notifySuccess('Список версий ядер обновлён');
		} catch (err) {
			app.notifyError(getErrorMessage(err, 'Не удалось проверить обновления ядер'));
		} finally {
			refreshingComps = false;
		}
	}

	function openCoresModal(compId: string) {
		coresCompId = compId;
		void ensureComponentsManifest();
		coresOpen = true;
	}

	function openInstallWizard(comp: ComponentInfo) {
		if (!comp.cores || comp.cores.length === 0) {
			void installComp(comp, []);
			return;
		}
		const sel: Record<string, boolean> = {};
		const lowMem = (app.systemInfo?.memTotalMB ?? 0) > 0 && (app.systemInfo?.memTotalMB ?? 0) < 200;
		for (const core of comp.cores) {
			if (core.roles) {
				for (const r of core.roles) sel[core.engine + ':' + r.role] = !core.requiresKeenloomUpdate;
			} else if (comp.id === 'routing') {
				const recommended = lowMem ? 'sing-box-lite' : 'sing-box';
				sel[core.engine] = core.engine === recommended && !core.requiresKeenloomUpdate;
			} else {
				sel[core.engine] = !core.requiresKeenloomUpdate;
			}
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
			app.notifyError(getErrorMessage(err, 'Ошибка установки компонента'));
		} finally {
			busyCompId = null;
		}
	}

	function markCoreRestartHint(compId: string, engine: string) {
		const cur = restartHintByComp[compId] ?? [];
		if (cur.includes(engine)) return;
		restartHintByComp = { ...restartHintByComp, [compId]: [...cur, engine] };
	}

	function clearCoreRestartHint(compId: string, engine?: string) {
		const cur = restartHintByComp[compId];
		if (!cur || cur.length === 0) return;
		if (!engine) {
			const next = { ...restartHintByComp };
			delete next[compId];
			restartHintByComp = next;
			return;
		}
		const filtered = cur.filter((e) => e !== engine);
		if (filtered.length === 0) {
			const next = { ...restartHintByComp };
			delete next[compId];
			restartHintByComp = next;
		} else {
			restartHintByComp = { ...restartHintByComp, [compId]: filtered };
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
			app.notifyError(getErrorMessage(err, 'Ошибка переключения компонента'));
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
			app.notifyError(getErrorMessage(err, 'Ошибка удаления компонента'));
		} finally {
			busyCompId = null;
		}
	}

	onMount(() => {
		const initial = createVisibleRefresh(ensureComponentsManifest, 0);
		initial.schedule();
		return initial.cancel;
	});
</script>

<div class="flex flex-col gap-4">
	<div class="kl-card p-4 flex items-center justify-between flex-wrap gap-3">
		<div>
			<div class="flex items-center gap-2 flex-wrap">
				<div class="font-semibold text-[16px]">Компоненты keenloom</div>
				{#if app.systemInfo?.coresManifestBranchTag}
					<span
						class="kl-badge kl-badge-blue mono"
						title="Для текущей веточной сборки автоматически используются тестовые ядра из {app.systemInfo.coresManifestBranchTag} (при отсутствии — откат на cores-latest)"
					>
						ядра: {app.systemInfo.coresManifestBranchTag}
					</span>
				{/if}
			</div>
			<div class="text-[13px] mt-0.5 text-muted">
				Устанавливайте только нужные инструменты и их ядра. Неустановленные компоненты скрыты из меню и не расходуют ресурсы роутера.
			</div>
		</div>
		<button
			type="button"
			class="kl-btn kl-btn-sm"
			title="Загружает актуальные версии ядер с GitHub"
			disabled={refreshingComps}
			onclick={() => void refreshComponentsCatalog()}
		>
			{refreshingComps ? 'Проверка…' : 'Проверить обновления'}
		</button>
	</div>

	<div class="grid grid-cols-1 md:grid-cols-2 gap-3">
		{#each app.components as comp (comp.id)}
			{@const busy = busyCompId === comp.id}
			{@const coreUpdates = compCoreUpdatesCount(comp)}
			{@const metaParts = [categoryLabel(comp.category), comp.badge, comp.requiresOsMajor ? `KeeneticOS ${comp.requiresOsMajor}.x+` : ''].filter(Boolean)}
			<article class="kl-card p-4 flex flex-col justify-between gap-3.5">
				<div class="flex flex-col gap-2.5">
					<div class="flex items-start justify-between gap-2.5">
						<div class="min-w-0">
							<div class="flex items-center gap-2.5 min-w-0">
								<span
									class="kl-status-dot"
									class:up={comp.state === 'active'}
									class:warn={comp.state === 'disabled'}
									class:err={comp.state === 'error'}
									title={comp.state === 'active' ? 'Активен' : comp.state === 'disabled' ? 'Отключён' : comp.state === 'error' ? 'Ошибка' : 'Не установлен'}
								></span>
								<h3 class="text-[15px] font-semibold m-0 truncate">{comp.name}</h3>
							</div>
							{#if metaParts.length > 0}
								<div class="text-[12px] mt-0.5 truncate text-faint">
									{metaParts.join(' · ')}
								</div>
							{/if}
						</div>

						{#if comp.installed}
							<div class="flex items-center gap-2 flex-none">
								<MoreMenu label="Действия с компонентом {comp.name}">
									{#snippet children(close)}
										{#if comp.enabled && comp.nav}
											<a href={comp.nav.href} class="kl-more-menu-item no-underline" onclick={close}>
												Открыть раздел
											</a>
										{/if}
										{#if comp.cores && comp.cores.length > 0}
											<button
												type="button"
												class="kl-more-menu-item"
												onclick={() => {
													close();
													openCoresModal(comp.id);
												}}
											>
												Управление ядрами
											</button>
										{/if}
										<button
											type="button"
											class="kl-more-menu-item is-danger"
											disabled={busy}
											onclick={() => {
												close();
												confirmUninstallId = comp.id;
												uninstallPurgeData = false;
											}}
										>
											Удалить компонент
										</button>
									{/snippet}
								</MoreMenu>
								<input
									type="checkbox"
									switch
									checked={comp.enabled}
									disabled={busy}
									aria-label={comp.enabled ? `Отключить ${comp.name}` : `Включить ${comp.name}`}
									title={comp.enabled ? 'Отключить' : 'Включить'}
									onchange={() => void toggleComp(comp)}
								/>
							</div>
						{/if}
					</div>

					<p class="text-[13px] m-0 text-muted">{comp.description}</p>

					{#if comp.lastError}
						<div class="text-[12px] px-3 py-2 rounded-md bg-err-soft text-err">
							{comp.lastError}
						</div>
					{/if}

					{#if (restartHintByComp[comp.id]?.length ?? 0) > 0}
						{@const updatedEngines = restartHintByComp[comp.id]}
						<div
							class="p-2.5 rounded-md border flex items-center justify-between gap-2 flex-wrap text-[12px] bg-warn-soft text-warn"
							style="border-color: color-mix(in srgb, var(--warn) 38%, transparent);"
						>
							<span>
								<strong>Перезапустите туннели:</strong>
								{updatedEngines.map((e) => e.toUpperCase()).join(', ')}
								{updatedEngines.length === 1 ? ' обновлено' : ' обновлены'} на диске.
							</span>
							<div class="flex items-center gap-1.5">
								{#if comp.enabled && comp.nav}
									<a href={comp.nav.href} class="kl-btn kl-btn-sm no-underline">Открыть →</a>
								{/if}
								<button type="button" class="kl-btn kl-btn-sm" onclick={() => clearCoreRestartHint(comp.id)}>
									Понятно
								</button>
							</div>
						</div>
					{/if}

					{#if !comp.installed && installWizardId === comp.id && comp.cores && comp.cores.length > 0}
						<div class="p-3 rounded-md border border-border bg-surface-2 flex flex-col gap-2">
							<div class="text-[13px] font-semibold">Выберите ядра для установки</div>
							{#if comp.cores[0].freeBytes !== undefined}
								<div class="text-[12px] text-muted">Свободно на накопителе · {comp.cores[0].freeBytes ? formatSizeMB(comp.cores[0].freeBytes) : '0 МБ'}</div>
							{/if}
							<div class="flex flex-col gap-1.5">
								{#each comp.cores as core (core.engine)}
									{#if core.roles}
										<div class="p-2 rounded border border-border bg-surface text-[13px]">
											<strong class="uppercase">{core.engine}</strong>
											<span class="text-muted">{core.latestVersion ?? core.arch}</span>
											{#if core.requiresKeenloomUpdate}Нужен Keenloom ≥ {core.minKeenloomVersion}{/if}
											{#each core.roles as r}
												<label class="flex items-center gap-2 py-1 cursor-pointer">
													<input type="checkbox" bind:checked={selectedArtifacts[core.engine + ':' + r.role]} disabled={busy || core.requiresKeenloomUpdate} />
													{r.role === 'server' ? 'Сервер' : 'Клиент'}
													{#if r.downloadBytes}<span class="ml-auto text-muted">↓ {formatSizeMB(r.downloadBytes)}</span>{/if}
												</label>
											{/each}
											{#if core.sizeBytes && (!core.roles[0]?.downloadBytes || (selectedArtifacts[core.engine + ':server'] && selectedArtifacts[core.engine + ':client']))}
												<span class="text-muted">Общий архив ↓ {formatSizeMB(core.sizeBytes)}</span>
											{/if}
										</div>
									{:else}
									<label class="flex items-center justify-between gap-3 p-2 rounded border border-border bg-surface text-[13px] cursor-pointer">
										<span class="flex items-center gap-2">
											<input
												type="checkbox"
												checked={Boolean(selectedArtifacts[core.engine])}
												disabled={busy || core.requiresKeenloomUpdate}
												onchange={(e) => {
													selectedArtifacts = {
														...selectedArtifacts,
														[core.engine]: e.currentTarget.checked
													};
												}}
											/>
											<strong class="uppercase">{core.engine}</strong>
											{#if core.latestVersion}
												<span class="mono text-[12px] text-muted">{core.latestVersion}</span>
											{/if}
										</span>
										<span class="mono text-[12px] text-faint">
											{core.sizeBytes ? formatSizeMB(core.sizeBytes) : core.arch}
										</span>
									</label>
									{/if}
									{#if app.coreProgress[core.engine] !== undefined}
										<div class="w-full h-1.5 rounded-full overflow-hidden bg-input">
											<div class="h-full transition-all duration-200 bg-accent" style="width: {app.coreProgress[core.engine]}%;"></div>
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
										const chosen = (comp.cores ?? []).flatMap(({ engine, roles, requiresKeenloomUpdate }) => {
											if (requiresKeenloomUpdate) return [];
											if (!roles) return selectedArtifacts[engine] ? [engine] : [];
											const keys = roles.map(r => engine + ':' + r.role).filter(k => selectedArtifacts[k]);
											return keys.length === roles.length ? [engine] : keys;
										});
										void installComp(comp, chosen);
									}}
								>
									{busy ? 'Установка…' : 'Установить'}
								</button>
								<button type="button" class="kl-btn kl-btn-sm" disabled={busy} onclick={() => (installWizardId = null)}>
									Отмена
								</button>
							</div>
						</div>
					{/if}

					{#if confirmUninstallId === comp.id}
						<div class="p-3 rounded-md border border-border bg-surface-2 flex flex-col gap-2">
							<div class="text-[13px] font-medium">Удалить компонент «{comp.name}»?</div>
							<div class="text-[12px] text-muted">
								Процессы будут остановлены, бинарники ядер удалены, а раздел скрыт из меню.
							</div>
							<label class="flex items-center gap-2 text-[12px] cursor-pointer">
								<input type="checkbox" bind:checked={uninstallPurgeData} />
								<span>Также удалить все настройки и данные</span>
							</label>
							<div class="flex items-center gap-2">
								<button type="button" class="kl-btn kl-btn-sm kl-btn-danger" disabled={busy} onclick={() => void confirmUninstall(comp)}>
									{busy ? 'Удаление…' : 'Подтвердить'}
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

				<div class="pt-2.5 border-t border-border flex items-center justify-between gap-2 flex-wrap text-[12px]">
					{#if !comp.installed}
						<span class="text-faint">Не установлен</span>
						{#if installWizardId !== comp.id}
							<button type="button" class="kl-btn kl-btn-sm kl-btn-primary" disabled={busy} onclick={() => openInstallWizard(comp)}>
								{busy ? 'Установка…' : 'Установить'}
							</button>
						{/if}
					{:else if comp.cores && comp.cores.length > 0}
						<div class="flex items-center gap-2 min-w-0 flex-wrap">
							<span class="mono truncate text-muted">{formatCoresSummary(comp)}</span>
							{#if coreUpdates > 0}
								<span class="kl-badge kl-badge-warn">Обновление</span>
							{/if}
						</div>
						<button
							type="button"
							class="kl-btn kl-btn-sm {coreUpdates > 0 ? 'kl-btn-primary' : ''}"
							onclick={() => openCoresModal(comp.id)}
						>
							{coreUpdates > 0 ? 'Обновить ядра' : 'Ядра…'}
						</button>
					{:else}
						<span class="text-faint">{comp.enabled ? 'Активен' : 'Отключён'}</span>
						{#if comp.enabled && comp.nav}
							<a href={comp.nav.href} class="kl-btn kl-btn-sm no-underline">Открыть →</a>
						{/if}
					{/if}
				</div>
			</article>
		{/each}
	</div>
</div>

<CoresModal
	bind:open={coresOpen}
	comp={coresComp}
	restartHintEngines={coresComp ? (restartHintByComp[coresComp.id] ?? []) : []}
	onMarkRestartHint={markCoreRestartHint}
	onClearRestartHint={clearCoreRestartHint}
/>
