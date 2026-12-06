<script lang="ts">
	import { onDestroy, onMount } from 'svelte';
	import { api, APIError, type AccountMeta } from '$lib/api';
	import { app } from '$lib/app.svelte';

	let accounts = $state<AccountMeta[]>([]);
	let loading = $state(true);
	let extVersion = $state<string | null>(null);
	let loginPending = $state<{ provider: 'vk' | 'max'; nonce: string; targetId?: string } | null>(null);
	let checkingId = $state<string | null>(null);

	// QR-вход VK (без расширения, работает с телефона и любого браузера).
	let qrDlg: HTMLDialogElement | undefined;
	let qrLabel = $state('');
	let qrTargetId = $state<string | undefined>(undefined);
	let qrSessionId = $state('');
	let qrDataUrl = $state('');
	let qrAuthUrl = $state('');
	let qrStatus = $state<'idle' | 'loading' | 'pending' | 'scanned' | 'confirmed' | 'declined' | 'expired' | 'error'>('idle');
	let qrMessage = $state('');
	let qrTimer: ReturnType<typeof setInterval> | null = null;

	let importDlg: HTMLDialogElement | undefined;
	let impLabel = $state('');
	let impRaw = $state('');
	let impBusy = $state(false);
	let impErr = $state('');

	async function load() {
		loading = true;
		try {
			accounts = await api.listAccounts();
		} catch (e) {
			app.notify(e instanceof APIError ? e.message : 'Ошибка загрузки аккаунтов');
		} finally {
			loading = false;
		}
	}

	function stopQRPoll() {
		if (qrTimer) {
			clearInterval(qrTimer);
			qrTimer = null;
		}
	}

	async function openVKQR(targetId?: string, initialLabel = '') {
		stopQRPoll();
		qrTargetId = targetId;
		qrLabel = initialLabel;
		qrSessionId = '';
		qrDataUrl = '';
		qrAuthUrl = '';
		qrStatus = 'loading';
		qrMessage = 'Запрос QR-кода у VK…';
		qrDlg?.showModal();
		await startVKQRSession();
	}

	async function startVKQRSession() {
		stopQRPoll();
		qrStatus = 'loading';
		qrMessage = 'Запрос QR-кода у VK…';
		qrDataUrl = '';
		qrAuthUrl = '';
		try {
			const res = await api.vkQRStart({ label: qrLabel.trim() || undefined, targetId: qrTargetId });
			qrSessionId = res.sessionId;
			qrDataUrl = res.qrDataUrl;
			qrAuthUrl = res.authUrl;
			qrStatus = 'pending';
			qrMessage = 'Отсканируйте QR-код камерой или в приложении VK';
			qrTimer = setInterval(() => void pollVKQR(), 2000);
		} catch (err) {
			qrStatus = 'error';
			qrMessage = err instanceof APIError ? err.message : 'Не удалось получить QR-код VK';
		}
	}

	async function pollVKQR() {
		if (!qrSessionId) return;
		try {
			const res = await api.vkQRPoll(qrSessionId);
			qrMessage = res.message || '';
			if (res.status === 'pending') {
				qrStatus = 'pending';
			} else if (res.status === 'scanned') {
				qrStatus = 'scanned';
			} else if (res.status === 'confirmed') {
				stopQRPoll();
				qrStatus = 'confirmed';
				const acc = res.account;
				app.notify(
					acc
						? `VK ${acc.id} добавлен (${acc.status === 'ok' ? 'TURN OK' : acc.lastError || acc.status})`
						: 'Аккаунт VK добавлен'
				);
				await load();
				setTimeout(() => qrDlg?.close(), 700);
			} else {
				stopQRPoll();
				qrStatus = (res.status as typeof qrStatus) || 'error';
			}
		} catch (err) {
			stopQRPoll();
			qrStatus = 'error';
			qrMessage = err instanceof APIError ? err.message : 'Ошибка опроса статуса VK';
		}
	}

	function closeVKQR() {
		stopQRPoll();
		qrDlg?.close();
	}

	onMount(() => {
		void load();

		const onMsg = async (event: MessageEvent) => {
			const msg = event.data;
			if (event.source !== window || !msg || msg.source !== 'keenloom-ext') return;
			if (msg.type === 'pong') {
				extVersion = String(msg.version || '1.0');
			}
			if (msg.type === 'result' && loginPending && msg.nonce === loginPending.nonce) {
				const pending = loginPending;
				loginPending = null;
				if (msg.error) {
					if (msg.error !== 'cancelled') app.notify(String(msg.error));
					return;
				}
				try {
					const payload = msg.record
						? { id: pending.targetId, record: msg.record }
						: { id: pending.targetId, token: String(msg.token || '') };
					const saved = await api.importAccount(payload);
					app.notify(`Аккаунт ${saved.id} сохранён (${saved.status === 'ok' ? 'TURN OK' : saved.lastError || saved.status})`);
					await load();
				} catch (err) {
					app.notify(err instanceof APIError ? err.message : 'Ошибка импорта аккаунта');
				}
			}
		};

		window.addEventListener('message', onMsg);
		window.postMessage({ source: 'keenloom-panel', type: 'ping' }, location.origin);
		return () => window.removeEventListener('message', onMsg);
	});

	onDestroy(() => {
		stopQRPoll();
	});

	function startExtLogin(provider: 'vk' | 'max', targetId?: string) {
		const nonce = String(Date.now()) + '-' + Math.random().toString(36).slice(2, 8);
		loginPending = { provider, nonce, targetId };
		window.postMessage({ source: 'keenloom-panel', type: 'login', provider, nonce }, location.origin);
	}

	async function handleManualImport(e: SubmitEvent) {
		e.preventDefault();
		impBusy = true;
		impErr = '';
		try {
			const saved = await api.importAccount({ label: impLabel, rawText: impRaw });
			importDlg?.close();
			impLabel = '';
			impRaw = '';
			app.notify(`Аккаунт ${saved.id} добавлен (${saved.status})`);
			await load();
		} catch (err) {
			impErr = err instanceof APIError ? err.message : 'Ошибка импорта';
		} finally {
			impBusy = false;
		}
	}

	async function checkOne(id: string) {
		checkingId = id;
		try {
			const res = await api.checkAccount(id);
			app.notify(res.ok ? `${id}: TURN получен` : `${id}: ${res.error}`);
			await load();
		} catch (err) {
			app.notify(err instanceof APIError ? err.message : 'Ошибка проверки');
		} finally {
			checkingId = null;
		}
	}

	async function removeOne(id: string) {
		try {
			await api.deleteAccount(id);
			app.notify(`Аккаунт ${id} удалён`);
			await load();
		} catch (err) {
			app.notify(err instanceof APIError ? err.message : 'Ошибка удаления');
		}
	}

	function extDownloadHref(): string {
		if (typeof location === 'undefined') return '/api/extension/download';
		return `/api/extension/download?origin=${encodeURIComponent(location.origin)}`;
	}
