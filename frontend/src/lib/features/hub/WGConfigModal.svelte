<script lang="ts">
	import { untrack } from 'svelte';
	import { api, type HubNodeWGConfig } from '$lib/api';
	import { app } from '$lib/app.svelte';
	import { copyText } from '$lib/clipboard';
	import Icon from '$lib/components/ui/Icon.svelte';
	import Modal from '$lib/components/ui/Modal.svelte';
	import { getErrorMessage } from '$lib/utils/errors';

	/**
	 * Модалка выдачи WireGuard/AmneziaWG конфига, QR-кода, портала и команд CLI KeeneticOS
	 * для устройств (телефон / ПК) и роутеров без Entware.
	 */
	let {
		open = $bindable(false),
		nodeId = '',
		title = ''
	}: {
		open: boolean;
		nodeId: string;
		title: string;
	} = $props();

	let dialogEl: HTMLDialogElement | undefined = $state(undefined);
	let loading = $state(false);
	let data = $state<HubNodeWGConfig | null>(null);
	let error = $state('');
	let iface = $state('Wireguard0');
	let mainTab = $state<'config' | 'second'>('config');
	let cliTab = $state<'post' | 'full'>('post');

	const hasSecondTab = $derived(
		Boolean(
			data &&
				((data.kind === 'device' && data.portalUrl) ||
					(data.kind !== 'device' && (data.keeneticCli || data.keeneticCliFull)))
		)
	);

	const firstTabLabel = $derived(
		data?.kind === 'device' ? (data.ascEnabled ? 'AmneziaWG' : 'WireGuard') : 'Конфиг .conf'
	);

	const secondTabLabel = $derived(data?.kind === 'device' ? 'Портал' : 'Команды CLI');

	async function loadConfig(id: string, targetIface?: string) {
		if (!id) return;
		loading = true;
		error = '';
		try {
			const res = await api.hubNodeWGConfig(id, targetIface);
			data = res;
			if (res.keeneticIface) iface = res.keeneticIface;
		} catch (err) {
			error = getErrorMessage(err);
		} finally {
			loading = false;
		}
	}

	let wasOpen = false;
	$effect(() => {
		const isOpen = open;
		const id = nodeId;
		if (isOpen && !wasOpen) {
			untrack(() => {
				data = null;
				error = '';
				mainTab = 'config';
				cliTab = 'post';
				void loadConfig(id, iface);
			});
		}
		wasOpen = isOpen;
	});

	async function handleCopy(text: string, label: string) {
		const ok = await copyText(text, dialogEl);
		if (ok) {
			app.notifySuccess(`${label} скопирован в буфер обмена`);
		} else {
			app.notifyError('Не удалось скопировать — выделите текст вручную');
		}
	}

	function handleDownload() {
		if (!data) return;
		const blob = new Blob([data.config], { type: 'text/plain;charset=utf-8' });
		const url = URL.createObjectURL(blob);
		const a = document.createElement('a');
		a.href = url;
		a.download = data.filename || 'keenloom-hub.conf';
		document.body.appendChild(a);
		a.click();
		a.remove();
		URL.revokeObjectURL(url);
	}

	function handleIfaceChange(e: Event) {
		const next = (e.currentTarget as HTMLSelectElement).value;
		iface = next;
		void loadConfig(nodeId, next);
	}
</script>

