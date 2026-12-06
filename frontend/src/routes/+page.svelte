<script lang="ts">
	import { app } from '$lib/app.svelte';

	function formatUptime(sec: number): string {
		if (sec < 60) return `${sec}с`;
		const m = Math.floor(sec / 60);
		if (m < 60) return `${m}м`;
		const h = Math.floor(m / 60);
		return `${h}ч ${m % 60}м`;
	}
</script>

<div class="flex flex-col gap-4">
	<div class="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-4 gap-3">
		<div class="kl-card p-4">
			<div class="text-xs font-medium" style="color: var(--text-muted);">Версия keenloom</div>
			<div class="text-xl font-bold mono mt-1">{app.systemInfo?.version ?? '—'}</div>
			<div class="text-[11px] mono mt-1" style="color: var(--text-muted);">
				{app.systemInfo?.goOS ?? ''} / {app.systemInfo?.goArch ?? ''}
			</div>
		</div>

		<div class="kl-card p-4">
			<div class="text-xs font-medium" style="color: var(--text-muted);">Память системы</div>
			<div class="text-xl font-bold mono mt-1">
				{#if app.systemInfo && app.systemInfo.memTotalMB > 0}
					{app.systemInfo.memTotalMB - app.systemInfo.memFreeMB} / {app.systemInfo.memTotalMB} МБ
				{:else}
					{app.systemInfo?.appAllocMB ?? 0} МБ (dev)
				{/if}
			</div>
			<div class="text-[11px] mono mt-1" style="color: var(--text-muted);">
				процесс: {app.systemInfo?.appAllocMB ?? 0} МБ
			</div>
		</div>

		<div class="kl-card p-4">
			<div class="text-xs font-medium" style="color: var(--text-muted);">Аптайм демона</div>
			<div class="text-xl font-bold mono mt-1">
				{app.systemInfo ? formatUptime(app.systemInfo.uptimeSec) : '—'}
			</div>
			<div class="text-[11px] mono mt-1" style="color: var(--text-muted);">
				порт :{app.systemInfo?.listenPort ?? 2223}
			</div>
		</div>

		<div class="kl-card p-4">
			<div class="text-xs font-medium" style="color: var(--text-muted);">Интеграция NDMS</div>
			<div class="text-xl font-bold mt-1">
				{app.systemInfo?.ndmsReady ? 'Готово' : 'Этап 1'}
			</div>
			<div class="text-[11px] mt-1" style="color: var(--text-muted);">
				{app.systemInfo?.ndmsNote ?? 'Загрузка…'}
			</div>
		</div>
	</div>

	<div class="kl-card p-5 flex items-center justify-between flex-wrap gap-3">
		<div>
			<div class="font-semibold text-sm">Базовый каркас Этапа 0 активен</div>
			<div class="text-xs mt-0.5" style="color: var(--text-muted);">
				Авторизация Keenetic (/auth x-ndw2 + x-ndw4), SSE и хранилище настроек работают. Подключение NDMS RCI и OpkgTun — на следующем этапе.
			</div>
		</div>
		<button type="button" class="kl-btn" onclick={() => app.refreshSystemInfo()}>
			Обновить телеметрию
		</button>
	</div>
</div>
