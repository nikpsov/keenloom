<script lang="ts">
	import { onMount } from 'svelte';
	import { api, type InstanceView } from '$lib/api';
	import { app } from '$lib/app.svelte';

	let instances = $state<InstanceView[]>([]);

	function formatUptime(sec: number): string {
		if (sec < 60) return `${sec}с`;
		const m = Math.floor(sec / 60);
		if (m < 60) return `${m}м`;
		const h = Math.floor(m / 60);
		if (h < 24) return `${h}ч ${m % 60}м`;
		const d = Math.floor(h / 24);
		return `${d}д ${h % 24}ч`;
	}

	async function loadOverview() {
		await app.refreshSystemInfo();
		try {
			instances = await api.listInstances();
		} catch {
			// ignore
		}
	}

	onMount(() => {
		void loadOverview();
	});

	const activeCount = $derived(instances.filter((i) => i.runtime?.state === 'up').length);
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

	<div class="kl-kpi-grid">
		<div class="kl-kpi-card">
			<div class="text-[11.5px] font-medium" style="color: var(--text-muted);">Роутер / ОС</div>
			<div class="text-lg font-bold mt-0.5 truncate">
				{app.systemInfo?.router?.model || app.systemInfo?.hostname || '—'}
			</div>
			<div class="text-[11.5px] mono" style="color: var(--text-faint);">
				{app.systemInfo?.router?.release || `${app.systemInfo?.goOS ?? ''} / ${app.systemInfo?.goArch ?? ''}`}
			</div>
		</div>

		<div class="kl-kpi-card">
			<div class="text-[11.5px] font-medium" style="color: var(--text-muted);">Туннели VK TURN</div>
			<div class="text-lg font-bold tabular mt-0.5 flex items-baseline gap-2">
				<span>{activeCount} <span class="text-xs font-medium" style="color: var(--text-muted);">/ {instances.length}</span></span>
				{#if instances.length > 0 && activeCount === instances.length}
					<span class="kl-badge kl-badge-ok">все онлайн</span>
				{/if}
			</div>
			<div class="text-[11.5px]" style="color: var(--text-faint);">
				RCI: {app.systemInfo?.ndmsReady ? app.systemInfo.router.transportMode.toUpperCase() : 'офлайн'} · слотов OpkgTun: {app.systemInfo?.opkgTunMax ?? 0}
			</div>
		</div>

		<div class="kl-kpi-card">
			<div class="text-[11.5px] font-medium" style="color: var(--text-muted);">Память системы</div>
			<div class="text-lg font-bold mono mt-0.5">
				{#if app.systemInfo && app.systemInfo.memTotalMB > 0}
					{app.systemInfo.memTotalMB - app.systemInfo.memFreeMB} / {app.systemInfo.memTotalMB} МБ
				{:else}
					{app.systemInfo?.appAllocMB ?? 0} МБ (dev)
				{/if}
			</div>
			<div class="text-[11.5px] mono" style="color: var(--text-faint);">
				keenloom: {app.systemInfo?.appAllocMB ?? 0} МБ · хуки: {app.systemInfo?.hooksInstalled ? 'OK' : 'нет'}
			</div>
		</div>

		<div class="kl-kpi-card">
			<div class="text-[11.5px] font-medium" style="color: var(--text-muted);">Время работы / Версия</div>
			<div class="text-lg font-bold mono mt-0.5">
				{app.systemInfo ? formatUptime(app.systemInfo.uptimeSec) : '—'}
			</div>
			<div class="text-[11.5px] mono" style="color: var(--text-faint);">
				v{app.systemInfo?.version ?? '—'} · :{app.systemInfo?.listenPort ?? 7780}
			</div>
		</div>
	</div>

	<div class="kl-card overflow-hidden">
		<div class="px-4 py-3.5 border-b flex items-center justify-between flex-wrap gap-2" style="border-color: var(--border);">
			<div>
				<h2 class="text-[14.5px] font-semibold m-0">Активные интерфейсы и туннели</h2>
				<p class="text-xs m-0 mt-0.5" style="color: var(--text-muted);">
					Клиентские интерфейсы OpkgTun доступны в «Приоритетах подключений» KeeneticOS.
				</p>
			</div>
			<div class="flex items-center gap-2">
				<button type="button" class="kl-btn kl-btn-sm" onclick={loadOverview}>Обновить</button>
				<a href="/clients" class="kl-btn kl-btn-primary kl-btn-sm no-underline">Открыть VK TURN</a>
			</div>
		</div>

		{#if instances.length > 0}
			<div class="kl-table-wrap">
				<table class="kl-table">
					<thead>
						<tr>
							<th>Имя</th>
							<th>Роль / Движок</th>
							<th>Интерфейс</th>
							<th>Статус</th>
							<th>PID / Адрес</th>
						</tr>
					</thead>
					<tbody>
						{#each instances as inst (inst.id)}
							<tr>
								<td><strong>{inst.name}</strong></td>
								<td>
									<span class="kl-badge {inst.engine === 'qwdtt' ? 'kl-badge-teal' : 'kl-badge-blue'}">
										{inst.engine.toUpperCase()}
									</span>
									<span class="kl-badge ml-1">{inst.role === 'server' ? 'Сервер' : 'Клиент'}</span>
								</td>
								<td class="mono">{inst.ndmsIface || inst.kernelIface || '—'}</td>
								<td>
									<span
										class="kl-badge"
										class:kl-badge-ok={inst.runtime?.state === 'up'}
										class:kl-badge-err={inst.runtime?.state === 'error'}
									>
										<span class="w-1.5 h-1.5 rounded-full bg-current"></span>
										{inst.runtime?.state || 'stopped'}
									</span>
								</td>
								<td class="mono text-xs" style="color: var(--text-muted);">
									{inst.runtime?.pid ? `pid ${inst.runtime.pid}` : '—'}{inst.runtime?.ip ? ` · ${inst.runtime.ip}` : ''}
								</td>
							</tr>
						{/each}
					</tbody>
				</table>
			</div>
		{:else}
			<div class="p-5 text-xs" style="color: var(--text-muted);">
				Туннелей пока нет. Перейдите в раздел <a href="/clients" style="color: var(--accent);">VK TURN</a>, чтобы подключить клиент или поднять сервер раздачи.
			</div>
		{/if}
	</div>
</div>
