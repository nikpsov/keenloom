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
	{#if app.systemInfo && !app.systemInfo.osSupported}
		<div class="kl-card p-4 border" style="background: var(--warn-soft); border-color: var(--warn);">
			<div class="font-semibold text-sm" style="color: var(--warn);">
				Обнаружена KeeneticOS {app.systemInfo.router.release} — требуется KeeneticOS 5.x
			</div>
			<div class="text-xs mt-1" style="color: var(--text-muted);">
				Текущая версия keenloom использует штатные интерфейсы OpkgTun (KeeneticOS 5.x). Поддержка OS 4.x запланирована вместе с sing-box.
			</div>
		</div>
	{/if}

	<div class="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-4 gap-3">
		<div class="kl-card p-4">
			<div class="text-xs font-medium" style="color: var(--text-muted);">Роутер / ОС</div>
			<div class="text-xl font-bold mono mt-1">
				{app.systemInfo?.router?.model || app.systemInfo?.hostname || '—'}
			</div>
			<div class="text-[11px] mono mt-1" style="color: var(--text-muted);">
				{app.systemInfo?.router?.release || `${app.systemInfo?.goOS ?? ''} / ${app.systemInfo?.goArch ?? ''}`}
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
				процесс keenloom: {app.systemInfo?.appAllocMB ?? 0} МБ
			</div>
		</div>

		<div class="kl-card p-4">
			<div class="text-xs font-medium" style="color: var(--text-muted);">RCI / OpkgTun</div>
			<div class="text-xl font-bold mono mt-1">
				{app.systemInfo?.ndmsReady ? app.systemInfo.router.transportMode.toUpperCase() : 'Офлайн'}
			</div>
			<div class="text-[11px] mono mt-1" style="color: var(--text-muted);">
				лимит слотов: {app.systemInfo?.opkgTunMax ?? 0} · хуки: {app.systemInfo?.hooksInstalled ? 'ok' : 'нет'}
			</div>
		</div>

		<div class="kl-card p-4">
			<div class="text-xs font-medium" style="color: var(--text-muted);">Аптайм / Версия</div>
			<div class="text-xl font-bold mono mt-1">
				{app.systemInfo ? formatUptime(app.systemInfo.uptimeSec) : '—'}
			</div>
			<div class="text-[11px] mono mt-1" style="color: var(--text-muted);">
				v{app.systemInfo?.version ?? '—'} · :{app.systemInfo?.listenPort ?? 2223}
			</div>
		</div>
	</div>

	<div class="kl-card p-5">
		<div class="flex items-center justify-between flex-wrap gap-2 mb-3">
			<h2 class="text-sm font-semibold m-0">Активные выходы (ExitRegistry)</h2>
			<button type="button" class="kl-btn !py-1 !px-2.5 !text-xs" onclick={() => app.refreshSystemInfo()}>
				Обновить
			</button>
		</div>
		{#if app.systemInfo?.exits && app.systemInfo.exits.length > 0}
			<div class="flex flex-col gap-2">
				{#each app.systemInfo.exits as ex}
					<div class="flex items-center justify-between p-2.5 rounded-md border text-xs" style="background: var(--surface-2); border-color: var(--border);">
						<div>
							<span class="font-semibold">{ex.name}</span>
							<span class="mono ml-2" style="color: var(--text-muted);">{ex.ndmsIface} · {ex.localAddr} · MTU {ex.mtu}</span>
						</div>
						<span class="kl-badge" style="background: var(--ok-soft); color: var(--ok);">{ex.state.toUpperCase()}</span>
					</div>
				{/each}
			</div>
		{:else}
			<div class="text-xs" style="color: var(--text-muted);">
				Активных выходов пока нет. После подключения клиентского туннеля он появится здесь и будет доступен для политик Keenetic (а позже — для sing-box).
			</div>
		{/if}
	</div>
</div>