</script>

<div class="flex flex-col gap-4">
	<div
		class="kl-card p-4 flex items-center justify-between flex-wrap gap-3 border"
		style="background: var(--accent-soft); border-color: var(--accent-border);"
	>
		<div>
			<div class="font-semibold text-sm">Быстрый вход в VK по QR-коду (без расширений)</div>
			<div class="text-xs mt-0.5" style="color: var(--text-muted);">
				Отсканируйте QR-код приложением VK на телефоне — токен сохранится в зашифрованное хранилище роутера (AES-256-GCM).
			</div>
		</div>
		<div class="flex items-center gap-2 flex-wrap">
			<button type="button" class="kl-btn kl-btn-primary" onclick={() => openVKQR()}>
				Войти в VK по QR-коду
			</button>
			<button type="button" class="kl-btn" onclick={() => importDlg?.showModal()}>
				Импорт JSON / remixsid
			</button>
		</div>
	</div>

	<div
		class="kl-card p-4 flex items-center justify-between flex-wrap gap-3 border"
		style="background: {extVersion ? 'var(--ok-soft)' : 'var(--surface)'}; border-color: {extVersion ? 'var(--ok)' : 'var(--border)'};"
	>
		<div>
			<div class="font-semibold text-sm">
				{#if extVersion}
					Расширение keenloom подключено (v{extVersion})
				{:else}
					Расширение Chrome / Edge / Яндекс (для MAX и резервного входа в VK)
				{/if}
			</div>
			<div class="text-xs mt-0.5" style="color: var(--text-muted);">
				{#if extVersion}
					Вход в 1 клик из живой сессии браузера (поддерживает и VK, и MAX).
				{:else}
					Нужно для входа в MAX или если VK запросит капчу при QR-входе. Загружается через chrome://extensions (режим разработчика).
				{/if}
			</div>
		</div>
		<div class="flex items-center gap-2 flex-wrap">
			{#if extVersion}
				<button type="button" class="kl-btn kl-btn-primary" onclick={() => startExtLogin('vk')} disabled={!!loginPending}>
					+ VK (расширение)
				</button>
				<button type="button" class="kl-btn kl-btn-primary" onclick={() => startExtLogin('max')} disabled={!!loginPending}>
					+ MAX (расширение)
				</button>
			{:else}
				<a class="kl-btn no-underline" href={extDownloadHref()} download="keenloom-login.zip">
					Скачать keenloom-login.zip
				</a>
			{/if}
		</div>
	</div>

	<div class="kl-card overflow-hidden">
		<div class="px-4 py-3 border-b flex items-center justify-between" style="border-color: var(--border);">
			<h2 class="text-sm font-semibold m-0">Хранилище аккаунтов (AES-256-GCM)</h2>
			<span class="mono text-xs" style="color: var(--text-muted);">{accounts.length} шт.</span>
		</div>

		{#if loading}
			<div class="p-6 text-xs" style="color: var(--text-muted);">Загрузка…</div>
		{:else if accounts.length === 0}
			<div class="p-6 text-xs" style="color: var(--text-muted);">
				Аккаунтов пока нет. Нажмите «Войти в VK по QR-коду» сверху (для VK), используйте расширение (для MAX/VK) или ручной импорт.
			</div>
		{:else}
			<div class="divide-y" style="border-color: var(--border);">
				{#each accounts as acc (acc.id)}
					<div class="p-4 flex items-center justify-between flex-wrap gap-3">
						<div>
							<div class="font-semibold text-sm flex items-center gap-2">
								<span>{acc.label}</span>
								<span class="mono text-xs font-normal" style="color: var(--text-muted);">({acc.id})</span>
								<span class="kl-badge" style="background: var(--accent-soft); color: var(--accent);">
									{acc.provider.toUpperCase()}
								</span>
								<span
									class="kl-badge"
									style="
										background: {acc.status === 'ok' ? 'var(--ok-soft)' : acc.status === 'expired' ? 'var(--err-soft)' : 'var(--warn-soft)'};
										color: {acc.status === 'ok' ? 'var(--ok)' : acc.status === 'expired' ? 'var(--err)' : 'var(--warn)'};
									"
								>
									{acc.status === 'ok' ? 'TURN OK' : acc.status === 'expired' ? 'Истёк' : acc.status}
								</span>
							</div>
							{#if acc.lastError}
								<div class="text-xs mt-1" style="color: var(--err);">{acc.lastError}</div>
							{/if}
						</div>

						<div class="flex items-center gap-2 flex-wrap">
							<button
								type="button"
								class="kl-btn !py-1 !px-2.5 !text-xs"
								disabled={checkingId === acc.id}
								onclick={() => checkOne(acc.id)}
							>
								{checkingId === acc.id ? 'Проверка…' : 'Проверить TURN'}
							</button>
							{#if acc.provider === 'vk' && acc.status !== 'ok'}
								<button
									type="button"
									class="kl-btn kl-btn-primary !py-1 !px-2.5 !text-xs"
									onclick={() => openVKQR(acc.id, acc.label)}
								>
									Обновить по QR
								</button>
							{:else if extVersion && acc.status !== 'ok'}
								<button
									type="button"
									class="kl-btn kl-btn-primary !py-1 !px-2.5 !text-xs"
									onclick={() => startExtLogin(acc.provider, acc.id)}
								>
									Переавторизовать
								</button>
							{/if}
							<button
								type="button"
								class="kl-btn !py-1 !px-2.5 !text-xs"
								style="color: var(--err);"
								onclick={() => removeOne(acc.id)}
							>
								Удалить
							</button>
						</div>
					</div>
				{/each}
			</div>
		{/if}
	</div>
</div>

<dialog
	bind:this={qrDlg}
	onclose={stopQRPoll}
	aria-labelledby="qrTitle"
	class="p-0 rounded-[10px] border w-[min(420px,calc(100vw-24px))] m-auto"
	style="background: var(--surface); color: var(--text); border-color: var(--border);"
>
	<div class="px-4 py-3 border-b flex items-center justify-between" style="border-color: var(--border);">
		<h1 id="qrTitle" class="text-base font-bold m-0">Вход в VK по QR-коду</h1>
		<button type="button" class="kl-btn !py-1 !px-2 !text-xs" onclick={closeVKQR}>Закрыть</button>
	</div>
	<div class="p-4 flex flex-col items-center gap-3 text-center">
		{#if !qrTargetId}
			<div class="w-full flex flex-col gap-1 text-left">
				<label for="qrLabelInput" class="text-xs font-semibold">Метка аккаунта (опционально)</label>
				<input id="qrLabelInput" class="kl-input" type="text" placeholder="Например: Основной VK" bind:value={qrLabel} />
			</div>
		{/if}

		{#if qrDataUrl}
			<div class="p-3 rounded-lg bg-white border" style="border-color: var(--border);">
				<img src={qrDataUrl} alt="VK QR код для входа" class="w-56 h-56 block" />
			</div>
		{:else if qrStatus === 'loading'}
			<div class="w-56 h-56 rounded-lg border flex items-center justify-center text-xs" style="border-color: var(--border); color: var(--text-muted);">
				Загрузка QR…
			</div>
		{/if}

		<div
			class="text-xs px-3 py-2 rounded-md w-full"
			style="
				background: {qrStatus === 'confirmed' ? 'var(--ok-soft)' : qrStatus === 'scanned' ? 'var(--accent-soft)' : qrStatus === 'error' || qrStatus === 'declined' || qrStatus === 'expired' ? 'var(--err-soft)' : 'var(--surface-2)'};
				color: {qrStatus === 'confirmed' ? 'var(--ok)' : qrStatus === 'scanned' ? 'var(--accent)' : qrStatus === 'error' || qrStatus === 'declined' || qrStatus === 'expired' ? 'var(--err)' : 'var(--text)'};
			"
		>
			{qrMessage || 'Ожидание…'}
		</div>

		{#if qrAuthUrl && (qrStatus === 'pending' || qrStatus === 'scanned')}
			<a href={qrAuthUrl} target="_blank" rel="noopener noreferrer" class="text-xs underline" style="color: var(--accent);">
				Открыть ссылку подтверждения на этом устройстве
			</a>
		{/if}

		<div class="flex justify-end gap-2 w-full pt-1">
			<button type="button" class="kl-btn" onclick={startVKQRSession} disabled={qrStatus === 'loading'}>
				Новый QR
			</button>
			<button type="button" class="kl-btn" onclick={closeVKQR}>Закрыть</button>
		</div>
	</div>
</dialog>

<dialog
	bind:this={importDlg}
	aria-labelledby="impTitle"
	class="p-0 rounded-[10px] border w-[min(520px,calc(100vw-24px))] m-auto"
	style="background: var(--surface); color: var(--text); border-color: var(--border);"
>
	<div class="px-4 py-3 border-b flex items-center justify-between" style="border-color: var(--border);">
		<h1 id="impTitle" class="text-base font-bold m-0">Ручной импорт VK / MAX</h1>
		<button type="button" class="kl-btn !py-1 !px-2 !text-xs" onclick={() => importDlg?.close()}>Закрыть</button>
	</div>
	<form onsubmit={handleManualImport} class="p-4 flex flex-col gap-3">
		<div class="flex flex-col gap-1">
			<label for="impLabel" class="text-xs font-semibold">Метка аккаунта</label>
			<input id="impLabel" class="kl-input" type="text" placeholder="Например: Основной VK" bind:value={impLabel} />
		</div>
		<div class="flex flex-col gap-1">
			<label for="impRaw" class="text-xs font-semibold">JSON MRTT/wdtt-panel, токен VK (vk1...) или remixsid=...</label>
			<textarea id="impRaw" class="kl-input mono min-h-[92px]" bind:value={impRaw} required></textarea>
		</div>
		{#if impErr}
			<div class="text-xs px-3 py-2 rounded-md" style="background: var(--err-soft); color: var(--err);">{impErr}</div>
		{/if}
		<div class="flex justify-end gap-2 pt-2">
			<button type="button" class="kl-btn" onclick={() => importDlg?.close()}>Отмена</button>
			<button type="submit" class="kl-btn kl-btn-primary" disabled={impBusy}>
				{impBusy ? 'Проверка…' : 'Проверить и сохранить'}
			</button>
		</div>
	</form>
</dialog>
