<script lang="ts">
	import { onDestroy, onMount } from 'svelte';
	import { api, type InstanceView, type ServerPresence, type ServerUser } from '$lib/api';
	import { app } from '$lib/app.svelte';
	import { ui } from '$lib/ui.svelte';
	import { vkTurn } from '$lib/vkturn.svelte';
	import CopyButton from '$lib/components/ui/CopyButton.svelte';
	import Icon from '$lib/components/ui/Icon.svelte';
	import LiveLogModal from '$lib/components/ui/LiveLogModal.svelte';
	import ListState from '$lib/components/patterns/ListState.svelte';
	import MoreMenu from '$lib/components/ui/MoreMenu.svelte';
	import ServerFormModal from '$lib/features/vkturn/ServerFormModal.svelte';
	import ServerUserModal from '$lib/features/vkturn/ServerUserModal.svelte';
	import UserLinkModal, { type UserLinkModalData } from '$lib/features/vkturn/UserLinkModal.svelte';
	import { restartAction, isCoreInstalled, normalizeQwdttMode, qwdttModeLabel } from '$lib/features/vkturn/helpers';
	import { createPoller } from '$lib/utils/async';
	import { getErrorMessage } from '$lib/utils/errors';
	import { formatBytes } from '$lib/utils/format';

	const servers = $derived(vkTurn.servers);
	const accounts = $derived(vkTurn.accounts);
	const policies = $derived(vkTurn.policies);
	const loading = $derived(!vkTurn.loaded && vkTurn.loading);

	const policyMap = $derived(new Map(policies.map((p) => [p.id, p.description?.trim() || p.id])));
	const accountMap = $derived(new Map(accounts.map((a) => [a.id, a.label || a.id])));

	import { expandedList } from '$lib/expanded.svelte';
	const expandedServers = expandedList('vk-servers');
	$effect(() => {
		if (vkTurn.loaded) expandedServers.retain(new Set(servers.map(s => s.id)));
	});
	let presence = $state<Record<string, ServerPresence>>({});
	let rotatingUserId = $state('');

	// Состояние модалок (логика форм полностью инкапсулирована внутри компонентов модалок)
	let serverModalOpen = $state(false);
	let editingServer = $state<InstanceView | null>(null);

	let userModalOpen = $state(false);
	let userModalServer = $state<InstanceView | null>(null);
	let editingUser = $state<ServerUser | null>(null);

	let linkModalOpen = $state(false);
	let linkModalData = $state<UserLinkModalData | null>(null);

	let logOpen = $state(false);
	let logServerId = $state('');

	const logServer = $derived(servers.find((s) => s.id === logServerId) ?? null);
	const upServers = $derived(servers.filter((s) => s.runtime.state === 'up').length);
	const totalUsers = $derived(servers.reduce((acc, s) => acc + (s.users?.length ?? 0), 0));
	const primaryHost = $derived(
		servers.map((s) => String(s.config?.externalHost ?? '')).find((h) => h.trim() !== '') || '—'
	);

	async function load() {
		await vkTurn.refreshInstances();
	}

	async function refreshPresence() {
		if (!servers.some((s) => s.runtime.state === 'up')) {
			if (Object.keys(presence).length > 0) presence = {};
			return;
		}
		try {
			presence = await api.serversPresence();
		} catch {
			// сохраняем последний снимок при временной ошибке сети
		}
	}

	const presencePoller = createPoller(refreshPresence, 5000);

	function openAddServer() {
		editingServer = null;
		serverModalOpen = true;
	}

	function openEditServer(s: InstanceView) {
		editingServer = s;
		serverModalOpen = true;
	}

	function openAddUser(s: InstanceView) {
		userModalServer = s;
		editingUser = null;
		userModalOpen = true;
	}

	function openEditUser(s: InstanceView, u: ServerUser) {
		userModalServer = s;
		editingUser = u;
		userModalOpen = true;
	}

	function openLogs(s: InstanceView) {
		logServerId = s.id;
		logOpen = true;
	}

	function openLinkData(title: string, engine: string, res: { link: string; qrDataUrl?: string; iosLink?: string; iosQrDataUrl?: string; iosLinkLabel?: string }) {
		linkModalData = {
			title,
			primaryLabel: engine === 'qwdtt' ? 'qWDTT' : 'MRTT',
			link: res.link,
			qrDataUrl: res.qrDataUrl ?? '',
			iosLink: res.iosLink ?? '',
			iosLinkLabel: res.iosLinkLabel || 'WDTT',
			iosQrDataUrl: res.iosQrDataUrl ?? ''
		};
		linkModalOpen = true;
	}

	async function toggleStartStop(s: InstanceView) {
		try {
			if (s.enabled) await api.stopInstance(s.id);
			else await api.startInstance(s.id);
			await load();
		} catch (e) {
			app.notifyError(getErrorMessage(e, 'Ошибка управления сервером'));
			await load();
		}
	}

	async function restartServer(s: InstanceView) {
		try {
			await api.restartInstance(s.id);
			await load();
		} catch (e) {
			app.notifyError(getErrorMessage(e, 'Ошибка перезапуска сервера'));
			await load();
		}
	}

	async function deleteServer(s: InstanceView) {
		const ok = await ui.confirm({
			title: 'Удалить сервер?',
			message: `Сервер «${s.name}» и все его пользователи будут удалены.`,
			confirmLabel: 'Удалить',
			danger: true
		});
		if (!ok) return;
		try {
			await api.deleteInstance(s.id);
			app.notify(`Сервер «${s.name}» удалён`);
			await load();
		} catch (e) {
			app.notifyError(getErrorMessage(e, 'Ошибка удаления сервера'));
		}
	}

	async function toggleUserEnabled(srv: InstanceView, u: ServerUser) {
		const activeOthers = (srv.users ?? []).filter((x) => x.id !== u.id && x.enabled).length;
		try {
			await api.updateServerUser(srv.id, u.id, { enabled: !u.enabled });
			if (u.enabled && srv.enabled && activeOthers === 0) {
				app.notify(`Сервер «${srv.name}» остановлен: отключён последний активный пользователь`, 'warn');
			} else {
				app.notify(u.enabled ? `Пользователь «${u.name}» отключён` : `Пользователь «${u.name}» включён`);
			}
			await load();
		} catch (e) {
			app.notifyError(getErrorMessage(e, 'Ошибка переключения пользователя'));
			await load();
		}
	}

	async function rotateUserKey(srv: InstanceView, u: ServerUser) {
		const ok = await ui.confirm({
			title: 'Перевыпустить ключ?',
			message: `Перевыпустить ключ для «${u.name}»?\nСтарая ссылка и QR-код перестанут работать.`,
			confirmLabel: 'Перевыпустить',
			danger: true
		});
		if (!ok) return;
		rotatingUserId = u.id;
		try {
			const res = await api.rotateServerUserKey(srv.id, u.id);
			app.notify(`Ключ для «${u.name}» перевыпущен`, 'success');
			await load();
			if (res.link) {
				openLinkData(`${srv.name} · ${u.name} (новый ключ)`, srv.engine, {
					link: res.link,
					qrDataUrl: res.qrDataUrl,
					iosLink: res.iosLink,
					iosQrDataUrl: res.iosQrDataUrl,
					iosLinkLabel: res.iosLinkLabel
				});
			}
		} catch (e) {
			app.notifyError(getErrorMessage(e, 'Ошибка перевыпуска ключа'));
		} finally {
			rotatingUserId = '';
		}
	}

	async function deleteUser(srv: InstanceView, u: ServerUser) {
		const ok = await ui.confirm({
			title: 'Удалить пользователя?',
			message: `Пользователь «${u.name}» потеряет доступ к серверу «${srv.name}».`,
			confirmLabel: 'Удалить',
			danger: true
		});
		if (!ok) return;
		try {
			await api.deleteServerUser(srv.id, u.id);
			app.notify(`Пользователь «${u.name}» удалён`);
			await load();
		} catch (e) {
			app.notifyError(getErrorMessage(e, 'Ошибка удаления пользователя'));
		}
	}

	async function showUserLink(srv: InstanceView, u: ServerUser) {
		try {
			const res = await api.serverUserLink(srv.id, u.id);
			openLinkData(`${srv.name} · ${u.name}`, srv.engine, res);
		} catch (e) {
			app.notifyError(getErrorMessage(e, 'Ошибка генерации ссылки'));
		}
	}

	onMount(() => {
		void vkTurn.ensureLoaded().then(() => {
			if (presencePoller.active && document.visibilityState === 'visible') void presencePoller.trigger();
		});
		presencePoller.start();

		const onVis = () => {
			if (document.visibilityState === 'visible') {
				void presencePoller.trigger();
			}
		};
		document.addEventListener('visibilitychange', onVis);
		return () => {
			document.removeEventListener('visibilitychange', onVis);
			presencePoller.stop();
		};
	});

	onDestroy(() => {
		presencePoller.stop();
	});
