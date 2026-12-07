<script lang="ts">
	import { onMount } from 'svelte';
	import { api, APIError, type CoreStatus } from '$lib/api';
	import { app } from '$lib/app.svelte';

	let cores = $state<CoreStatus[]>([]);
	let loading = $state(true);
	let refreshing = $state(false);
	let busyEngine = $state<string | null>(null);

	async function load() {
		loading = true;
		try {
			cores = await api.listCores();
			void app.refreshCounts();
		} catch (e) {
			app.notify(e instanceof APIError ? e.message : 'Ошибка загрузки статуса ядер');
		} finally {
			loading = false;
		}
	}

	onMount(() => {
		void load();
	});

	async function refresh() {
		refreshing = true;
		try {
			cores = await api.refreshCores();
			void app.refreshCounts();
			app.notify('Манифест ядер обновлён');
		} catch (e) {
			app.notify(e instanceof APIError ? e.message : 'Не удалось загрузить cores-manifest.json');
		} finally {
			refreshing = false;
		}
	}

	async function install(eng: string) {
		busyEngine = eng;
		try {
			await api.installCore(eng);
			app.notify(`Ядро ${eng} установлено`);
			await load();
		} catch (e) {
			app.notify(e instanceof APIError ? e.message : 'Ошибка установки ядра');
		} finally {
			busyEngine = null;
		}
	}

	async function uploadManual(eng: string, e: Event) {
		const input = e.currentTarget as HTMLInputElement;
		const file = input.files?.[0];
		if (!file) return;
		busyEngine = eng;
		try {
			const fd = new FormData();
			fd.append('file', file);
			const res = await fetch(`/api/cores/${encodeURIComponent(eng)}/upload`, {
				method: 'POST',
				credentials: 'same-origin',
				body: fd
			});
			const data = await res.json().catch(() => ({}));
			if (!res.ok) throw new Error(data.error || `HTTP ${res.status}`);
			app.notify(`Архив ядра ${eng} загружен и распакован`);
			await load();
		} catch (err) {
			app.notify(err instanceof Error ? err.message : 'Ошибка загрузки файла');
		} finally {
			busyEngine = null;
			input.value = '';
		}
	}

	async function remove(eng: string) {
		try {
			await api.deleteCore(eng);
			app.notify(`Ядро ${eng} удалено`);
			await load();
		} catch (e) {
			app.notify(e instanceof APIError ? e.message : 'Ошибка удаления');
		}
	}
</script>

<div class="flex flex-col gap-4">
	<div class="kl-card p-4 flex items-center justify-between flex-wrap gap-3">
		<div>
			<div class="font-semibold text-[14.5px]">Независимое обновление ядер (Hot-Update Cores)</div>
			<div class="text-xs mt-0.5" style="color: var(--text-muted);">
				Бинарники хранятся в <span class="mono">/opt/lib/keenloom/cores/</span>, проверяются по <span class="mono">SHA-256</span> и обновляются без переустановки <span class="mono">.ipk</span>.
			</div>
		</div>
		<button type="button" class="kl-btn kl-btn-primary" disabled={refreshing} onclick={refresh}>
			{refreshing ? 'Проверка…' : 'Проверить манифест'}
		</button>
	</div>

	{#if loading}
		<div class="kl-card p-6 text-xs" style="color: var(--text-muted);">Загрузка…</div>
	{:else}
		<div class="grid grid-cols-1 lg:grid-cols-2 gap-4">
			{#each cores as c (c.engine)}
				<article class="kl-card overflow-hidden flex flex-col justify-between">
					<div class="px-4 py-3 border-b flex items-center justify-between gap-2" style="border-color: var(--border);">
						<div class="flex items-center gap-2">
							<h2 class="text-[15px] font-bold m-0 uppercase">{c.engine}</h2>
							<span
								class="kl-badge"
								class:kl-badge-warn={c.updateAvailable || c.requiresKeenloomUpdate}
								class:kl-badge-ok={!c.updateAvailable && !c.requiresKeenloomUpdate && c.installed}
							>
								{#if c.requiresKeenloomUpdate}
									Требуется Keenloom ≥ {c.minKeenloomVersion}
								{:else if c.updateAvailable}
									Доступно обновление
								{:else if c.installed}
									Актуально
								{:else}
									Не установлено
								{/if}
							</span>
						</div>
						<span class="mono text-xs" style="color: var(--text-faint);">{c.arch}</span>
					</div>

					<div class="p-4 grid grid-cols-2 gap-3 text-xs">
						<div>
							<div class="text-[11px] uppercase tracking-wider" style="color: var(--text-faint);">Установлено</div>
							<div class="mono font-semibold mt-0.5">{c.version || '—'}</div>
						</div>
						<div>
							<div class="text-[11px] uppercase tracking-wider" style="color: var(--text-faint);">В манифесте</div>
							<div class="mono font-semibold mt-0.5">{c.latestVersion || '—'}</div>
						</div>
						<div class="col-span-2">
							<div class="text-[11px] uppercase tracking-wider" style="color: var(--text-faint);">Бинарники</div>
							<div class="mono mt-0.5" style="color: var(--text-muted);">{c.binaries?.join(', ') || '—'}</div>
						</div>
						{#if c.requiresKeenloomUpdate && c.minKeenloomVersion}
							<div class="col-span-2 px-3 py-2 rounded-md text-[12px]" style="background: var(--warn-soft); color: var(--warn);">
								Для установки ядра {c.latestVersion} сначала обновите Keenloom до версии <strong>{c.minKeenloomVersion}</strong> или выше в разделе «Настройки».
							</div>
						{/if}
					</div>

					<div class="px-4 py-3 border-t flex items-center justify-between flex-wrap gap-2" style="background: color-mix(in srgb, var(--surface-2) 55%, transparent); border-color: var(--border);">
						<div class="flex items-center gap-2 flex-wrap">
							{#if c.latestVersion}
								<button
									type="button"
									class="kl-btn kl-btn-sm {!c.installed || c.updateAvailable ? 'kl-btn-primary' : ''}"
									disabled={busyEngine === c.engine || c.requiresKeenloomUpdate}
									title={c.requiresKeenloomUpdate ? `Требуется Keenloom ≥ ${c.minKeenloomVersion}` : ''}
									onclick={() => install(c.engine)}
								>
									{#if busyEngine === c.engine}
										Установка…
									{:else if !c.installed}
										Установить
									{:else if c.updateAvailable}
										Обновить до {c.latestVersion}
									{:else}
										Переустановить
									{/if}
								</button>
							{/if}
							<label class="kl-btn kl-btn-sm">
								Загрузить .tar.gz
								<input type="file" accept=".tar.gz,.tgz" class="hidden" onchange={(e) => uploadManual(c.engine, e)} />
							</label>
							{#if c.installed}
								<button type="button" class="kl-btn kl-btn-sm kl-btn-danger" onclick={() => remove(c.engine)}>
									Удалить
								</button>
							{/if}
						</div>
					</div>
				</article>
			{/each}
		</div>
	{/if}
</div>