<Modal bind:open bind:dialogEl {title} width="540px">
	<div class="kl-dialog-body flex flex-col gap-4">
		{#if loading && !data}
			<p class="kl-hint m-0" role="status">Формируем конфигурацию…</p>
		{:else if error}
			<div class="kl-callout kl-callout-err" role="alert">{error}</div>
		{:else if data}
			{#if hasSecondTab}
				<div class="flex gap-1.5 p-1 rounded-lg border border-border bg-subpanel" role="tablist" aria-label="Раздел настройки">
					<button
						type="button"
						role="tab"
						aria-selected={mainTab === 'config'}
						class="kl-btn kl-btn-sm flex-1"
						class:is-seg-active={mainTab === 'config'}
						class:is-seg-idle={mainTab !== 'config'}
						onclick={() => (mainTab = 'config')}
					>
						{firstTabLabel}
					</button>
					<button
						type="button"
						role="tab"
						aria-selected={mainTab === 'second'}
						class="kl-btn kl-btn-sm flex-1"
						class:is-seg-active={mainTab === 'second'}
						class:is-seg-idle={mainTab !== 'second'}
						onclick={() => (mainTab = 'second')}
					>
						{secondTabLabel}
					</button>
				</div>
			{/if}

			{#if mainTab === 'config'}
				{#if data.warnings?.length}
					<div class="flex flex-col gap-2">
						{#each data.warnings as warn}
							<div class="kl-callout kl-callout-warn text-[13px]">{warn}</div>
						{/each}
					</div>
				{/if}

				{#if data.kind === 'device'}
					<p class="kl-hint m-0">
						Отсканируйте QR-код или импортируйте файл <code>{data.filename}</code> в приложении
						<strong>{data.ascEnabled ? 'AmneziaWG' : 'WireGuard'}</strong>. Совет: включите <em>On-Demand</em> (автоподключение вне домашнего Wi-Fi), чтобы туннель поднимался сам.
					</p>
				{:else}
					<p class="kl-hint m-0">
						Загрузите файл <code>{data.filename}</code> в веб-интерфейсе роутера (в Keenetic:
						<strong>Интернет → Другие подключения → WireGuard → Загрузить из файла</strong>).
					</p>
					<div class="kl-callout text-[12.5px] flex flex-col gap-1">
						<strong>Нужна ли вкладка «Команды CLI»?</strong>
						<span>
							• <strong>Для Keenetic без Entware — да, один раз:</strong> веб-интерфейс Keenetic после импорта <code>.conf</code> не открывает доступ из туннеля в LAN и не прописывает маршруты{data.ascEnabled ? ', а также не поддерживает параметры обфускации AmneziaWG' : ''}. Команды вставляются прямо в браузере (<code>http://&lt;IP-роутера&gt;/a</code>), программы не нужны.
						</span>
						<span>
							• <strong>Для OpenWrt / MikroTik / Linux:</strong> команды CLI KeeneticOS не нужны, достаточно файла <code>.conf</code>.
						</span>
					</div>
				{/if}

				{#if data.qrCodeDataUrl}
					<div class="flex justify-center">
						<div class="kl-qr-frame">
							<img src={data.qrCodeDataUrl} alt="QR-код для {data.name}" width="216" height="216" />
						</div>
					</div>
				{/if}

				<div class="flex flex-wrap gap-2">
					<button type="button" class="kl-btn kl-btn-primary" onclick={handleDownload}>
						<Icon name="download" size={15} /> Скачать {data.filename}
					</button>
					<button type="button" class="kl-btn" onclick={() => void handleCopy(data?.config ?? '', 'Конфиг .conf')}>
						<Icon name="copy" size={15} /> Копировать .conf
					</button>
				</div>

				<details class="kl-disclosure" open={!data.qrCodeDataUrl}>
					<summary>Содержимое файла {data.filename}</summary>
					<div class="pt-2">
						<textarea
							class="kl-input mono text-[12px]"
							rows="10"
							readonly
							aria-label="Конфигурация WireGuard"
							value={data.config}
							onclick={(e) => e.currentTarget.select()}
						></textarea>
					</div>
				</details>
			{:else if data.kind === 'device' && data.portalUrl}
				<p class="kl-hint m-0">
					После включения туннеля отсканируйте QR-код камерой телефона и нажмите в браузере
					<strong>«На экран Домой»</strong> — на рабочем столе появится ярлык с вашими ссылками и роутерами без ввода пароля.
				</p>

				{#if data.portalQrCodeDataUrl}
					<div class="flex justify-center">
						<div class="kl-qr-frame">
							<img src={data.portalQrCodeDataUrl} alt="QR-код портала Хаба" width="216" height="216" />
						</div>
					</div>
				{/if}

				<div class="flex flex-col gap-2 text-[13px]">
					<div class="flex flex-wrap items-center justify-between gap-2">
						<span class="text-muted">Прямой адрес (работает всегда):</span>
						<div class="flex items-center gap-1.5">
							<code class="mono">{data.portalUrl}</code>
							<button
								type="button"
								class="kl-btn kl-btn-sm"
								onclick={() => void handleCopy(data?.portalUrl ?? '', 'Адрес портала')}
							>
								<Icon name="copy" size={13} /> Копировать
							</button>
						</div>
					</div>
					{#if data.portalHostUrl}
						<div class="flex flex-wrap items-center justify-between gap-2">
							<span class="text-muted">По локальному имени (DNS Хаба):</span>
							<div class="flex items-center gap-1.5">
								<code class="mono">{data.portalHostUrl}</code>
								<button
									type="button"
									class="kl-btn kl-btn-sm"
									onclick={() => void handleCopy(data?.portalHostUrl ?? '', 'Локальный адрес портала')}
								>
									<Icon name="copy" size={13} /> Копировать
								</button>
							</div>
						</div>
					{/if}
				</div>
			{:else if data.keeneticCli || data.keeneticCliFull}
				<div class="flex flex-col gap-2">
					<div class="flex flex-wrap items-center justify-between gap-2">
						<div class="text-[14px] font-medium">Команды CLI для KeeneticOS</div>
						<label class="flex items-center gap-2 text-[12px] text-muted">
							Интерфейс:
							<select class="kl-select kl-select-sm mono" value={iface} onchange={handleIfaceChange} disabled={loading}>
								{#each [0, 1, 2, 3, 4, 5, 6, 7, 8, 9] as num}
									<option value="Wireguard{num}">Wireguard{num}</option>
								{/each}
							</select>
						</label>
					</div>

					<div class="kl-tablist !mb-0" role="tablist" aria-label="Вариант команд CLI">
						<button
							type="button"
							class="kl-tab"
							role="tab"
							aria-selected={cliTab === 'post'}
							onclick={() => (cliTab = 'post')}
						>
							После импорта .conf
						</button>
						<button
							type="button"
							class="kl-tab"
							role="tab"
							aria-selected={cliTab === 'full'}
							onclick={() => (cliTab = 'full')}
						>
							Полная настройка в CLI
						</button>
					</div>

					<p class="kl-hint m-0 text-[12px]">
						{#if cliTab === 'post'}
							Откройте в браузере веб-консоль Keenetic (<code>http://&lt;IP-роутера&gt;/a</code>) после загрузки <code>.conf</code> и выполните блок ниже — Telnet и SSH не нужны.
						{:else}
							Если не хотите загружать файл <code>.conf</code>: откройте в браузере <code>http://&lt;IP-роутера&gt;/a</code> и вставьте весь блок — туннель создастся и сохранится целиком.
						{/if}
					</p>

					<ul class="m-0 pl-4 text-[12px] text-muted flex flex-col gap-0.5">
						<li><code>security-level private</code> — разрешает доступ из Хаба к устройствам в домашней сети этого роутера</li>
						{#if data.ascEnabled}
							<li><code>wireguard asc …</code> — включает обфускацию AmneziaWG (в обычном веб-интерфейсе Keenetic этих полей нет)</li>
						{/if}
						{#if data.allowedIps?.length}
							<li><code>ip route …</code> — добавляет маршруты к сетям Хаба, чтобы не вводить их вручную по одному</li>
						{/if}
						<li><code>system configuration save</code> — сохраняет настройки, чтобы они не сбросились после перезагрузки</li>
					</ul>

					<textarea
						class="kl-input mono text-[12px]"
						rows={cliTab === 'post' ? 8 : 13}
						readonly
						aria-label="Команды CLI KeeneticOS"
						value={cliTab === 'post' ? (data.keeneticCli ?? '') : (data.keeneticCliFull ?? '')}
						onclick={(e) => e.currentTarget.select()}
					></textarea>

					<div class="flex justify-end">
						<button
							type="button"
							class="kl-btn kl-btn-sm"
							onclick={() =>
								void handleCopy(
									cliTab === 'post' ? (data?.keeneticCli ?? '') : (data?.keeneticCliFull ?? ''),
									'Команды CLI'
								)}
						>
							<Icon name="copy" size={14} /> Копировать команды CLI
						</button>
					</div>
				</div>
			{/if}
		{/if}
	</div>
	{#snippet footer()}
		<button type="button" class="kl-btn" onclick={() => (open = false)}>Закрыть</button>
	{/snippet}
</Modal>

<style>
	.kl-qr-frame {
		padding: 12px;
		background: var(--on-accent);
		border-radius: var(--radius-xl);
		border: 1px solid var(--border);
		line-height: 0;
	}
	.kl-select-sm {
		padding: 4px 28px 4px 8px;
		font-size: 12px;
		min-height: 0;
	}
	.is-seg-active {
		background: var(--accent-soft);
		color: var(--accent);
		border-color: var(--accent-border);
	}
	.is-seg-idle {
		background: transparent;
		border-color: transparent;
	}
</style>