</script>

<div class="flex flex-col gap-4">
	<div class="kl-toolbar-c">
		<div class="kl-summary-chips kl-summary-strip">
			<span class="kl-summary-chip">
				<span class="kl-status-dot" class:up={upServers > 0}></span>
				<span>Работают</span>
				<strong class="tabular">{upServers} из {servers.length}</strong>
			</span>
			<span class="kl-summary-chip">
				<span>Пользователей</span>
				<strong class="tabular">{totalUsers}</strong>
			</span>
			{#if primaryHost && primaryHost !== '—'}
				<span class="kl-summary-chip">
					<span>Внешний хост</span>
					<CopyButton value={primaryHost} sensitive class="font-semibold" />
				</span>
			{/if}
		</div>
		<button type="button" class="kl-btn kl-btn-primary" onclick={openAddServer}>
			+ Создать сервер
		</button>
	</div>

	{#if loading || servers.length === 0}
		<ListState {loading}>
			Серверов пока нет. Создайте сервер на роутере и поделитесь ссылкой или QR-кодом с другими устройствами.
		</ListState>
	{:else}
		{#each servers as s (s.id)}
			{#snippet serverActions(close: () => void)}
				<button
					type="button"
					class="kl-more-menu-item is-danger"
					onclick={() => {
						close();
						void deleteServer(s);
					}}
				>
					Удалить сервер
				</button>
			{/snippet}
			{@const dtlsPort = Number(s.config?.udpPort ?? 56000)}
			{@const qMode = normalizeQwdttMode(s.config?.mode)}
			{@const directPort =
				typeof s.config?.directPort === 'number' && s.config.directPort < 0
					? 0
					: Number(s.config?.directPort || dtlsPort + 2)}
			{@const rawPort = Number(s.config?.rawPort || dtlsPort + 3)}
			{@const coreReady = isCoreInstalled(s.engine, 'server')}
			{@const restart = restartAction(s.enabled, coreReady, s.engine)}
			{@const srvPres = s.runtime.state === 'up' ? presence[s.id] : undefined}
			{@const extHost = String(s.config?.externalHost ?? '').trim()}
			{@const srvSubnet = String(s.config?.subnet ?? '').trim()}
			{@const portsLabel =
				s.engine === 'qwdtt'
					? qMode === 'dual'
						? `:${dtlsPort}${directPort > 0 ? ` / :${directPort}` : ''} / :${rawPort}`
						: qMode === 'wg'
							? `:${dtlsPort}${directPort > 0 ? ` / :${directPort}` : ''}`
							: `:${dtlsPort} / :${rawPort}`
					: `:${dtlsPort}${Number(s.config?.bindPort ?? dtlsPort) !== dtlsPort ? ` / :${s.config?.bindPort}` : ''}`}
			{@const policyId = String(s.config?.routingPolicy ?? '')}
			{@const policyText = `${s.config?.accessMode === 'internet' ? 'Только интернет' : 'Полный доступ'}${policyId ? ` · Политика «${policyMap.get(policyId) ?? policyId}»` : ''}`}
			{@const exp = expandedServers.has(s.id)}

			<article class="kl-card">
				<div class="px-4 py-3 flex flex-col md:flex-row md:items-center justify-between gap-2.5 md:gap-4">
					<div class="space-y-1 min-w-0">
						<div class="flex items-start justify-between gap-2">
							<div class="flex flex-wrap items-center gap-2 min-w-0">
								<span
									class="kl-status-dot"
									class:up={s.runtime.state === 'up'}
									class:err={s.runtime.state === 'error'}
									class:warn={s.runtime.state === 'starting'}
									title={s.runtime.state}
								></span>
								<h2 class="text-[15px] font-semibold m-0 leading-none truncate">{s.name}</h2>
								<span class="kl-badge">{s.engine === 'qwdtt' ? `qWDTT · ${qwdttModeLabel(qMode)}` : 'MRTT'}</span>
							</div>
							<input
								type="checkbox"
								switch
								class="kl-hub-only-mobile"
								checked={s.enabled}
								disabled={!coreReady && !s.enabled}
								onchange={() => void toggleStartStop(s)}
								aria-label="Переключить {s.name}"
							/>
						</div>

						<div class="pl-4 flex flex-wrap items-center gap-x-2 gap-y-0.5 text-[12px] text-faint">
							{#if extHost && extHost !== primaryHost}
								<CopyButton value={extHost} sensitive />
								<span aria-hidden="true">·</span>
							{/if}
							{#if srvSubnet}
								<span>Подсеть: <CopyButton value={srvSubnet} /></span>
								<span aria-hidden="true">·</span>
							{/if}
							<span>Порты: <span class="tabular text-text">{portsLabel}</span></span>
							<span aria-hidden="true">·</span>
							<span class="text-muted">{policyText}</span>
							{#if s.accountIds?.length}
								<span aria-hidden="true">·</span>
								<span>{s.accountIds.map((id) => accountMap.get(id) ?? id).join(', ')}</span>
							{/if}
						</div>
					</div>

					<!-- Desktop header actions -->
					<div class="kl-hub-only-desktop flex items-center gap-0.5 shrink-0">
						<button type="button" class="kl-icon-btn" title="Лог" aria-label="Логи {s.name}" onclick={() => openLogs(s)}>
							<Icon name="terminal" size={15} />
						</button>
						<button
							type="button"
							class="kl-icon-btn"
							{...restart}
							aria-label="Перезапустить {s.name}"
							onclick={() => void restartServer(s)}
						>
							<Icon name="refresh" size={15} />
						</button>
						<button type="button" class="kl-icon-btn" title="Изменить" aria-label="Изменить {s.name}" onclick={() => openEditServer(s)}>
							<Icon name="edit" size={15} />
						</button>
						<MoreMenu label="Ещё действия {s.name}" children={serverActions} />
						<input
							type="checkbox"
							switch
							class="ml-1.5"
							checked={s.enabled}
							disabled={!coreReady && !s.enabled}
							title={!coreReady && !s.enabled ? `Ядро ${s.engine.toUpperCase()} не установлено — установите в «Настройки → Компоненты»` : `Переключить ${s.name}`}
							onchange={() => void toggleStartStop(s)}
							aria-label="Переключить {s.name}"
						/>
					</div>

					<!-- Mobile header actions -->
					<div class="kl-hub-only-mobile kl-mob-actions">
						<button type="button" class="kl-btn kl-btn-sm flex-1" onclick={() => openLogs(s)}>
							<Icon name="terminal" size={14} />
							Лог
						</button>
						<button type="button" class="kl-btn kl-btn-sm flex-1" onclick={() => openEditServer(s)}>
							<Icon name="edit" size={14} />
							Изменить
						</button>
						<button
							type="button"
							class="kl-btn kl-btn-sm kl-btn-icon-only"
							{...restart}
							aria-label="Перезапустить {s.name}"
							onclick={() => void restartServer(s)}
						>
							<Icon name="refresh" size={14} />
						</button>
						<MoreMenu label="Ещё действия {s.name}" buttonClass="kl-btn kl-btn-sm kl-btn-icon-only" children={serverActions} />
					</div>
				</div>

				{#if !coreReady}
					<div class="px-4 py-2 border-t border-border bg-warn-soft text-warn text-[12.5px] flex items-center justify-between gap-2 flex-wrap">
						<span>Сервер <strong class="uppercase">{s.engine}</strong> не установлен — запуск сервера недоступен.</span>
						<a href="/settings?tab=components" class="underline font-semibold text-warn">Установить в Компонентах →</a>
					</div>
				{/if}

				{#if s.runtime.lastError}
					<div class="px-4 py-2 text-[12.5px] border-t border-border bg-err-soft text-err">
						Ошибка: {s.runtime.lastError}
					</div>
				{/if}

				<div class="kl-acc-wrap">
					<button
						type="button"
						class="kl-acc-bar"
						aria-expanded={exp}
						onclick={() => expandedServers.toggle(s.id)}
					>
						<span class="inline-flex items-center gap-2 font-medium flex-wrap">
							<span class="inline-flex transition-transform duration-150" style="transform: rotate({exp ? '0' : '-90'}deg);">
								<Icon name="chevron-down" size={13} />
							</span>
							<span>Пользователи ({s.users?.length ?? 0})</span>
							{#if srvPres?.supported && srvPres.onlineUsers > 0}
								<span class="text-ok">· {srvPres.onlineUsers} в сети</span>
							{/if}
						</span>
					</button>
					<div class="pr-4 py-1.5 shrink-0">
						<button type="button" class="kl-btn kl-btn-sm" onclick={() => openAddUser(s)}>
							+ Пользователь
						</button>
					</div>
				</div>

				{#if exp}
					{#if s.users && s.users.length > 0}
						<div class="kl-col-head-bar kl-cols-vk-users">
							<div>Пользователь</div>
							<div class="text-center">Потоки и трафик</div>
							<div class="text-right">Управление</div>
						</div>

						{#each s.users as u (u.id)}
							{#snippet userActions(close: () => void)}
								<button
									type="button"
									class="kl-more-menu-item"
									disabled={rotatingUserId === u.id}
									onclick={() => {
										close();
										void rotateUserKey(s, u);
									}}
								>
									Перевыпустить ключ
								</button>
								<button
									type="button"
									class="kl-more-menu-item is-danger"
									onclick={() => {
										close();
										void deleteUser(s, u);
									}}
								>
									Удалить
								</button>
							{/snippet}
							{@const up = srvPres?.supported ? srvPres.users?.[u.id] : undefined}
							{@const uOnline = Boolean(srvPres?.supported && u.enabled && up?.online)}
							{@const hasUserTraffic = Boolean(up && (up.downBytes > 0 || up.upBytes > 0))}

							<div class="kl-entity-row kl-cols-vk-users">
								<div class="flex items-start justify-between gap-2 min-w-0">
									<div class="space-y-0.5 min-w-0">
										<div class="flex items-center gap-2">
											<span
												class="kl-status-dot"
												class:up={uOnline}
												title={uOnline ? `В сети (устройств: ${up?.activeDevices ?? 1})` : !u.enabled ? 'Отключён' : 'Не в сети'}
											></span>
											<strong
												class="text-[14px] font-semibold truncate"
												class:opacity-45={!u.enabled}
												class:line-through={!u.enabled}
											>
												{u.name}
											</strong>
											<span class="kl-hub-only-mobile text-[12px] {uOnline ? 'text-ok' : 'text-faint'}">
												{uOnline ? 'В сети' : !u.enabled ? 'Отключён' : 'Не в сети'}
											</span>
										</div>
										<div class="kl-hub-only-mobile pl-4 text-[12px] tabular text-muted">
											{u.maxWorkers} пот.{hasUserTraffic && up ? ` · ↓ ${formatBytes(up.downBytes)} · ↑ ${formatBytes(up.upBytes)}` : ''}
										</div>
									</div>
									<input
										type="checkbox"
										switch
										class="kl-hub-only-mobile"
										checked={u.enabled}
										onchange={() => void toggleUserEnabled(s, u)}
										aria-label="Переключить {u.name}"
									/>
								</div>

								<div class="kl-hub-only-desktop text-[12px] text-center space-y-0.5">
									<div class="tabular {uOnline ? 'text-text' : 'text-faint'}">{u.maxWorkers} пот.</div>
									{#if hasUserTraffic && up}
										<div class="tabular text-faint">↓ {formatBytes(up.downBytes)} · ↑ {formatBytes(up.upBytes)}</div>
									{/if}
								</div>

								<!-- Desktop user actions -->
								<div class="kl-hub-only-desktop flex items-center gap-0.5 justify-end">
									<button type="button" class="kl-icon-btn" title="QR-код и ссылка" aria-label="QR-код и ссылка {u.name}" onclick={() => void showUserLink(s, u)}>
										<Icon name="qr" size={15} />
									</button>
									<button type="button" class="kl-icon-btn" title="Изменить" aria-label="Изменить {u.name}" onclick={() => openEditUser(s, u)}>
										<Icon name="edit" size={15} />
									</button>
									<MoreMenu label="Ещё действия {u.name}" children={userActions} />
									<input
										type="checkbox"
										switch
										class="ml-1.5"
										checked={u.enabled}
										title={u.enabled ? `Отключить ${u.name}` : `Включить ${u.name}`}
										onchange={() => void toggleUserEnabled(s, u)}
										aria-label="Переключить {u.name}"
									/>
								</div>

								<!-- Mobile user actions -->
								<div class="kl-hub-only-mobile kl-mob-actions">
									<button type="button" class="kl-btn kl-btn-sm flex-1" onclick={() => void showUserLink(s, u)}>
										<Icon name="qr" size={14} />
										QR / Ссылка
									</button>
									<button type="button" class="kl-btn kl-btn-sm flex-1" onclick={() => openEditUser(s, u)}>
										<Icon name="edit" size={14} />
										Изменить
									</button>
									<MoreMenu label="Ещё действия {u.name}" buttonClass="kl-btn kl-btn-sm kl-btn-icon-only" children={userActions} />
								</div>
							</div>
						{/each}
					{:else}
						<div class="text-[12.5px] px-4 py-3 border-t border-border text-muted">
							Пользователей пока нет — нажмите «+ Пользователь».
						</div>
					{/if}
				{/if}
			</article>
		{/each}
	{/if}
</div>

<ServerFormModal bind:open={serverModalOpen} server={editingServer} {accounts} {policies} onSaved={load} />
<ServerUserModal bind:open={userModalOpen} server={userModalServer} user={editingUser} onSaved={load} />
<UserLinkModal bind:open={linkModalOpen} data={linkModalData} />

<LiveLogModal
	bind:open={logOpen}
	title={logServer ? `Живой лог: ${logServer.name} (${logServer.engine.toUpperCase()})` : 'Живой лог'}
	statusText={logServer?.runtime.state ?? ''}
	statusVariant={logServer?.runtime.state === 'up' ? 'ok' : logServer?.runtime.state === 'error' ? 'err' : 'neutral'}
	pid={logServer?.runtime.pid}
	sseInstanceId={logServer?.id}
	clearLogs={async () => { if (logServer) await api.clearInstanceLogs(logServer.id); }}
	fetchLogs={async () => (logServer ? (await api.instanceLogs(logServer.id, 200)).lines ?? [] : [])}
	emptyText="Лог пока пуст — запустите сервер, чтобы увидеть вывод процесса в реальном времени."
/>
