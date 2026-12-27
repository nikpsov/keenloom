<script lang="ts">
	import { onDestroy, onMount } from 'svelte';
	import { api, type SystemResources } from '$lib/api';
	import { app } from '$lib/app.svelte';
	import { copyText } from '$lib/clipboard';
	import ResourceRecording from './ResourceRecording.svelte';
	import LiveLogModal from '$lib/components/ui/LiveLogModal.svelte';
	import { createPoller } from '$lib/utils/async';
	import { formatUptime } from '$lib/utils/format';

	/**
	 * Вкладка «Система»: диагностика окружения, копирование сводки для GitHub Issue,
	 * on-demand мониторинг CPU/RAM стека keenloom и модалка лога службы.
	 */
	let resources = $state<SystemResources | null>(null);
	let resourcesLoading = $state(false);
	let measuring = false;
	let resourcesAuto = $state(false);
	let svcLogOpen = $state(false);

	const componentsSummary = $derived.by(() => {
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
	});

	function pctWidth(v: number): string {
		const clamped = Math.max(0, Math.min(100, Number.isFinite(v) ? v : 0));
		return `${clamped.toFixed(1)}%`;
	}

	function routerMemPct(res: SystemResources | null): number {
		if (!res || res.memTotalMb <= 0) return 0;
		return Math.min(100, (res.memUsedMb / res.memTotalMb) * 100);
	}

	function roleBadge(role: string): string {
		switch (role) {
			case 'daemon':
				return 'ядро';
			case 'server':
				return 'сервер';
			case 'client':
				return 'клиент';
			default:
				return 'процесс';
		}
	}

	async function loadResources(silent = false) {
		if (measuring) return;
		measuring = true;
		if (!silent) resourcesLoading = true;
		try {
			resources = await api.systemResources();
		} catch {
			// сохраняем последний снимок при временной ошибке
		} finally {
			measuring = false;
			resourcesLoading = false;
		}
	}

	const resourcesPoller = createPoller(() => loadResources(true), 3000);

	function syncPolling() {
		if (resourcesAuto) {
			resourcesPoller.start();
		} else {
			resourcesPoller.stop();
		}
	}

	async function copySystemInfoForIssue() {
		const si = app.systemInfo;
		const res = resources;
		const ramLine = res
			? `- **Память (RAM):** свободно ${Math.round(res.memFreeMb)} / ${Math.round(res.memTotalMb)} МБ (весь keenloom: ${res.keenloomRssMb.toFixed(1)} МБ / ${res.keenloomRssPct.toFixed(1)}%, процессов: ${res.processes.length})`
			: `- **Память (RAM):** свободно ${si?.memFreeMB ?? 0} / ${si?.memTotalMB ?? 0} МБ (keenloom: ${si?.appAllocMB ?? 0} МБ)`;
		const lines = [
			`- **Модель роутера:** ${si?.router?.model || si?.hostname || '—'}`,
			`- **KeeneticOS:** ${si?.router?.release || '—'}`,
			`- **Ядро Linux:** ${si?.kernelRelease || '—'}`,
			`- **Архитектура:** ${si?.entwareArch || si?.router?.arch || si?.goArch || '—'} (${si?.goOS ?? '—'}/${si?.goArch ?? '—'})`,
			`- **keenloom:** ${si?.version ?? '—'} · \`${si?.commit ?? '—'}\` (ветка: \`${si?.updateBranch || 'main'}\`)`,
			...(res
				? [
						`- **CPU:** роутер ${res.routerCpuPct.toFixed(1)}% · весь keenloom ${res.keenloomCpuPct.toFixed(1)}% (${res.cpuCores} ядер${res.loadAvg?.length ? `, LA ${res.loadAvg.map((x) => x.toFixed(2)).join(' / ')}` : ''})`
					]
				: []),
			ramLine,
			`- **Компоненты и ядра:** ${componentsSummary}`,
			`- **NDMS / Хуки:** ${si?.ndmsReady ? `${si.router.transportMode.toUpperCase()} OK` : 'Офлайн'} · хуки ${si?.hooksInstalled ? 'установлены' : 'не установлены'}`
		];
		const ok = await copyText(lines.join('\n'));
		app.notify(ok ? 'Диагностика скопирована — вставьте в GitHub Issue' : 'Не удалось скопировать');
	}

	onMount(() => {
		void loadResources(false);
	});

	onDestroy(() => {
		resourcesPoller.stop();
	});
</script>

