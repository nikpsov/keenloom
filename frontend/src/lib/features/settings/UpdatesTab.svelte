<script lang="ts">
	import { onDestroy, onMount } from 'svelte';
	import { api, type BranchInfo, type UpdateInfo } from '$lib/api';
	import { app } from '$lib/app.svelte';
	import { getErrorMessage } from '$lib/utils/errors';
	import { formatSizeMB } from '$lib/utils/format';
	import ChangelogModal from './ChangelogModal.svelte';

	/**
	 * Вкладка «Обновления»: выбор ветки GitHub/OPKG, проверка, установка с отслеживанием перезапуска
	 * и просмотр списка изменений (`CHANGELOG.md`).
	 */
	let {
		onOpenBackups,
		onOpenNetwork
	}: {
		onOpenBackups?: () => void;
		onOpenNetwork?: () => void;
	} = $props();

	let selectedBranch = $state(app.settings?.updateBranch || 'main');
	let branches = $state<BranchInfo[]>([]);
	let loadingBranches = $state(false);
	let branchesErr = $state('');
	let branchesRequest = 0;

	let checkingUpd = $state(false);
	let applyingUpd = $state(false);
	let downloadRoute = $state('');
	let updStage = $state('');
	let updInfo = $state<UpdateInfo | null>(null);
	let updErr = $state('');

	let changelogOpen = $state(false);
	let destroyed = false;
	let reloadTimer: ReturnType<typeof setTimeout> | null = null;

	const effectiveBranch = $derived(selectedBranch || 'main');
	const selectedBranchMeta = $derived(branches.find((b) => b.name === effectiveBranch) ?? null);
	const updateConnectionSummary = $derived.by(() => {
		const conn = app.settings?.updateConnection ?? '';
		const mode =
			app.settings?.updateMode ||
			(conn ? (app.settings?.updateFallbackOnly ? 'auto' : 'always') : 'off');
		if (mode === 'off' || !conn) return 'напрямую';
		const label = conn.startsWith('proxy:') ? 'прокси' : conn.slice(conn.indexOf(':') + 1);
		return mode === 'auto' ? `напрямую, при сбое — ${label}` : label;
	});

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
		}
	}

	async function applyUpdate(force = false) {
		downloadRoute = '';
		const prevVer = updInfo?.currentVersion ?? app.systemInfo?.version ?? '';
		const branchToInstall = effectiveBranch;
		applyingUpd = true;
		updErr = '';
		updStage = `Скачивание .ipk из ветки ${branchToInstall} и проверка SHA-256…`;
		try {
			const res = await api.applySelfUpdate({
				branch: branchToInstall,
				force,
				saveBranch: true
			});
			if (destroyed) return;
			if (!res.updated) {
				updStage = '';
				applyingUpd = false;
				app.notify(res.message);
				return;
			}
			downloadRoute = res.route ? { direct: 'напрямую', tunnel: 'через туннель', proxy: 'через прокси' }[res.route] : '';
			updStage = 'Пакет проверен. Ожидаем запуска установки…';
			const deadline = Date.now() + 120_000;
			while (Date.now() < deadline) {
				await new Promise((resolve) => setTimeout(resolve, 1500));
				if (destroyed) return;
				let info: {
					version?: string;
					commit?: string;
					started?: string;
					install?: { id: string; state: string; exitCode: number };
				};
				try {
					const r = await fetch('/api/system/info?update=1', {
						credentials: 'same-origin', cache: 'no-store', signal: AbortSignal.timeout(5000)
					});
					if (destroyed) return;
					if (r.status === 401) {
						location.reload();
						return;
					}
					if (!r.ok) continue;
					info = await r.json();
				} catch {
					updStage = 'Ждём восстановления связи с панелью…';
					continue;
				}
				if (destroyed) return;
				const status = info.install;
				const target = res.version && info.version === res.version && (!res.commit || info.commit === res.commit);
				if (status?.id && status.id === res.attempt) {
					if (status.state === 'log-error') throw new Error('Не удалось создать журнал установки. Проверьте свободную память роутера.');
					if (status.state === 'failed') {
						const reason = status.exitCode < 0 ? 'Не удалось запустить или завершить opkg.' : 'Установщик opkg вернул код ' + status.exitCode + '.';
						throw new Error(reason + ' Скачайте диагностику в разделе «Система» и проверьте upgrade.log.');
					}
					if (status.state !== 'installed') {
						updStage = 'Установка пакета через opkg…';
						continue;
					}
					updStage = 'Пакет установлен. Ждём запуска новой версии…';
					if (!info.started || info.started === res.started) continue;
					if (!target) throw new Error('После установки запущена другая сборка. Проверьте версию и журнал upgrade.log.');
				} else if (info.started || !target || info.version === prevVer) {
					// Предыдущие версии при откате возвращают только обычную информацию о системе.
					continue;
				}
				updStage = 'Запущена версия ' + info.version + '. Обновляем страницу…';
				reloadTimer = setTimeout(() => location.reload(), 600);
				return;
			}
			throw new Error('Не удалось подтвердить установку. Обновите страницу и проверьте версию перед повторной попыткой.');
		} catch (err) {
			if (destroyed) return;
			updStage = '';
			applyingUpd = false;
			updErr = getErrorMessage(err, 'Ошибка обновления');
			app.notifyError(updErr);
		}
	}

	onMount(() => {
		void loadBranches();
	});

	onDestroy(() => {
		destroyed = true;
		if (reloadTimer) {
			clearTimeout(reloadTimer);
			reloadTimer = null;
		}
	});
</script>

<div class="max-w-[720px]">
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
				disabled={checkingUpd || applyingUpd}
				bind:value={selectedBranch}
				onchange={() => {
					updInfo = null;
					downloadRoute = '';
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

		{#if updStage}
			<div class="text-muted text-sm" role="status">{updStage}</div>
		{/if}
		{#if downloadRoute}
			<div class="text-muted text-sm">Пакет скачан {downloadRoute}</div>
		{/if}

		<div class="pt-3.5 border-t border-border flex flex-col gap-2 text-[12px] text-muted">
			<div class="flex items-center justify-between gap-3">
				<span class="min-w-0">
					Подключение для обновлений: <span class="mono">{updateConnectionSummary}</span>
				</span>
				{#if onOpenNetwork}
					<button
						type="button"
						class="underline text-accent bg-transparent border-0 p-0 cursor-pointer text-[12px] flex-none"
						onclick={onOpenNetwork}
					>
						Сеть
					</button>
				{/if}
			</div>
			<div class="flex items-center justify-between gap-3">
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
		</div>

		<div class="pt-3.5 border-t border-border flex flex-wrap flex-col items-end gap-2 @[480px]:flex-row @[480px]:items-center @[480px]:justify-between">
			<button type="button" class="kl-btn kl-btn-sm" onclick={() => (changelogOpen = true)}>
				Список изменений
			</button>
			<div class="flex flex-wrap items-center justify-end gap-2">
				<button type="button" class="kl-btn kl-btn-sm" disabled={checkingUpd || applyingUpd} onclick={() => void checkUpdate()}>
					{checkingUpd ? 'Проверка…' : 'Проверить обновления'}
				</button>
				{#if updInfo}
					<button
						type="button"
						class="kl-btn kl-btn-sm kl-btn-primary"
						disabled={checkingUpd || applyingUpd}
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
</div>

<ChangelogModal
	bind:open={changelogOpen}
	branch={effectiveBranch}
	{updInfo}
	{applyingUpd}
	onApplyUpdate={() => void applyUpdate(false)}
/>
