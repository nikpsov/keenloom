<script lang="ts">
	import { onMount } from 'svelte';
	import { api, type AccountMeta } from '$lib/api';
	import { app } from '$lib/app.svelte';
	import { ui } from '$lib/ui.svelte';
	import { vkTurn } from '$lib/vkturn.svelte';
	import Icon from '$lib/components/ui/Icon.svelte';
	import MoreMenu from '$lib/components/ui/MoreMenu.svelte';
	import StatusBadge from '$lib/components/ui/StatusBadge.svelte';
	import AccountImportModal from '$lib/features/vkturn/AccountImportModal.svelte';
	import VkQrModal from '$lib/features/vkturn/VkQrModal.svelte';
	import { parseExtensionMessage } from '$lib/features/vkturn/helpers';
	import { getErrorMessage } from '$lib/utils/errors';

	const accounts = $derived(vkTurn.accounts);
	const loading = $derived(!vkTurn.loaded && vkTurn.loading);

	let extVersion = $state<string | null>(null);
	let loginPending = $state<{ provider: 'vk' | 'max'; nonce: string; targetId?: string } | null>(null);
	let checkingId = $state<string | null>(null);
	let testingTeams = $state(false);
	let teamsStatus = $state('');

	let qrOpen = $state(false);
	let qrTargetId = $state<string | undefined>(undefined);
	let qrInitialLabel = $state('');
	let importOpen = $state(false);

	async function load() {
		await vkTurn.refreshAccounts();
	}

	async function testTeams() {
		testingTeams = true;
		teamsStatus = '';
		try {
			const res = await api.testVKTeams();
			teamsStatus = res.ok ? 'VK Teams доступен' : res.error || 'VK Teams недоступен';
			app.notify(teamsStatus, res.ok ? 'success' : 'warn');
		} catch (e) {
			teamsStatus = getErrorMessage(e, 'Ошибка проверки VK Teams');
			app.notifyError(teamsStatus);
		} finally {
			testingTeams = false;
		}
	}

	function openVKQR(targetId?: string, initialLabel = '') {
		qrTargetId = targetId;
		qrInitialLabel = initialLabel;
		qrOpen = true;
	}

	function startExtLogin(provider: 'vk' | 'max', targetId?: string) {
		const nonce = `${Date.now()}-${Math.random().toString(36).slice(2, 8)}`;
		loginPending = { provider, nonce, targetId };
		window.postMessage({ source: 'keenloom-panel', type: 'login', provider, nonce }, location.origin);
	}

	async function checkOne(id: string) {
		checkingId = id;
		try {
			const res = await api.checkAccount(id);
			app.notify(res.ok ? `${id}: TURN получен` : `${id}: ${res.error}`, res.ok ? 'success' : 'error');
			await load();
		} catch (err) {
			app.notifyError(getErrorMessage(err, 'Ошибка проверки'));
		} finally {
			checkingId = null;
		}
	}

	async function removeOne(acc: AccountMeta) {
		const affected = vkTurn.instances.filter(item => item.accountIds?.includes(acc.id)).map(item => item.name);
		const warning = affected.length
			? ' Эти подключения могут перестать работать — ' + affected.join(', ') + '.'
			: '';
		const ok = await ui.confirm({
			title: 'Удалить аккаунт?',
			message: `Аккаунт «${acc.label}» (${acc.id}) будет удалён с роутера.${warning}`,
			confirmLabel: 'Удалить',
			danger: true
		});
		if (!ok) return;
		try {
			await api.deleteAccount(acc.id);
			app.notify(`Аккаунт ${acc.id} удалён`);
			await load();
		} catch (err) {
			app.notifyError(getErrorMessage(err, 'Ошибка удаления'));
		}
	}

	function extDownloadHref(): string {
		if (typeof location === 'undefined') return '/api/modules/vk-turn/extension/download';
		return `/api/modules/vk-turn/extension/download?origin=${encodeURIComponent(location.origin)}`;
	}

	function statusVariant(status: AccountMeta['status']): 'ok' | 'err' | 'warn' {
		if (status === 'ok') return 'ok';
		if (status === 'expired' || status === 'error') return 'err';
		return 'warn';
	}

	function statusLabel(status: AccountMeta['status']): string {
		if (status === 'ok') return 'TURN OK';
		if (status === 'expired') return 'Истёк';
		return status;
	}

	onMount(() => {
		void vkTurn.ensureLoaded();

		const onMsg = async (event: MessageEvent) => {
			if (event.source !== window) return;
			const msg = parseExtensionMessage(event.data);
			if (!msg) return;

			if (msg.type === 'pong') {
				extVersion = msg.version || '1.0';
				return;
			}

			if (msg.type === 'result' && loginPending && msg.nonce === loginPending.nonce) {
				const pending = loginPending;
				loginPending = null;
				if (msg.error) {
					if (msg.error !== 'cancelled') app.notifyError(msg.error);
					return;
				}
				try {
					const payload = msg.record
						? { id: pending.targetId, record: msg.record }
						: { id: pending.targetId, token: msg.token || '', cookies: msg.cookies || '' };
					const saved = await api.importAccount(payload);
					app.notify(
						`Аккаунт ${saved.id} сохранён (${saved.status === 'ok' ? 'TURN OK' : saved.lastError || saved.status})`,
						saved.status === 'ok' ? 'success' : 'warn'
					);
					await load();
				} catch (err) {
					app.notifyError(getErrorMessage(err, 'Ошибка импорта аккаунта'));
				}
			}
		};

		window.addEventListener('message', onMsg);
		window.postMessage({ source: 'keenloom-panel', type: 'ping' }, location.origin);
		return () => window.removeEventListener('message', onMsg);
	});
