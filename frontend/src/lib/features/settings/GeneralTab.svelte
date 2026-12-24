<script lang="ts">
	import { onDestroy, onMount } from 'svelte';
	import { api, type KeenDNSCloudData, type KeenDNSCloudMode } from '$lib/api';
	import { app } from '$lib/app.svelte';
	import InfoTip from '$lib/components/InfoTip.svelte';
	import StatusBadge from '$lib/components/ui/StatusBadge.svelte';
	import { theme, type ThemeMode } from '$lib/theme.svelte';
	import { ui } from '$lib/ui.svelte';
	import { getErrorMessage } from '$lib/utils/errors';

	/**
	 * Вкладка «Общие»: перезапуск службы, текущая сборка, облако KeenDNS через туннель
	 * и локальные настройки внешнего вида.
	 */
	let { onOpenUpdates }: { onOpenUpdates: () => void } = $props();

	let restartingSvc = $state(false);
	let reloadTimer: ReturnType<typeof setTimeout> | null = null;

	let kdnsData = $state<KeenDNSCloudData | null>(null);
	let kdnsMode = $state<KeenDNSCloudMode>('off');
	let kdnsTarget = $state('');
	let kdnsDirty = $state(false);
	let kdnsLoading = $state(false);
	let kdnsSaving = $state(false);
	let kdnsErr = $state('');

	const savedBranch = $derived(app.settings?.updateBranch || 'main');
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

	function parseThemeMode(raw: string): ThemeMode {
		return raw === 'dark' || raw === 'light' || raw === 'system' ? raw : 'system';
	}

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

	async function restartKeenloom() {
		restartingSvc = true;
		try {
			const res = await api.restartService();
			app.notify(res.message);
			reloadTimer = setTimeout(() => {
				reloadTimer = null;
				location.reload();
			}, 3500);
		} catch (err) {
			restartingSvc = false;
			app.notifyError(getErrorMessage(err, 'Не удалось перезапустить службу'));
		}
	}

	onMount(() => {
		void loadKeenDNSCloud();
	});

	onDestroy(() => {
		if (reloadTimer) {
			clearTimeout(reloadTimer);
			reloadTimer = null;
		}
	});
</script>

