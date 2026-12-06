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
			<div class="font-semibold text-sm">Независимое обновление ядер (Hot-Update Cores)</div>
			<div class="text-xs mt-0.5" style="color: var(--text-muted);">
				Бинарники хранятся в <span class="mono">/opt/lib/keenloom/cores/</span>, проверяются по SHA-256 и обновляются без переустановки .ipk.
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
					<div class="px-4 py-3 border-b flex items-center justify-between" style="border-color: var(--border);">
						<h2 class="text-sm font-semibold m-0 uppercase">{c.engine}</h2>
						<span
							class="kl-badge"
							style="
								background: {c.updateAvailable ? 'var(--warn-soft)' : c.installed ? 'var(--ok-soft)' : 'var(--surface-2)'};
								color: {c.updateAvailable ? 'var(--warn)' : c.installed ? 'var(--ok)' : 'var(--text-muted)'};
							"
						>
							{c.updateAvailable ? 'Доступно обновление' : c.installed ? 'Установлено' : 'Не установлено'}
						</span>
					</div>
					<div class="p-4 grid grid-cols-2 gap-3 text-xs">
						<div>
							<div style="color: var(--text-muted);">Установлено</div>
							<div class="mono font-semibold mt-0.5">{c.version || '—'}</div>
						</div>
						<div>
							<div style="color: var(--text-muted);">В манифесте</div>
							<div class="mono font-semibold mt-0.5">{c.latestVersion || '—'}</div>
						</div>
						<div>
							<div style="color: var(--text-muted);">Архитектура</div>
							<div class="mono font-semibold mt-0.5">{c.arch}</div>
						</div>
						<div>
							<div style="color: var(--text-muted);">Бинарники</div>
							<div class="mono font-semibold mt-0.5">{c.binaries?.join(', ') || '—'}</div>
						</div>
					</div>
					<div class="px-4 py-3 border-t flex items-center justify-between flex-wrap gap-2" style="background: var(--surface-2); border-color: var(--border);">
						<div class="flex items-center gap-2 flex-wrap">
							{#if c.latestVersion}
								<button
									type="button"
									class="kl-btn !py-1 !px-2.5 !text-xs {!c.installed || c.updateAvailable ? 'kl-btn-primary' : ''}"
									disabled={busyEngine === c.engine}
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
							<label class="kl-btn !py-1 !px-2.5 !text-xs">
								Загрузить .tar.gz
								<input type="file" accept=".tar.gz,.tgz" class="hidden" onchange={(e) => uploadManual(c.engine, e)} />
							</label>
							{#if c.installed}
								<button type="button" class="kl-btn !py-1 !px-2.5 !text-xs" style="color: var(--err);" onclick={() => remove(c.engine)}>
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
