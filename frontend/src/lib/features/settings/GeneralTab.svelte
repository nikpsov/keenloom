<script lang="ts">
	import { onDestroy } from 'svelte';
	import { api } from '$lib/api';
	import { app } from '$lib/app.svelte';
	import { theme, type ThemeMode } from '$lib/theme.svelte';
	import { ui } from '$lib/ui.svelte';
	import { getErrorMessage } from '$lib/utils/errors';

	/**
	 * Вкладка «Общие»: перезапуск службы, текущая сборка и локальные настройки внешнего вида.
	 */
	let { onOpenUpdates }: { onOpenUpdates: () => void } = $props();

	let restartingSvc = $state(false);
	let reloadTimer: ReturnType<typeof setTimeout> | null = null;

	const savedBranch = $derived(app.settings?.updateBranch || 'main');

	function parseThemeMode(raw: string): ThemeMode {
		return raw === 'dark' || raw === 'light' || raw === 'system' ? raw : 'system';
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
</div>