<div class="grid grid-cols-1 lg:grid-cols-2 gap-4 items-start">
	<!-- Left column -->
	<div class="flex flex-col gap-4">
		<section class="kl-card p-5 flex flex-col gap-3.5">
			<div class="flex items-start gap-3">
				<span class="kl-card-icon err">
					<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true">
						<path d="M18.36 6.64a9 9 0 1 1-12.73 0" />
						<line x1="12" y1="2" x2="12" y2="12" />
					</svg>
				</span>
				<div class="min-w-0">
					<h2 class="text-[16px] font-semibold m-0">Действия</h2>
					<p class="text-[13px] m-0 mt-0.5 text-muted">Управление фоновой службой keenloom на роутере.</p>
				</div>
			</div>

			<div class="flex items-center justify-between gap-4 pt-3.5 border-t border-border">
				<div class="min-w-0">
					<div class="text-[14px] font-medium">Перезапуск keenloom</div>
					<div class="text-[13px] text-muted">Без перезагрузки роутера</div>
				</div>
				<button type="button" class="kl-btn kl-btn-sm flex-none" disabled={restartingSvc} onclick={() => void restartKeenloom()}>
					{restartingSvc ? 'Перезапуск…' : 'Перезапустить'}
				</button>
			</div>
		</section>

		<section class="kl-card p-5 flex flex-col gap-3.5">
			<div class="flex items-start gap-3">
				<span class="kl-card-icon teal">
					<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true">
						<circle cx="12" cy="12" r="10" />
						<path d="M12 6v6l4 2" />
					</svg>
				</span>
				<div class="min-w-0">
					<h2 class="text-[16px] font-semibold m-0">Текущая сборка</h2>
					<p class="text-[13px] m-0 mt-0.5 text-muted">
						Активная версия и ветка обновлений на этом роутере.
					</p>
				</div>
			</div>

			<div class="flex items-center justify-between gap-4 flex-wrap pt-3.5 border-t border-border">
				<div class="flex items-center gap-6 text-[14px]">
					<div>
						<div class="text-[12px] text-faint">Версия</div>
						<div class="mono font-semibold mt-0.5">{app.systemInfo?.version ?? '—'}</div>
					</div>
					<div>
						<div class="text-[12px] text-faint">Ветка обновлений</div>
						<div class="mono font-semibold mt-0.5">{savedBranch}</div>
					</div>
				</div>
				<button type="button" class="kl-btn kl-btn-sm flex-none" onclick={onOpenUpdates}>
					Обновления →
				</button>
			</div>
		</section>
	</div>

	<!-- Right column -->
	<div class="flex flex-col gap-4">
		<section class="kl-card p-5 flex flex-col gap-3.5">
			<div class="flex items-start gap-3">
				<span class="kl-card-icon indigo">
					<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true">
						<circle cx="13.5" cy="6.5" r=".5" fill="currentColor" />
						<circle cx="17.5" cy="10.5" r=".5" fill="currentColor" />
						<circle cx="8.5" cy="7.5" r=".5" fill="currentColor" />
						<circle cx="6.5" cy="12.5" r=".5" fill="currentColor" />
						<path d="M12 2C6.5 2 2 6.5 2 12s4.5 10 10 10c.926 0 1.648-.746 1.648-1.688 0-.437-.18-.835-.437-1.125-.29-.289-.438-.652-.438-1.125a1.64 1.64 0 0 1 1.668-1.668h1.996c3.051 0 5.555-2.503 5.555-5.554C21.965 6.012 17.461 2 12 2z" />
					</svg>
				</span>
				<div class="min-w-0">
					<h2 class="text-[16px] font-semibold m-0">Внешний вид</h2>
					<p class="text-[13px] m-0 mt-0.5 text-muted">Применяется сразу и сохраняется локально в этом браузере.</p>
				</div>
			</div>

			<div class="flex items-center justify-between gap-4 pt-3.5 border-t border-border">
				<label for="selTheme" class="min-w-0 flex-1">
					<div class="text-[14px] font-medium">Цветовая схема</div>
					<div class="text-[13px] text-muted">
						Сейчас: {theme.effective === 'dark' ? 'тёмная' : 'светлая'}
					</div>
				</label>
				<select
					id="selTheme"
					name="theme"
					class="kl-select flex-none !w-auto min-w-[150px]"
					value={theme.mode}
					onchange={(e) => theme.set(parseThemeMode(e.currentTarget.value))}
				>
					<option value="dark">Тёмная</option>
					<option value="light">Светлая</option>
					<option value="system">Системная</option>
				</select>
			</div>

			<div class="flex items-center justify-between gap-4 pt-3.5 border-t border-border">
				<div class="min-w-0">
					<div class="text-[14px] font-medium">Показывать сводку</div>
					<div class="text-[13px] text-muted">Краткая статистика вверху вкладок «Клиенты» и «Серверы»</div>
				</div>
				<input
					type="checkbox"
					switch
					checked={ui.showSummary}
					onchange={(e) => ui.setShowSummary(e.currentTarget.checked)}
					aria-label="Показывать сводку"
				/>
			</div>

			<div class="flex items-center justify-between gap-4 pt-3.5 border-t border-border">
				<div class="min-w-0">
					<div class="text-[14px] font-medium">Скрывать внешние адреса</div>
					<div class="text-[13px] text-muted">Размывает внешние хосты и адреса серверов (показываются при наведении)</div>
				</div>
				<input
					type="checkbox"
					switch
					checked={ui.maskHosts}
					onchange={(e) => ui.setMaskHosts(e.currentTarget.checked)}
					aria-label="Скрывать внешние адреса"
				/>
			</div>
		</section>

		<form class="kl-card p-5 flex flex-col gap-3.5" onsubmit={saveKeenDNSCloud}>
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

			{#if kdnsErr || kdnsData?.status.error}
				<div class="text-[13px] text-err">{kdnsErr || kdnsData?.status.error}</div>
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
	</div>
</div>
