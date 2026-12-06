<script lang="ts">
	import { api, APIError, type UpdateInfo } from '$lib/api';
	import { app } from '$lib/app.svelte';
	import { theme, type ThemeMode } from '$lib/theme.svelte';

	let listenPort = $state(app.settings?.listenPort ?? 7780);
	let feedUrl = $state(app.settings?.feedUrl ?? '');
	let coresManifestUrl = $state(app.settings?.coresManifestUrl ?? '');
	let saving = $state(false);
	let errorMsg = $state('');
	let restartNote = $state(false);
	let checkingUpd = $state(false);
	let applyingUpd = $state(false);
	let updProgress = $state(0);
	let updStage = $state('');
	let updInfo = $state<UpdateInfo | null>(null);

	$effect(() => {
		if (app.settings) {
			listenPort = app.settings.listenPort;
			feedUrl = app.settings.feedUrl;
			coresManifestUrl = app.settings.coresManifestUrl;
		}
	});

	const themeOptions: { value: ThemeMode; label: string }[] = [
		{ value: 'system', label: 'Система' },
		{ value: 'light', label: 'Светлая' },
		{ value: 'dark', label: 'Тёмная' }
	];

	async function save(e: SubmitEvent) {
		e.preventDefault();
		saving = true;
		errorMsg = '';
		restartNote = false;
		try {
			const res = await api.patchSettings({
				listenPort: Number(listenPort),
				feedUrl,
				coresManifestUrl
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
		try {
			updInfo = await api.checkSelfUpdate();
			app.notify(updInfo.updateAvailable ? `Доступна версия ${updInfo.latestVersion}` : 'Установлена актуальная версия');
		} catch (err) {
			app.notify(err instanceof APIError ? err.message : 'Ошибка проверки обновлений');
		} finally {
			checkingUpd = false;
		}
	}

	async function applyUpdate() {
		const targetVer = updInfo?.latestVersion ?? '';
		const prevVer = updInfo?.currentVersion ?? app.systemInfo?.version ?? '';
		applyingUpd = true;
		updProgress = 15;
		updStage = 'Скачивание .ipk и проверка SHA-256…';
		try {
			const res = await api.applySelfUpdate();
			if (!res.updated) {
				updProgress = 0;
				updStage = '';
				applyingUpd = false;
				app.notify(res.message);
				return;
			}
			updProgress = 45;
			updStage = 'Установка через opkg и перезапуск keenloom…';

			// Ждём перезапуск демона и появление новой версии (до 60 сек).
			let sawOffline = false;
			for (let i = 0; i < 40; i++) {
				await new Promise((r) => setTimeout(r, 1500));
				updProgress = Math.min(92, 45 + Math.round((i / 40) * 45));
				try {
					const r = await fetch('/api/system/info', { credentials: 'same-origin', cache: 'no-store' });
					if (r.ok) {
						const info = (await r.json()) as { version?: string };
						const ver = info.version ?? '';
						if ((targetVer && ver === targetVer) || (sawOffline && ver && ver !== prevVer) || (sawOffline && i >= 4)) {
							updProgress = 100;
							updStage = `Обновлено до ${ver || targetVer}! Перезагрузка интерфейса…`;
							setTimeout(() => location.reload(), 600);
							return;
						}
					} else if (r.status === 401 && sawOffline) {
						// Панель поднялась и сбросила in-memory сессию — перезагружаем на экран входа.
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
			app.notify(err instanceof APIError ? err.message : 'Ошибка обновления');
		}
	}
</script>

<div class="grid grid-cols-1 lg:grid-cols-2 gap-4">
	<form onsubmit={save} class="kl-card p-5 flex flex-col gap-4">
		<h2 class="text-[15px] font-semibold m-0">Интерфейс и сеть</h2>

		<div class="flex flex-col gap-1.5">
			<span class="text-xs font-semibold">Цветовая схема</span>
			<div
				class="inline-flex w-fit p-0.5 rounded-md border gap-0.5"
				style="background: var(--surface-2); border-color: var(--border);"
				role="group"
				aria-label="Выбор цветовой схемы"
			>
				{#each themeOptions as opt}
					{@const active = theme.mode === opt.value}
					<button
						type="button"
						aria-pressed={active}
						onclick={() => theme.set(opt.value)}
						class="px-3 py-1 rounded text-xs font-medium border-0 cursor-pointer"
						style="
							background: {active ? 'var(--surface)' : 'transparent'};
							color: {active ? 'var(--text)' : 'var(--text-muted)'};
						"
					>
						{opt.label}
					</button>
				{/each}
			</div>
			<span class="text-[11.5px]" style="color: var(--text-muted);">
				{#if theme.mode === 'system'}
					Система (сейчас: {theme.systemDark ? 'тёмная' : 'светлая'})
				{:else}
					Закреплена вручную: {theme.mode === 'dark' ? 'тёмная' : 'светлая'}
				{/if}
			</span>
		</div>

		<div class="flex flex-col gap-1">
			<label for="listenPort" class="text-xs font-semibold">Порт Web UI (0.0.0.0)</label>
			<input id="listenPort" class="kl-input mono" type="number" min="1024" max="65535" bind:value={listenPort} required />
			<span class="text-[11.5px]" style="color: var(--text-muted);">По умолчанию 7780</span>
		</div>

		<div class="flex flex-col gap-1">
			<label for="feedUrl" class="text-xs font-semibold">URL opkg-репозитория keenloom</label>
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

		{#if restartNote}
			<div class="text-xs px-3 py-2 rounded-md" style="background: var(--warn-soft); color: var(--warn);">
				Порт изменён — для применения выполните перезапуск сервиса S99keenloom.
			</div>
		{/if}

		<div>
			<button type="submit" class="kl-btn kl-btn-primary" disabled={saving}>
				{saving ? 'Сохранение…' : 'Сохранить настройки'}
			</button>
		</div>
	</form>

	<div class="kl-card p-5 flex flex-col gap-3 h-fit">
		<h2 class="text-[15px] font-semibold m-0">Доступ и сессия</h2>
		<div class="p-3 rounded-md border text-xs" style="background: var(--surface-2); border-color: var(--border);">
			<div class="font-semibold">Авторизация: учётная запись Keenetic</div>
			<div class="mono mt-1" style="color: var(--text-muted);">
				Протокол: /auth (x-ndw2 / x-ndw4-interactive) · Сессия: 24ч HttpOnly
			</div>
		</div>
		{#if !app.auth.devMode}
			<div>
				<button type="button" class="kl-btn" onclick={() => app.logout()}>Выйти из сессии</button>
			</div>
		{/if}

		<div class="pt-3 mt-1 border-t flex flex-col gap-2" style="border-color: var(--border);">
			<div class="font-semibold text-sm">Обновление пакета keenloom (.ipk)</div>
			<div class="text-xs" style="color: var(--text-muted);">
				Проверяет <span class="mono">Packages.gz</span>, сверяет SHA-256 и обновляет пакет через opkg без обрыва активных туннелей.
			</div>
			{#if updInfo}
				<div class="mono text-xs p-2.5 rounded border" style="background: var(--surface-2); border-color: var(--border);">
					Текущая: {updInfo.currentVersion} · В фиде: {updInfo.latestVersion} ({updInfo.arch})
				</div>
			{/if}
			{#if applyingUpd || updStage}
				<div class="flex flex-col gap-1.5">
					<div class="w-full h-2 rounded-full overflow-hidden" style="background: var(--surface-2);">
						<div
							class="h-full transition-all duration-300"
							style="width: {updProgress}%; background: var(--accent);"
						></div>
					</div>
					<div class="text-xs flex items-center justify-between" style="color: var(--text-muted);">
						<span>{updStage}</span>
						<span class="mono">{updProgress}%</span>
					</div>
				</div>
			{/if}
			<div class="flex items-center gap-2 flex-wrap">
				<button type="button" class="kl-btn" disabled={checkingUpd} onclick={checkUpdate}>
					{checkingUpd ? 'Проверка…' : 'Проверить обновления'}
				</button>
				{#if updInfo?.updateAvailable}
					<button type="button" class="kl-btn kl-btn-primary" disabled={applyingUpd} onclick={applyUpdate}>
						{applyingUpd ? 'Установка…' : `Обновить до ${updInfo.latestVersion}`}
					</button>
				{/if}
			</div>
		</div>
	</div>
</div>