<div class="flex flex-col gap-4">
	<div class="kl-card overflow-hidden">
		<div class="px-4 py-3.5 border-b border-border flex items-center justify-between flex-wrap gap-2">
			<div>
				<h2 class="text-[16px] font-semibold m-0">Диагностика окружения KeeneticOS / Entware</h2>
				<p class="text-[13px] m-0 mt-0.5 text-muted">Диагностика включает параметры роутера, состояние сети и журналы. Перед публикацией проверьте файл на личные данные.</p>
			</div>
			<div class="flex items-center gap-1.5 flex-wrap">
				<button type="button" class="kl-btn kl-btn-primary kl-btn-sm" onclick={() => void copySystemInfoForIssue()}>
					Копировать для Issue
				</button>
				<a href="/api/system/diagnostics/logs" download class="kl-btn kl-btn-sm no-underline">
					Скачать диагностику
				</a>
				<button type="button" class="kl-btn kl-btn-sm" onclick={() => (svcLogOpen = true)}>
					Лог службы
				</button>
				<button type="button" class="kl-btn kl-btn-sm" onclick={() => void app.refreshSystemInfo()}>
					Обновить
				</button>
			</div>
		</div>

		<div class="kl-table-wrap">
			<table class="kl-table">
				<tbody>
					<tr>
						<td class="text-muted w-[38%]">Модель роутера</td>
						<td><strong>{app.systemInfo?.router?.model || app.systemInfo?.hostname || '—'}</strong></td>
					</tr>
					<tr>
						<td class="text-muted">Версия KeeneticOS</td>
						<td class="mono">{app.systemInfo?.router?.release || '—'}</td>
					</tr>
					<tr>
						<td class="text-muted">Ядро Linux</td>
						<td class="mono">{app.systemInfo?.kernelRelease || '—'}</td>
					</tr>
					<tr>
						<td class="text-muted">Архитектура Entware / Go</td>
						<td class="mono">
							{app.systemInfo?.entwareArch || app.systemInfo?.router?.arch || '—'} ({app.systemInfo?.goOS ?? '—'}/{app.systemInfo?.goArch ?? '—'})
						</td>
					</tr>
					<tr>
						<td class="text-muted">Версия / Коммит keenloom</td>
						<td class="mono">
							{app.systemInfo?.version ?? '—'} · {app.systemInfo?.commit ?? '—'} · ветка {app.systemInfo?.updateBranch || 'main'} ({app.systemInfo?.buildDate ?? '—'})
						</td>
					</tr>
					<tr>
						<td class="text-muted">Память (RAM)</td>
						<td class="mono">
							{#if app.systemInfo?.memTotalMB}
								свободно {app.systemInfo.memFreeMB} / {app.systemInfo.memTotalMB} МБ · keenloom {app.systemInfo.appAllocMB} МБ
							{:else}
								keenloom {app.systemInfo?.appAllocMB ?? 0} МБ
							{/if}
						</td>
					</tr>
					<tr>
						<td class="text-muted">Компоненты и ядра</td>
						<td class="mono">{componentsSummary}</td>
					</tr>
					<tr>
						<td class="text-muted">Связь с роутером</td>
						<td>
							<span class="kl-badge {app.systemInfo?.ndmsReady ? 'kl-badge-ok' : 'kl-badge-warn'}">
								{app.systemInfo?.ndmsReady ? `${app.systemInfo.router.transportMode.toUpperCase()} · OK` : 'Офлайн'}
							</span>
						</td>
					</tr>
					<tr>
						<td class="text-muted">Правила межсетевого экрана</td>
						<td>
							<span class="kl-badge {app.systemInfo?.hooksInstalled ? 'kl-badge-ok' : 'kl-badge-warn'}">
								{app.systemInfo?.hooksInstalled ? 'Установлены' : 'Не установлены'}
							</span>
						</td>
					</tr>
					<tr>
						<td class="text-muted">Время работы службы</td>
						<td class="mono">{app.systemInfo ? formatUptime(app.systemInfo.uptimeSec) : '—'}</td>
					</tr>
				</tbody>
			</table>
		</div>
	</div>

	<!-- Потребление CPU и RAM всего стека keenloom -->
	<div class="kl-card overflow-hidden">
		<div class="px-4 py-3.5 border-b border-border flex items-center justify-between flex-wrap gap-2">
			<div>
				<h2 class="text-[16px] font-semibold m-0">Потребление ресурсов keenloom</h2>
				<p class="text-[13px] m-0 mt-0.5 text-muted">
					Суммарная нагрузка CPU и RAM (VmRSS) панели управления и всех запущенных модулей, серверов и клиентов.
				</p>
			</div>
			<div class="flex items-center gap-2 flex-wrap">
				<label class="text-[12px] flex items-center gap-1.5 cursor-pointer select-none text-muted">
					<input type="checkbox" bind:checked={resourcesAuto} onchange={syncPolling} />
					Авто (3 с)
				</label>
				<button type="button" class="kl-btn kl-btn-sm" disabled={resourcesLoading} onclick={() => void loadResources(false)}>
					{resourcesLoading ? 'Замер…' : 'Обновить'}
				</button>
			</div>
		</div>

		<div class="p-4 flex flex-col gap-4">
			<div class="grid grid-cols-1 md:grid-cols-2 gap-3.5">
				<!-- CPU Card -->
				<div class="p-3.5 rounded-lg border border-border bg-surface-2 flex flex-col gap-2">
					<div class="flex items-baseline justify-between gap-2 flex-wrap">
						<span class="text-[13px] font-semibold">Процессор (CPU)</span>
						<span class="mono text-[13px] tabular">
							<strong class="text-accent">keenloom {resources ? resources.keenloomCpuPct.toFixed(1) : '—'}%</strong>
							<span class="text-muted"> / роутер {resources ? resources.routerCpuPct.toFixed(1) : '—'}%</span>
						</span>
					</div>
					<div class="relative w-full h-2.5 rounded-full overflow-hidden bg-input border border-border">
						<div
							class="absolute inset-y-0 left-0 transition-all duration-300 opacity-35"
							style="width: {pctWidth(resources?.routerCpuPct ?? 0)}; background: var(--text-faint);"
						></div>
						<div
							class="absolute inset-y-0 left-0 transition-all duration-300 bg-accent"
							style="width: {pctWidth(resources?.keenloomCpuPct ?? 0)};"
						></div>
					</div>
					<div class="flex items-center justify-between text-[12px] mono flex-wrap gap-1 text-muted">
						<span>Ядер: {resources?.cpuCores ?? '—'}</span>
						{#if resources?.loadAvg && resources.loadAvg.length >= 3}
							<span>Load Avg: {resources.loadAvg.map((x) => x.toFixed(2)).join(' · ')}</span>
						{/if}
					</div>
				</div>

				<!-- RAM Card -->
				<div class="p-3.5 rounded-lg border border-border bg-surface-2 flex flex-col gap-2">
					<div class="flex items-baseline justify-between gap-2 flex-wrap">
						<span class="text-[13px] font-semibold">Память (RAM · VmRSS)</span>
						<span class="mono text-[13px] tabular">
							<strong class="text-ok">keenloom {resources ? resources.keenloomRssMb.toFixed(1) : '—'} МБ</strong>
							{#if resources && resources.memTotalMb > 0}
								<span class="text-muted"> ({resources.keenloomRssPct.toFixed(1)}%)</span>
							{/if}
						</span>
					</div>
					<div class="relative w-full h-2.5 rounded-full overflow-hidden bg-input border border-border">
						<div
							class="absolute inset-y-0 left-0 transition-all duration-300 opacity-35"
							style="width: {pctWidth(routerMemPct(resources))}; background: var(--text-faint);"
						></div>
						<div
							class="absolute inset-y-0 left-0 transition-all duration-300 bg-ok"
							style="width: {pctWidth(resources?.keenloomRssPct ?? 0)};"
						></div>
					</div>
					<div class="flex items-center justify-between text-[12px] mono flex-wrap gap-1 text-muted">
						{#if resources && resources.memTotalMb > 0}
							<span>Занято: {Math.round(resources.memUsedMb)} / {Math.round(resources.memTotalMb)} МБ</span>
							<span>Свободно: {Math.round(resources.memFreeMb)} МБ</span>
						{:else}
							<span>Системная память: н/д</span>
						{/if}
					</div>
				</div>
			</div>

			{#if resources && resources.processes.length > 0}
				<div class="kl-table-wrap rounded-md border border-border">
					<table class="kl-table">
						<thead>
							<tr>
								<th>Процесс</th>
								<th>Модуль</th>
								<th class="text-right">PID</th>
								<th class="text-right">CPU</th>
								<th class="text-right">RAM (RSS)</th>
							</tr>
						</thead>
						<tbody>
							{#each resources.processes as proc (proc.pid)}
								<tr>
									<td>
										<div class="flex items-center gap-2 flex-wrap">
											<span class="font-medium">{proc.name}</span>
											<span class="kl-badge">{roleBadge(proc.role)}</span>
										</div>
									</td>
									<td class="mono text-[12px] text-muted">{proc.component}</td>
									<td class="mono text-right tabular text-muted">{proc.pid}</td>
									<td class="mono text-right tabular">{proc.cpuPct.toFixed(1)}%</td>
									<td class="mono text-right tabular">{proc.rssMb.toFixed(1)} МБ</td>
								</tr>
							{/each}
							<tr class="bg-surface-2">
								<td colspan="3" class="font-semibold">Всего keenloom ({resources.processes.length})</td>
								<td class="mono text-right tabular font-semibold text-accent">
									{resources.keenloomCpuPct.toFixed(1)}%
								</td>
								<td class="mono text-right tabular font-semibold text-ok">
									{resources.keenloomRssMb.toFixed(1)} МБ
								</td>
							</tr>
						</tbody>
					</table>
				</div>
			{/if}

			{#if app.isComponentActive('hub')}
				<p class="text-[12px] m-0 text-muted">
					Модуль «Хаб» использует нативный WireGuard ядра KeeneticOS и не запускает отдельных процессов — его служебные запросы уже учтены в основном процессе keenloom.
				</p>
			{/if}
		</div>
	</div>
	<ResourceRecording />
</div>

<LiveLogModal
	bind:open={svcLogOpen}
	title="Лог службы keenloom"
	statusText="tmpfs · ≤ 512 КБ"
	fetchLogs={async () => (await api.systemLogs(300)).lines ?? []}
	emptyText="Лог службы пока пуст."
/>