</script>

<div class="flex flex-col gap-4">
	<div class="grid grid-cols-1 lg:grid-cols-2 gap-4">
		<div class="kl-card p-4 flex flex-col justify-between gap-3">
			<div class="flex items-start justify-between gap-3">
				<div class="flex items-start gap-3">
					<span class="kl-card-icon">
						<Icon name="qr" size={16} />
					</span>
					<div>
						<h2 class="text-[16px] font-semibold m-0">Вход в VK по QR-коду</h2>
						<p class="text-[13px] m-0 mt-1 text-muted">
							Быстрый вход без расширений — данные хранятся на роутере в зашифрованном виде.
						</p>
					</div>
				</div>
				<span class="kl-badge kl-badge-ok">Рекомендуется</span>
			</div>
			<div class="flex items-center justify-end flex-wrap gap-2">
				<button type="button" class="kl-btn kl-btn-primary kl-btn-sm" onclick={() => openVKQR()}>
					Войти в VK по QR
				</button>
				<button type="button" class="kl-btn kl-btn-sm" onclick={() => (importOpen = true)}>
					Импорт вручную
				</button>
			</div>
		</div>

		<div class="kl-card p-4 flex flex-col justify-between gap-3">
			<div class="flex items-start gap-3">
				<span class="kl-card-icon indigo">
					<Icon name="shield" size={16} />
				</span>
				<div>
					<h2 class="text-[16px] font-semibold m-0">VK Teams (без аккаунта VK)</h2>
					<p class="text-[13px] m-0 mt-1 text-muted">
						Позволяет туннелям работать через гостевой звонок VK Teams без входа в аккаунт VK.
					</p>
					{#if teamsStatus}
						<p class="text-[13px] m-0 mt-1 font-medium text-accent">{teamsStatus}</p>
					{/if}
				</div>
			</div>
			<div class="flex items-center justify-end flex-wrap gap-2">
				<button type="button" class="kl-btn kl-btn-sm" disabled={testingTeams} onclick={() => void testTeams()}>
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
			<div class="font-semibold text-[16px]">
				{#if extVersion}
					Расширение keenloom подключено (v{extVersion})
				{:else}
					Расширение Chrome / Edge / Яндекс (для MAX и резервного входа в VK)
				{/if}
			</div>
			<div class="text-[13px] mt-0.5 text-muted">
				{#if extVersion}
					Вход в 1 клик из живой сессии браузера (поддерживает VK и MAX).
				{:else}
					Нужно для входа в MAX или если VK запросит капчу при QR-входе. Устанавливается в браузер (режим разработчика).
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
		<div class="px-4 py-3.5 border-b border-border flex items-center justify-between">
			<div>
				<h2 class="text-[16px] font-semibold m-0">Сохранённые аккаунты</h2>
				<p class="text-[13px] m-0 mt-0.5 text-muted">Используются для работы ваших серверов и подключения к чужим.</p>
			</div>
			<span class="kl-badge mono">{accounts.length} шт.</span>
		</div>

		{#if loading}
			<div class="p-6 text-[13px] text-muted">Загрузка…</div>
		{:else if accounts.length === 0}
			<div class="p-6 text-[13px] text-muted">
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
							<th class="text-right">Действия</th>
						</tr>
					</thead>
					<tbody>
						{#each accounts as acc (acc.id)}
							<tr>
								<td>
									<div class="font-semibold">
										{acc.label} <span class="mono text-xs font-normal text-faint">({acc.id})</span>
									</div>
									{#if acc.lastError}
										<div class="text-xs mt-0.5 text-err">{acc.lastError}</div>
									{/if}
								</td>
								<td>
									<span class="kl-badge {acc.provider === 'vk' ? 'kl-badge-blue' : 'kl-badge-teal'}">
										{acc.provider.toUpperCase()}
									</span>
								</td>
								<td>
									<StatusBadge text={statusLabel(acc.status)} variant={statusVariant(acc.status)} />
								</td>
								<td>
									<div class="flex items-center justify-end gap-2 flex-wrap">
										<button
											type="button"
											class="kl-btn kl-btn-sm"
											disabled={checkingId === acc.id}
											onclick={() => void checkOne(acc.id)}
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
										<MoreMenu label="Ещё действия {acc.label}">
											{#snippet children(close: () => void)}
												<button
													type="button"
													class="kl-more-menu-item is-danger"
													onclick={() => {
														close();
														void removeOne(acc);
													}}
												>
													Удалить аккаунт
												</button>
											{/snippet}
										</MoreMenu>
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

<VkQrModal bind:open={qrOpen} targetId={qrTargetId} initialLabel={qrInitialLabel} onSuccess={load} />
<AccountImportModal bind:open={importOpen} onSuccess={load} />
