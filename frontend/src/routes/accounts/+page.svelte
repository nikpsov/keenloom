<script lang="ts">
	import { onDestroy, onMount, tick } from 'svelte';
	import { api, APIError, type AccountMeta } from '$lib/api';
	import { app } from '$lib/app.svelte';

	let accounts = $state<AccountMeta[]>([]);
	let loading = $state(true);
	let extVersion = $state<string | null>(null);
	let loginPending = $state<{ provider: 'vk' | 'max'; nonce: string; targetId?: string } | null>(null);
	let checkingId = $state<string | null>(null);
	let testingTeams = $state(false);
	let teamsStatus = $state('');

	// QR-вход VK (без расширения, работает с телефона и любого браузера).
	let qrDlg: HTMLDialogElement | undefined;
	let qrLabel = $state('');
	let qrTargetId = $state<string | undefined>(undefined);
	let qrSessionId = $state('');
	let qrDataUrl = $state('');
	let qrAuthUrl = $state('');
	let qrStatus = $state<'idle' | 'loading' | 'pending' | 'scanned' | 'need_otp' | 'confirmed' | 'declined' | 'expired' | 'error'>('idle');
	let qrMessage = $state('');
	let qrOtpCode = $state('');
	let qrOtpBusy = $state(false);
	let qrOtpErr = $state('');
	let qrOtpInput: HTMLInputElement | undefined = $state();
	let qrTimer: ReturnType<typeof setInterval> | null = null;
	let isMobileBrowser = $state(false);
	let isIOSBrowser = $state(false);

	let importDlg: HTMLDialogElement | undefined;
	let impLabel = $state('');
	let impRaw = $state('');
	let impBusy = $state(false);
	let impErr = $state('');

	async function load() {
		loading = true;
		try {
			accounts = await api.listAccounts();
			void app.refreshCounts();
		} catch (e) {
			app.notify(e instanceof APIError ? e.message : 'Ошибка загрузки аккаунтов');
		} finally {
			loading = false;
		}
	}

	async function testTeams() {
		testingTeams = true;
		teamsStatus = '';
		try {
			const res = await api.testVKTeams();
			teamsStatus = res.ok
				? `VK Teams TURN доступен (узлов: ${res.urls?.length ?? 0})`
				: res.error || 'VK Teams недоступен';
			app.notify(teamsStatus);
		} catch (e) {
			teamsStatus = e instanceof APIError ? e.message : 'Ошибка проверки VK Teams';
			app.notify(teamsStatus);
		} finally {
			testingTeams = false;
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
		qrOtpCode = '';
		qrOtpErr = '';
		qrOtpBusy = false;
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
		qrOtpCode = '';
		qrOtpErr = '';
		qrOtpBusy = false;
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

	async function handleQRConfirmed(acc?: AccountMeta) {
		stopQRPoll();
		qrStatus = 'confirmed';
		qrOtpErr = '';
		qrMessage = 'Вход в VK подтверждён';
		app.notify(
			acc
				? `VK ${acc.id} добавлен (${acc.status === 'ok' ? 'TURN OK' : acc.lastError || acc.status})`
				: 'Аккаунт VK добавлен'
		);
		await load();
		setTimeout(() => qrDlg?.close(), 700);
	}

	async function pollVKQR() {
		if (!qrSessionId) return;
		try {
			const res = await api.vkQRPoll(qrSessionId);
			if (res.status === 'pending') {
				qrStatus = 'pending';
				qrMessage = res.message || '';
			} else if (res.status === 'scanned') {
				qrStatus = 'scanned';
				qrMessage = res.message || '';
			} else if (res.status === 'need_otp') {
				const enteringOtp = qrStatus !== 'need_otp';
				qrStatus = 'need_otp';
				if (!qrOtpBusy) {
					qrMessage = res.message || 'Введите 6-значный код, который появился в приложении VK';
				}
				if (enteringOtp) {
					await tick();
					qrOtpInput?.focus();
				}
			} else if (res.status === 'confirmed') {
				await handleQRConfirmed(res.account);
			} else {
				stopQRPoll();
				qrStatus = (res.status as typeof qrStatus) || 'error';
				qrMessage = res.message || '';
			}
		} catch (err) {
			stopQRPoll();
			qrStatus = 'error';
			qrMessage = err instanceof APIError ? err.message : 'Ошибка опроса статуса VK';
		}
	}

	async function submitVKQROtp(e: SubmitEvent) {
		e.preventDefault();
		if (!qrSessionId || qrOtpBusy) return;
		const clean = qrOtpCode.replace(/\D/g, '');
		if (clean.length < 6) {
			qrOtpErr = 'Введите все 6 цифр кода из приложения VK';
			return;
		}
		qrOtpBusy = true;
		qrOtpErr = '';
		qrMessage = 'Проверка кода в VK…';
		try {
			const res = await api.vkQRValidate(qrSessionId, clean);
			if (res.status === 'confirmed') {
				await handleQRConfirmed(res.account);
				return;
			}
			if (res.status === 'ok') {
				qrMessage = res.message || 'Код принят — завершаем вход в VK…';
				void pollVKQR();
				return;
			}
			if (res.status === 'incorrect') {
				qrOtpErr = res.message || 'Неверный код — проверьте цифры в приложении VK';
				qrOtpCode = '';
				qrMessage = 'Введите 6-значный код, который появился в приложении VK';
				await tick();
				qrOtpInput?.focus();
				return;
			}
			stopQRPoll();
			qrStatus = res.status === 'expired' ? 'expired' : 'error';
			qrMessage = res.message || 'Не удалось подтвердить код';
		} catch (err) {
			qrOtpErr = err instanceof APIError ? err.message : 'Ошибка отправки кода в VK';
		} finally {
			qrOtpBusy = false;
		}
	}

	function mobileVKAppUrl(rawUrl: string): string {
		if (!rawUrl) return '';
		if (isIOSBrowser) {
			// Официальный формат VK ID для iOS: vk://id.vk.ru/code_auth?auth_code=...
			return rawUrl
				.replace(/^https?:\/\//i, 'vk://')
				.replace('qr.vk.', 'id.vk.')
				.replace('/ca?', '/code_auth?')
				.replace('?q=', '?auth_code=')
				.replace('&q=', '&auth_code=');
		}
		return rawUrl;
	}

	function closeVKQR() {
		stopQRPoll();
		qrDlg?.close();
	}

	onMount(() => {
		const ua = navigator.userAgent || '';
		isIOSBrowser = /iPhone|iPad|iPod/i.test(ua);
		isMobileBrowser = /Android|iPhone|iPad|iPod|Mobile/i.test(ua);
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
						: { id: pending.targetId, token: String(msg.token || ''), cookies: String(msg.cookies || '') };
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
	<div class="grid grid-cols-1 lg:grid-cols-2 gap-4">
		<div class="kl-card p-4 flex flex-col justify-between gap-3">
			<div class="flex items-start gap-3">
				<span class="kl-card-icon">
					<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
						<rect x="3" y="3" width="7" height="7" />
						<rect x="14" y="3" width="7" height="7" />
						<rect x="3" y="14" width="7" height="7" />
						<path d="M14 14h3v3h-3zM19 19h2v2h-2zM14 20h2" />
					</svg>
				</span>
				<div>
					<h2 class="text-[15.5px] font-semibold m-0">Вход в VK по QR-коду</h2>
					<p class="text-[13px] m-0 mt-1" style="color: var(--text-muted);">
						Официальная авторизация без расширений — токен шифруется в локальном хранилище роутера (<span class="mono">AES-256-GCM</span>).
					</p>
				</div>
			</div>
			<div class="flex items-center justify-between flex-wrap gap-2">
				<span class="kl-badge kl-badge-ok">Рекомендуется</span>
				<div class="flex items-center gap-2 flex-wrap">
					<button type="button" class="kl-btn kl-btn-primary kl-btn-sm" onclick={() => openVKQR()}>
						Войти в VK по QR
					</button>
					<button type="button" class="kl-btn kl-btn-sm" onclick={() => importDlg?.showModal()}>
						Импорт вручную
					</button>
				</div>
			</div>
		</div>

		<div class="kl-card p-4 flex flex-col justify-between gap-3">
			<div class="flex items-start gap-3">
				<span class="kl-card-icon indigo">
					<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
						<path d="M12 22s8-4 8-10V5l-8-3-8 3v7c0 6 8 10 8 10z" />
						<path d="M9 12l2 2 4-4" />
					</svg>
				</span>
				<div>
					<h2 class="text-[15.5px] font-semibold m-0">VK Teams (без аккаунта VK)</h2>
					<p class="text-[13px] m-0 mt-1" style="color: var(--text-muted);">
						Клиенты <span class="mono">qWDTT</span> и <span class="mono">MRTT</span> могут получать гостевые TURN-креды через VK Teams без добавления аккаунта.
					</p>
					{#if teamsStatus}
						<p class="text-[13px] m-0 mt-1 font-medium" style="color: var(--accent);">{teamsStatus}</p>
					{/if}
				</div>
			</div>
			<div class="flex items-center justify-between flex-wrap gap-2">
				<span class="kl-badge kl-badge-indigo">Zero-Account TURN</span>
				<button type="button" class="kl-btn kl-btn-sm" disabled={testingTeams} onclick={testTeams}>
					{testingTeams ? 'Проверка…' : 'Проверить VK Teams'}
				</button>
			</div>
		</div>
	</div>

	<div
		class="kl-card p-4 flex items-center justify-between flex-wrap gap-3"
		style={extVersion ? 'border-color: color-mix(in srgb, var(--ok) 40%, transparent);' : ''}
	>
		<div>
			<div class="font-semibold text-[13.5px]">
				{#if extVersion}
					Расширение keenloom подключено (v{extVersion})
				{:else}
					Расширение Chrome / Edge / Яндекс (для MAX и резервного входа в VK)
				{/if}
			</div>
			<div class="text-xs mt-0.5" style="color: var(--text-muted);">
				{#if extVersion}
					Вход в 1 клик из живой сессии браузера (поддерживает VK и MAX).
				{:else}
					Нужно для входа в MAX или если VK запросит капчу при QR-входе. Загружается через <span class="mono">chrome://extensions</span>.
				{/if}
			</div>
		</div>
		<div class="flex items-center gap-2 flex-wrap">
			{#if extVersion}
				<button type="button" class="kl-btn kl-btn-primary kl-btn-sm" onclick={() => startExtLogin('vk')} disabled={!!loginPending}>
					+ VK (расширение)
				</button>
				<button type="button" class="kl-btn kl-btn-primary kl-btn-sm" onclick={() => startExtLogin('max')} disabled={!!loginPending}>
					+ MAX (расширение)
				</button>
			{:else}
				<a class="kl-btn kl-btn-sm no-underline" href={extDownloadHref()} download="keenloom-login.zip">
					Скачать keenloom-login.zip
				</a>
			{/if}
		</div>
	</div>

	<div class="kl-card overflow-hidden">
		<div class="px-4 py-3.5 border-b flex items-center justify-between" style="border-color: var(--border);">
			<div>
				<h2 class="text-[14.5px] font-semibold m-0">Хранилище аккаунтов (Account Vault)</h2>
				<p class="text-xs m-0 mt-0.5" style="color: var(--text-muted);">Используется для Server-Binding на серверах и локального TURN Broker.</p>
			</div>
			<span class="kl-badge mono">{accounts.length} шт.</span>
		</div>

		{#if loading}
			<div class="p-6 text-xs" style="color: var(--text-muted);">Загрузка…</div>
		{:else if accounts.length === 0}
			<div class="p-6 text-xs" style="color: var(--text-muted);">
				Аккаунтов пока нет. Нажмите «Войти в VK по QR» сверху, используйте расширение для MAX или ручной импорт.
			</div>
		{:else}
			<div class="kl-table-wrap">
				<table class="kl-table">
					<thead>
						<tr>
							<th>Аккаунт</th>
							<th>Провайдер</th>
							<th>Статус сессии</th>
							<th style="text-align: right;">Действия</th>
						</tr>
					</thead>
					<tbody>
						{#each accounts as acc (acc.id)}
							<tr>
								<td>
									<div class="font-semibold">{acc.label} <span class="mono text-xs font-normal" style="color: var(--text-faint);">({acc.id})</span></div>
									{#if acc.lastError}
										<div class="text-xs mt-0.5" style="color: var(--err);">{acc.lastError}</div>
									{/if}
								</td>
								<td>
									<span class="kl-badge {acc.provider === 'vk' ? 'kl-badge-blue' : 'kl-badge-teal'}">
										{acc.provider.toUpperCase()}
									</span>
								</td>
								<td>
									<span
										class="kl-badge"
										class:kl-badge-ok={acc.status === 'ok'}
										class:kl-badge-err={acc.status === 'expired' || acc.status === 'error'}
										class:kl-badge-warn={acc.status === 'unchecked'}
									>
										<span class="w-1.5 h-1.5 rounded-full bg-current"></span>
										{acc.status === 'ok' ? 'TURN OK' : acc.status === 'expired' ? 'Истёк' : acc.status}
									</span>
								</td>
								<td>
									<div class="flex items-center justify-end gap-2 flex-wrap">
										<button
											type="button"
											class="kl-btn kl-btn-sm"
											disabled={checkingId === acc.id}
											onclick={() => checkOne(acc.id)}
										>
											{checkingId === acc.id ? 'Проверка…' : 'Проверить'}
										</button>
										{#if acc.provider === 'vk' && acc.status !== 'ok'}
											<button
												type="button"
												class="kl-btn kl-btn-primary kl-btn-sm"
												onclick={() => openVKQR(acc.id, acc.label)}
											>
												Обновить по QR
											</button>
										{:else if extVersion && acc.status !== 'ok'}
											<button
												type="button"
												class="kl-btn kl-btn-primary kl-btn-sm"
												onclick={() => startExtLogin(acc.provider, acc.id)}
											>
												Переавторизовать
											</button>
										{/if}
										<button
											type="button"
											class="kl-act-btn is-danger"
											title="Удалить аккаунт"
											aria-label="Удалить {acc.label}"
											onclick={() => removeOne(acc.id)}
										>
											<svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><polyline points="3 6 5 6 21 6" /><path d="M19 6l-1 14a2 2 0 0 1-2 2H8a2 2 0 0 1-2-2L5 6" /></svg>
										</button>
									</div>
								</td>
							</tr>
						{/each}
					</tbody>
				</table>
			</div>
		{/if}
	</div>
</div>

<dialog
	bind:this={qrDlg}
	closedby="any"
	onclose={stopQRPoll}
	aria-labelledby="qrTitle"
	class="kl-dialog"
	style="width: min(420px, calc(100vw - 24px));"
	onclick={(e) => { if (e.target === qrDlg) closeVKQR(); }}
>
	<div class="px-4 py-3 border-b flex items-center justify-between" style="border-color: var(--border);">
		<h2 id="qrTitle" class="text-[15px] font-bold m-0">Вход в VK по QR-коду</h2>
		<button type="button" class="kl-icon-btn" onclick={closeVKQR} aria-label="Закрыть">✕</button>
	</div>
	<div class="p-4 flex flex-col items-center gap-3 text-center">
		{#if !qrTargetId}
			<div class="w-full flex flex-col gap-1 text-left">
				<label for="qrLabelInput" class="text-xs font-semibold">Метка аккаунта (опционально)</label>
				<input id="qrLabelInput" class="kl-input" type="text" placeholder="Например: Основной VK" bind:value={qrLabel} />
			</div>
		{/if}

		{#if qrStatus === 'need_otp'}
			<form onsubmit={submitVKQROtp} class="w-full flex flex-col gap-3 text-left">
				<div class="flex flex-col gap-1.5">
					<label for="qrOtpInput" class="text-[13.5px] font-semibold">Код подтверждения с телефона</label>
					<p id="qrOtpHint" class="text-[12.5px] m-0" style="color: var(--text-muted);">
						Введите 6-значный код, который отобразился в приложении VK после сканирования QR-кода.
					</p>
					<input
						bind:this={qrOtpInput}
						id="qrOtpInput"
						name="otp"
						type="text"
						inputmode="numeric"
						autocomplete="one-time-code"
						pattern={'\\d{6}'}
						maxlength="6"
						placeholder="000000"
						aria-describedby="qrOtpHint"
						required
						disabled={qrOtpBusy}
						class="kl-input mono text-center"
						style="font-size: 1.35rem; letter-spacing: 0.35em; min-height: 48px; padding-left: 1rem;"
						value={qrOtpCode}
						oninput={(e) => {
							qrOtpCode = (e.currentTarget as HTMLInputElement).value.replace(/\D/g, '').slice(0, 6);
							if (qrOtpErr) qrOtpErr = '';
						}}
					/>
				</div>
				{#if qrOtpErr}
					<div class="text-[12.5px] px-3 py-2 rounded-md" style="background: var(--err-soft); color: var(--err);">
						{qrOtpErr}
					</div>
				{/if}
				<button
					type="submit"
					class="kl-btn kl-btn-primary w-full"
					disabled={qrOtpBusy || qrOtpCode.replace(/\D/g, '').length < 6}
				>
					{qrOtpBusy ? 'Проверка кода…' : 'Подтвердить вход'}
				</button>
			</form>
		{:else if qrDataUrl}
			<div class="p-3 rounded-lg bg-white border" style="border-color: var(--border);">
				<img src={qrDataUrl} alt="VK QR код для входа" class="w-56 h-56 block" />
			</div>
		{:else if qrStatus === 'loading'}
			<div class="w-56 h-56 rounded-lg border flex items-center justify-center text-xs" style="border-color: var(--border); color: var(--text-muted);">
				Загрузка QR…
			</div>
		{/if}

		<div
			class="text-[12.5px] px-3 py-2 rounded-md w-full"
			style="
				background: {qrStatus === 'confirmed' ? 'var(--ok-soft)' : qrStatus === 'scanned' || qrStatus === 'need_otp' ? 'var(--accent-soft)' : qrStatus === 'error' || qrStatus === 'declined' || qrStatus === 'expired' ? 'var(--err-soft)' : 'var(--surface-2)'};
				color: {qrStatus === 'confirmed' ? 'var(--ok)' : qrStatus === 'scanned' || qrStatus === 'need_otp' ? 'var(--accent)' : qrStatus === 'error' || qrStatus === 'declined' || qrStatus === 'expired' ? 'var(--err)' : 'var(--text)'};
			"
		>
			{qrMessage || 'Ожидание…'}
		</div>

		{#if qrAuthUrl && (qrStatus === 'pending' || qrStatus === 'scanned')}
			{#if isMobileBrowser}
				<a
					href={mobileVKAppUrl(qrAuthUrl)}
					target={isIOSBrowser ? undefined : '_blank'}
					rel={isIOSBrowser ? undefined : 'noopener noreferrer'}
					class="kl-btn kl-btn-primary kl-btn-sm no-underline"
				>
					Открыть в приложении VK
				</a>
			{:else}
				<p class="text-[12px] m-0" style="color: var(--text-muted);">
					Отсканируйте код камерой смартфона или сканером внутри приложения VK.
				</p>
			{/if}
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
	closedby="any"
	aria-labelledby="impTitle"
	class="kl-dialog"
	onclick={(e) => { if (e.target === importDlg) importDlg?.close(); }}
>
	<div class="px-4 py-3 border-b flex items-center justify-between" style="border-color: var(--border);">
		<h2 id="impTitle" class="text-[15px] font-bold m-0">Ручной импорт VK / MAX</h2>
		<button type="button" class="kl-icon-btn" onclick={() => importDlg?.close()} aria-label="Закрыть">✕</button>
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
