<script lang="ts">
	import { untrack } from 'svelte';
	import { api, type HubNodeWGConfig } from '$lib/api';
	import { app } from '$lib/app.svelte';
	import { copyText } from '$lib/clipboard';
	import Icon from '$lib/components/ui/Icon.svelte';
	import Modal from '$lib/components/ui/Modal.svelte';
	import { getErrorMessage } from '$lib/utils/errors';

	/**
	 * Модалка выдачи WireGuard/AmneziaWG конфига, QR-кода и портала для устройства (телефон / ПК).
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
	let mainTab = $state<'config' | 'portal'>('config');

	const hasPortalTab = $derived(Boolean(data?.portalUrl));
	const firstTabLabel = $derived(data?.ascEnabled ? 'AmneziaWG' : 'WireGuard');

	async function loadConfig(id: string) {
		if (!id) return;
		loading = true;
		error = '';
		try {
			data = await api.hubNodeWGConfig(id);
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
				void loadConfig(id);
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
</script>

<Modal bind:open bind:dialogEl {title} width="520px">
	<div class="kl-dialog-body flex flex-col gap-4">
		{#if loading && !data}
			<p class="kl-hint m-0" role="status">Формируем конфигурацию…</p>
		{:else if error}
			<div class="kl-callout kl-callout-err" role="alert">{error}</div>
		{:else if data}
			{#if hasPortalTab}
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
						aria-selected={mainTab === 'portal'}
						class="kl-btn kl-btn-sm flex-1"
						class:is-seg-active={mainTab === 'portal'}
						class:is-seg-idle={mainTab !== 'portal'}
						onclick={() => (mainTab = 'portal')}
					>
						Портал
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

				<p class="kl-hint m-0">
					Отсканируйте QR-код или импортируйте файл <code>{data.filename}</code> в приложении
					<strong>{data.ascEnabled ? 'AmneziaWG' : 'WireGuard'}</strong>. Совет: включите <em>On-Demand</em> (автоподключение вне домашнего Wi-Fi), чтобы туннель поднимался сам.
				</p>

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
			{:else if data.portalUrl}
				<p class="kl-hint m-0">
					После включения туннеля отсканируйте QR-код камерой телефона и нажмите в браузере
					<strong>«На экран Домой»</strong> — на рабочем столе появится ярлык с вашей сетью и ссылками без ввода пароля.
				</p>

				{#if data.portalQrCodeDataUrl}
					<div class="flex justify-center">
						<div class="kl-qr-frame">
							<img src={data.portalQrCodeDataUrl} alt="QR-код портала Хаба" width="216" height="216" />
						</div>
					</div>
				{/if}

				<div class="flex flex-col gap-2 text-[13px]">
					{#if data.portalHostUrl}
						<div class="flex flex-wrap items-center justify-between gap-2">
							<span class="text-muted">Короткий адрес (DNS Хаба):</span>
							<div class="flex items-center gap-1.5">
								<code class="mono">{data.portalHostUrl}</code>
								<button
									type="button"
									class="kl-btn kl-btn-sm"
									onclick={() => void handleCopy(data?.portalHostUrl ?? '', 'Адрес портала')}
								>
									<Icon name="copy" size={13} /> Копировать
								</button>
							</div>
						</div>
					{/if}
					<div class="flex flex-wrap items-center justify-between gap-2">
						<span class="text-muted">Прямой IP (работает всегда):</span>
						<div class="flex items-center gap-1.5">
							<code class="mono">{data.portalUrl}</code>
							<button
								type="button"
								class="kl-btn kl-btn-sm"
								onclick={() => void handleCopy(data?.portalUrl ?? '', 'IP-адрес портала')}
							>
								<Icon name="copy" size={13} /> Копировать
							</button>
						</div>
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
