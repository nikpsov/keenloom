<script lang="ts">
	import { onDestroy, untrack } from 'svelte';
	import { api, type HubNodeWGConfig } from '$lib/api';
	import { app } from '$lib/app.svelte';
	import { copyText } from '$lib/clipboard';
	import Modal from '$lib/components/ui/Modal.svelte';
	import { getErrorMessage } from '$lib/utils/errors';

	/**
	 * Модалка выдачи WireGuard/AmneziaWG конфига и QR-кода для устройства (телефон / ПК).
	 * Оформлена по образцу UserLinkModal (VK TURN).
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
	let copied = $state(false);
	let resetTimer: ReturnType<typeof setTimeout> | null = null;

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
				copied = false;
				void loadConfig(id);
			});
		}
		wasOpen = isOpen;
	});

	async function handleCopy() {
		if (!data) return;
		const ok = await copyText(data.config, dialogEl);
		if (ok) {
			copied = true;
			app.notifySuccess('Конфиг скопирован в буфер обмена');
			if (resetTimer) clearTimeout(resetTimer);
			resetTimer = setTimeout(() => {
				copied = false;
				resetTimer = null;
			}, 2000);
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

	onDestroy(() => {
		if (resetTimer) clearTimeout(resetTimer);
	});
</script>

<Modal bind:open bind:dialogEl {title} width="500px">
	<div class="kl-dialog-body">
		{#if loading && !data}
			<p class="kl-hint m-0" role="status">Формируем конфигурацию…</p>
		{:else if error}
			<div class="kl-callout kl-callout-err" role="alert">{error}</div>
		{:else if data}
			{#if data.warnings?.length}
				<div class="flex flex-col gap-2">
					{#each data.warnings as warn}
						<div class="kl-callout kl-callout-warn text-[13px]">{warn}</div>
					{/each}
				</div>
			{/if}

			{#if data.qrCodeDataUrl}
				<div class="flex flex-col items-center gap-2">
					<div class="kl-qr-frame">
						<img
							src={data.qrCodeDataUrl}
							alt="QR-код для {data.name}"
							class="w-[220px] h-[220px] block [image-rendering:pixelated]"
						/>
					</div>
					<span class="kl-hint">
						Отсканируйте камерой в приложении {data.ascEnabled ? 'AmneziaWG' : 'WireGuard'}
					</span>
				</div>
			{/if}

			<textarea
				class="kl-input mono text-[12px] resize-none"
				rows="6"
				readonly
				aria-label="Конфигурация WireGuard"
				value={data.config}
				onclick={(e) => e.currentTarget.select()}
			></textarea>
		{/if}
	</div>

	{#snippet footer()}
		<button type="button" class="kl-btn" onclick={() => (open = false)}>Закрыть</button>
		{#if data}
			<div class="flex items-center gap-2">
				<button type="button" class="kl-btn" onclick={() => void handleCopy()}>
					{copied ? 'Скопировано ✓' : 'Копировать'}
				</button>
				<button type="button" class="kl-btn kl-btn-primary" onclick={handleDownload}>
					Скачать .conf
				</button>
			</div>
		{/if}
	{/snippet}
</Modal>

<style>
	.kl-qr-frame {
		padding: 12px;
		background: var(--on-accent);
		border-radius: var(--radius-lg);
		border: 1px solid var(--border);
		line-height: 0;
	}
</style>
