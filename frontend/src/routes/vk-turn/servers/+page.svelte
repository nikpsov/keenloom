<script lang="ts">
	import { onDestroy, onMount, tick } from 'svelte';
	import { api, APIError, type AccountMeta, type ExternalHostInfo, type InstanceView } from '$lib/api';
	import { app } from '$lib/app.svelte';
	import { copyText } from '$lib/clipboard';
	import InfoTip from '$lib/components/InfoTip.svelte';

	const WORKER_PRESETS = [9, 18, 27, 36];

	function archDefaultWorkers(): number {
		return app.getComponent('vk-turn')?.summary?.counts?.defaultWorkers ?? 27;
	}

	function isCoreInstalled(engine: string): boolean {
		const cores = app.getComponent('vk-turn')?.cores;
		if (!cores || cores.length === 0) return true;
		const found = cores.find((c) => c.engine === engine);
		return found ? found.installed : true;
	}

	function accLabel(id: string): string {
		return accounts.find((a) => a.id === id)?.label || id;
	}

	let servers = $state<InstanceView[]>([]);
	let accounts = $state<AccountMeta[]>([]);
	let loading = $state(true);

	// Unified Live Log Modal (SSE + tail + PID in header)
	let logDlg: HTMLDialogElement | undefined;
	let logInstId = $state('');
	let logTitle = $state('');
	let logPid = $state<number | undefined>(undefined);
	let logState = $state('');
	let logLines = $state<string[]>([]);
	let logPreEl: HTMLPreElement | undefined;
	let es: EventSource | null = null;

	let addDlg: HTMLDialogElement | undefined;
	let srvName = $state('server-qwdtt');
	let srvEngine = $state('qwdtt');
	let srvHost = $state('');
	let srvUdp = $state(56100);
	let srvRawPort = $state(56101);
	let srvRawPortCustomized = $state(false);
	let srvBind = $state(56100);
	let srvSubnet = $state('10.77.66.1/24');
	let srvAccessMode = $state<'full' | 'internet'>('full');
	let srvDefaultVkHash = $state('');
	let srvAccIds = $state<string[]>([]);
	let creating = $state(false);
	let loadingSuggest = $state(false);
	let detectingHost = $state(false);
	let hostInfo = $state<ExternalHostInfo | null>(null);

	let editDlg: HTMLDialogElement | undefined;
	let editTab = $state<'main' | 'net'>('main');
	let editId = $state('');
	let editEngine = $state('mrtt');
	let editName = $state('');
	let editHost = $state('');
	let editUdp = $state(56100);
	let editRawPort = $state(56101);
	let editBind = $state(56100);
	let editSubnet = $state('10.77.66.1/24');
	let editAccessMode = $state<'full' | 'internet'>('full');
	let editDefaultVkHash = $state('');
	let editAccIds = $state<string[]>([]);
	let savingEdit = $state(false);

	let userDlg: HTMLDialogElement | undefined;
	let userSrvId = $state('');
	let userSrvName = $state('');
	let userSrvEngine = $state('mrtt');
	let userName = $state('');
	let userWorkers = $state(27);
	let addingUser = $state(false);

	let editUserDlg: HTMLDialogElement | undefined;
	let editUserSrvId = $state('');
	let editUserSrvName = $state('');
	let editUserSrvEngine = $state('mrtt');
	let editUserId = $state('');
	let editUserName = $state('');
	let editUserWorkers = $state(27);
	let savingUser = $state(false);
	let rotatingUserId = $state('');

	let linkDlg: HTMLDialogElement | undefined;
	let activeLinkTitle = $state('');
	let activeLink = $state('');
	let activeLinkQR = $state('');
	let linkCopied = $state(false);
	let copyResetTimer: ReturnType<typeof setTimeout> | null = null;

	const upServers = $derived(servers.filter((s) => s.runtime.state === 'up').length);
	const totalUsers = $derived(servers.reduce((acc, s) => acc + (s.users?.length ?? 0), 0));
	const primaryHost = $derived(
		servers.map((s) => String(s.config?.externalHost ?? '')).find((h) => h.trim() !== '') || '—'
	);

	const addAdvPreview = $derived(
		`${srvEngine === 'qwdtt' ? `:${srvUdp}/${srvRawPort}` : `:${srvUdp}`} · ${srvSubnet}`
	);

	async function load() {
		loading = true;
		try {
			const [all, accs] = await Promise.all([api.listInstances(), api.listAccounts()]);
			servers = all.filter((x) => x.role === 'server');
			accounts = accs;
			if (logInstId) {
				const cur = servers.find((s) => s.id === logInstId);
				if (cur) {
					logPid = cur.runtime.pid;
					logState = cur.runtime.state;
				}
			}
			void app.refreshComponents();
		} catch (e) {
			app.notifyError(e instanceof APIError ? e.message : 'Ошибка загрузки серверов');
		} finally {
			loading = false;
		}
	}

	async function refreshLogModal() {
		if (!logInstId) return;
		try {
			const res = await api.instanceLogs(logInstId, 200);
			logLines = res.lines ?? [];
			await tick();
			if (logPreEl) logPreEl.scrollTop = logPreEl.scrollHeight;
		} catch {
			logLines = [];
		}
	}

	async function openLogs(s: InstanceView) {
		logInstId = s.id;
		logTitle = `${s.name} (${s.engine.toUpperCase()})`;
		logPid = s.runtime.pid;
		logState = s.runtime.state;
		logDlg?.showModal();
		await refreshLogModal();
	}

	async function copyLog() {
		const ok = await copyText(logLines.join('\n'), logDlg);
		app.notify(ok ? 'Лог скопирован' : 'Не удалось скопировать лог');
	}

	function connectSSE() {
		if (typeof EventSource === 'undefined') return;
		es = new EventSource('/api/events');
		es.addEventListener('log.line', (ev) => {
			try {
				const msg = JSON.parse((ev as MessageEvent).data) as { instanceId: string; ts: string; line: string };
				if (!logInstId || msg.instanceId !== logInstId) return;
				logLines = [...logLines, `${msg.ts} ${msg.line}`].slice(-300);
				void tick().then(() => {
					if (logPreEl) logPreEl.scrollTop = logPreEl.scrollHeight;
				});
			} catch {
				// ignore malformed event
			}
		});
		es.addEventListener('instance.state', () => {
			void load();
		});
	}

	onMount(() => {
		void load();
		connectSSE();
	});

	onDestroy(() => {
		es?.close();
		es = null;
		if (copyResetTimer) clearTimeout(copyResetTimer);
	});

	async function applySuggestion(engine: string, preserveHost = false) {
		loadingSuggest = true;
		try {
			const s = await api.suggestServer(engine);
			srvName = s.name;
			srvUdp = s.udpPort;
			srvRawPort = s.rawPort || s.udpPort + 1;
			srvRawPortCustomized = false;
			if (engine === 'mrtt' && s.bindPort) {
				srvBind = s.bindPort;
			}
			srvSubnet = s.subnet;
			if (!preserveHost && s.externalHost && !srvHost.trim()) {
				srvHost = s.externalHost;
			}
		} catch {
			// keep current defaults
		} finally {
			loadingSuggest = false;
		}
	}

	async function detectExternalHost(target: 'add' | 'edit', silentIfEmpty = false) {
		detectingHost = true;
		try {
			const info = await api.detectExternalHost();
			hostInfo = info;
			if (info.recommended) {
				if (target === 'add') {
					if (!silentIfEmpty || !srvHost.trim()) srvHost = info.recommended;
				} else {
					editHost = info.recommended;
				}
				if (!silentIfEmpty) {
					app.notify(`Определён хост: ${info.recommended}`);
				}
			} else if (!silentIfEmpty) {
				app.notify('Не удалось определить внешний IP — укажите хост вручную');
			}
		} catch (e) {
			if (!silentIfEmpty) {
				app.notifyError(e instanceof APIError ? e.message : 'Ошибка определения внешнего IP');
			}
		} finally {
			detectingHost = false;
		}
	}

	async function openAdd() {
		srvRawPortCustomized = false;
		srvAccessMode = 'full';
		srvDefaultVkHash = '';
		hostInfo = null;
		addDlg?.showModal();
		await applySuggestion(srvEngine, false);
		if (!srvHost.trim()) {
			void detectExternalHost('add', true);
		}
	}

	function toggleAcc(id: string) {
		srvAccIds = srvAccIds.includes(id) ? srvAccIds.filter((x) => x !== id) : [...srvAccIds, id];
	}

	function toggleEditAcc(id: string) {
		editAccIds = editAccIds.includes(id) ? editAccIds.filter((x) => x !== id) : [...editAccIds, id];
	}

	async function createServer(e: SubmitEvent) {
		e.preventDefault();
		creating = true;
		try {
			const cfg: Record<string, unknown> = {
				externalHost: srvHost.trim(),
				udpPort: Number(srvUdp),
				subnet: srvSubnet.trim(),
				accessMode: srvAccessMode
			};
			if (srvEngine === 'mrtt') {
				cfg.bindPort = Number(srvBind);
			} else {
				cfg.rawPort = Number(srvRawPort);
				if (srvDefaultVkHash.trim()) cfg.defaultVkHash = srvDefaultVkHash.trim();
			}
			await api.createInstance({
				name: srvName.trim(),
				role: 'server',
				engine: srvEngine,
				enabled: false,
				ifaceMode: 'rawtun',
				authMode: 'server_binding',
				accountIds: srvEngine === 'mrtt' ? srvAccIds : [],
				provider: 'vk',
				config: cfg
			});
			addDlg?.close();
			app.notifySuccess('Сервер создан');
			await load();
		} catch (err) {
			app.notifyError(err instanceof APIError ? err.message : 'Ошибка создания сервера');
		} finally {
			creating = false;
		}
	}

	function openEdit(s: InstanceView) {
		editTab = 'main';
		editId = s.id;
		editEngine = s.engine;
		editName = s.name;
		editHost = String(s.config?.externalHost ?? '');
		editUdp = Number(s.config?.udpPort ?? (s.engine === 'qwdtt' ? 56100 : 56000));
		editRawPort = Number(s.config?.rawPort || editUdp + 1);
		editBind = Number(s.config?.bindPort ?? editUdp);
		editSubnet = String(s.config?.subnet ?? '10.77.66.1/24');
		editAccessMode = s.config?.accessMode === 'internet' ? 'internet' : 'full';
		editDefaultVkHash = String(s.config?.defaultVkHash ?? '');
		editAccIds = [...(s.accountIds ?? [])];
		hostInfo = null;
		editDlg?.showModal();
	}

	async function saveEdit(e: SubmitEvent) {
		e.preventDefault();
		savingEdit = true;
		try {
			const cfg: Record<string, unknown> = {
				externalHost: editHost.trim(),
				udpPort: Number(editUdp),
				subnet: editSubnet.trim(),
				accessMode: editAccessMode
			};
			if (editEngine === 'mrtt') {
				cfg.bindPort = Number(editBind);
			} else {
				cfg.rawPort = Number(editRawPort);
				cfg.defaultVkHash = editDefaultVkHash.trim();
			}
			await api.updateInstance(editId, {
				name: editName.trim(),
				accountIds: editEngine === 'mrtt' ? editAccIds : [],
				config: cfg
			});
			editDlg?.close();
			app.notifySuccess('Настройки сервера обновлены');
			await load();
		} catch (err) {
			app.notifyError(err instanceof APIError ? err.message : 'Ошибка сохранения сервера');
		} finally {
			savingEdit = false;
		}
	}

	async function toggleStartStop(s: InstanceView) {
		try {
			if (s.enabled) await api.stopInstance(s.id);
			else await api.startInstance(s.id);
			await load();
		} catch (e) {
			app.notifyError(e instanceof APIError ? e.message : 'Ошибка управления сервером');
			await load();
		}
	}

	function openAddUser(srv: InstanceView) {
		userSrvId = srv.id;
		userSrvName = srv.name;
		userSrvEngine = srv.engine;
		userName = `Клиент #${(srv.users?.length ?? 0) + 1}`;
		userWorkers = archDefaultWorkers();
		userDlg?.showModal();
	}

	function openEditUser(srv: InstanceView, u: { id: string; name: string; maxWorkers: number }) {
		editUserSrvId = srv.id;
		editUserSrvName = srv.name;
		editUserSrvEngine = srv.engine;
		editUserId = u.id;
		editUserName = u.name;
		editUserWorkers = Number(u.maxWorkers || archDefaultWorkers());
		editUserDlg?.showModal();
	}

	async function toggleUserEnabled(srv: InstanceView, u: { id: string; name: string; enabled: boolean }) {
		try {
			await api.updateServerUser(srv.id, u.id, { enabled: !u.enabled });
			app.notify(u.enabled ? `Пользователь «${u.name}» отключён` : `Пользователь «${u.name}» включён`);
			await load();
		} catch (e) {
			app.notifyError(e instanceof APIError ? e.message : 'Ошибка переключения пользователя');
			await load();
		}
	}

	async function submitEditUser(e: SubmitEvent) {
		e.preventDefault();
		savingUser = true;
		try {
			await api.updateServerUser(editUserSrvId, editUserId, {
				name: editUserName.trim() || 'Клиент',
				maxWorkers: Number(editUserWorkers)
			});
			editUserDlg?.close();
			app.notify(`Пользователь «${editUserName.trim()}» обновлён`);
			await load();
		} catch (err) {
			app.notifyError(err instanceof APIError ? err.message : 'Ошибка обновления пользователя');
		} finally {
			savingUser = false;
		}
	}

	async function rotateUserKey(srv: InstanceView, u: { id: string; name: string }) {
		if (!confirm(`Перевыпустить ключ для «${u.name}»?\nСтарая ссылка и QR-код перестанут работать.`)) {
			return;
		}
		rotatingUserId = u.id;
		try {
			const res = await api.rotateServerUserKey(srv.id, u.id);
			app.notify(`Ключ для «${u.name}» перевыпущен`);
			await load();
			if (res.link) {
				activeLinkTitle = `${srv.name} · ${u.name} (новый ключ)`;
				activeLink = res.link;
				activeLinkQR = res.qrDataUrl ?? '';
				linkCopied = false;
				linkDlg?.showModal();
			}
		} catch (e) {
			app.notifyError(e instanceof APIError ? e.message : 'Ошибка перевыпуска ключа');
		} finally {
			rotatingUserId = '';
		}
	}

	async function submitAddUser(e: SubmitEvent) {
		e.preventDefault();
		addingUser = true;
		try {
			await api.addServerUser(userSrvId, {
				name: userName.trim() || 'Клиент',
				maxWorkers: Number(userWorkers)
			});
			userDlg?.close();
			app.notify(`Пользователь «${userName.trim()}» добавлен`);
			await load();
		} catch (err) {
			app.notifyError(err instanceof APIError ? err.message : 'Ошибка добавления пользователя');
		} finally {
			addingUser = false;
		}
	}

	async function quickCopyUserLink(srv: InstanceView, uid: string) {
		try {
			const res = await api.serverUserLink(srv.id, uid);
			const ok = await copyText(res.link);
			app.notify(ok ? 'Ссылка скопирована' : 'Не удалось скопировать — откройте QR-окно');
		} catch (e) {
			app.notify(e instanceof APIError ? e.message : 'Ошибка генерации ссылки');
		}
	}

	async function showUserLink(srv: InstanceView, uid: string, uname: string) {
		try {
			const res = await api.serverUserLink(srv.id, uid);
			activeLinkTitle = `${srv.name} · ${uname}`;
			activeLink = res.link;
			activeLinkQR = res.qrDataUrl ?? '';
			linkCopied = false;
			linkDlg?.showModal();
		} catch (e) {
			app.notify(e instanceof APIError ? e.message : 'Ошибка генерации ссылки');
		}
	}

	async function copyLink() {
		const ok = await copyText(activeLink, linkDlg);
		if (ok) {
			linkCopied = true;
			app.notify('Ссылка скопирована');
			if (copyResetTimer) clearTimeout(copyResetTimer);
			copyResetTimer = setTimeout(() => {
				linkCopied = false;
			}, 2000);
		} else {
			app.notify('Не удалось скопировать — выделите текст вручную');
		}
	}
</script>

<div class="flex flex-col gap-4">
	<div class="kl-toolbar-c">
		<div class="kl-summary-chips kl-summary-strip">
			<span class="kl-summary-chip">
				<span class="kl-status-dot" class:up={upServers > 0}></span>
				Серверы <strong>{upServers} / {servers.length}</strong>
			</span>
			<span class="kl-summary-chip">Пользователей <strong>{totalUsers}</strong></span>
			{#if primaryHost && primaryHost !== '—'}
				<span class="kl-summary-chip">IP <strong class="mono">{primaryHost}</strong></span>
			{/if}
		</div>
		<button type="button" class="kl-btn kl-btn-primary" onclick={openAdd}>
			+ Создать сервер
		</button>
	</div>

	{#if loading}
		<div class="kl-card p-5 text-[14px]" style="color: var(--text-muted);">Загрузка…</div>
	{:else if servers.length === 0}
		<div class="kl-card p-5 text-[14px]" style="color: var(--text-muted);">
			Серверов пока нет. Создайте сервер на роутере и поделитесь ссылкой или QR-кодом с другими устройствами.
		</div>
	{:else}
		{#each servers as s (s.id)}
			{@const dtlsPort = Number(s.config?.udpPort ?? (s.engine === 'qwdtt' ? 56100 : 56000))}
			{@const rawPort = Number(s.config?.rawPort || dtlsPort + 1)}
			{@const coreReady = isCoreInstalled(s.engine)}
			<article class="kl-card overflow-hidden">
				<!-- Compact Unified Header (status dot + name + 1 engine badge; icon actions + switch) -->
				<div class="px-3.5 py-2.5 border-b flex items-center justify-between flex-wrap gap-2" style="border-color: var(--border);">
					<div class="flex items-center gap-2.5 min-w-0">
						<span
							class="kl-status-dot"
							class:up={s.runtime.state === 'up'}
							class:err={s.runtime.state === 'error'}
							class:warn={s.runtime.state === 'starting'}
							title={s.runtime.state}
						></span>
						<h2 class="text-[16px] font-semibold m-0 truncate">{s.name}</h2>
						<span class="kl-badge {s.engine === 'qwdtt' ? 'kl-badge-teal' : 'kl-badge-blue'}">{s.engine.toUpperCase()}</span>
					</div>

					<div class="flex items-center gap-1.5">
						<button type="button" class="kl-act-btn" title="Живые логи" aria-label="Логи {s.name}" onclick={() => openLogs(s)}>
							<svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><polyline points="4 17 10 11 4 5" /><line x1="12" y1="19" x2="20" y2="19" /></svg>
						</button>
						<button type="button" class="kl-act-btn" title={coreReady ? 'Перезапустить' : `Установите ядро ${s.engine.toUpperCase()}`} aria-label="Перезапустить {s.name}" disabled={!coreReady} onclick={() => api.restartInstance(s.id).then(load).catch((e) => { app.notifyError(e instanceof APIError ? e.message : 'Ошибка перезапуска'); void load(); })}>
							<svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><polyline points="23 4 23 10 17 10" /><path d="M20.49 15a9 9 0 1 1-2.12-9.36L23 10" /></svg>
						</button>
						<button type="button" class="kl-act-btn" title="Изменить" aria-label="Изменить {s.name}" onclick={() => openEdit(s)}>
							<svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M12 20h9" /><path d="M16.5 3.5a2.12 2.12 0 1 1 3 3L7 19l-4 1 1-4Z" /></svg>
						</button>
						<button type="button" class="kl-act-btn is-danger" title="Удалить" aria-label="Удалить {s.name}" onclick={() => api.deleteInstance(s.id).then(load)}>
							<svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><polyline points="3 6 5 6 21 6" /><path d="M19 6l-1 14a2 2 0 0 1-2 2H8a2 2 0 0 1-2-2L5 6" /><path d="M10 11v6M14 11v6" /><path d="M9 6V4a1 1 0 0 1 1-1h4a1 1 0 0 1 1 1v2" /></svg>
						</button>
						<span class="kl-act-divider" aria-hidden="true"></span>
						<input
							type="checkbox"
							switch
							checked={s.enabled}
							disabled={!coreReady && !s.enabled}
							title={!coreReady && !s.enabled ? `Ядро ${s.engine.toUpperCase()} не установлено — установите в «Настройки → Компоненты»` : `Переключить ${s.name}`}
							onchange={() => toggleStartStop(s)}
							aria-label="Переключить {s.name}"
						/>
					</div>
				</div>

				{#if !isCoreInstalled(s.engine)}
					<div class="px-3.5 py-2 border-b text-[13px] flex items-center justify-between gap-2 flex-wrap" style="background: var(--warn-soft); color: var(--warn); border-color: var(--border);">
						<span>Ядро <strong class="uppercase">{s.engine}</strong> не установлено — запуск сервера недоступен.</span>
						<a href="/settings?tab=components" class="underline font-semibold" style="color: var(--warn);">Установить в Компонентах →</a>
					</div>
				{/if}

				{#if s.engine === 'mrtt' && (!s.accountIds || s.accountIds.length === 0)}
					<div class="px-3.5 py-2 border-b text-[13px]" style="background: var(--warn-soft); color: var(--warn); border-color: var(--border);">
						<strong>Аккаунт VK / MAX не выбран:</strong> клиентам потребуется свой аккаунт или вход через VK Teams. Добавьте аккаунт во вкладке «Аккаунты» и выберите его в редактировании.
					</div>
				{/if}

				{#if s.runtime.lastError}
					<div class="px-3.5 py-2 border-b text-[13px]" style="background: var(--err-soft); color: var(--err); border-color: var(--border);">
						Ошибка: {s.runtime.lastError}
					</div>
				{/if}

				<!-- 4-Column Aligned Specs Bar -->
				<div class="kl-specs-bar">
					<div class="kl-spec-cell">
						<span class="kl-spec-k">Внешний хост</span>
						<span class="kl-spec-v mono">{String(s.config?.externalHost ?? '—')}</span>
					</div>
					<div class="kl-spec-cell">
						<span class="kl-spec-k">{s.engine === 'qwdtt' ? 'Порты (DTLS / RAW)' : 'Порты (UDP / TCP)'}</span>
						<span class="kl-spec-v mono">
							{#if s.engine === 'qwdtt'}
								:{dtlsPort} / :{rawPort}
							{:else}
								:{dtlsPort}{Number(s.config?.bindPort ?? dtlsPort) !== dtlsPort ? ` / :${s.config?.bindPort}` : ''}
							{/if}
						</span>
					</div>
					<div class="kl-spec-cell">
						<span class="kl-spec-k">Интерфейс / Подсеть</span>
						<span class="kl-spec-v mono">{s.ndmsIface || s.kernelIface || '—'} · {String(s.config?.subnet ?? '')}</span>
					</div>
					<div class="kl-spec-cell">
						<span class="kl-spec-k">{s.accountIds?.length ? 'Доступ · Пул' : 'Доступ клиентов'}</span>
						<span
							class="kl-spec-v"
							style={s.config?.accessMode === 'internet' ? 'color: var(--warn); font-weight: 600;' : ''}
							title={s.accountIds?.length ? s.accountIds.join(', ') : undefined}
						>
							{s.config?.accessMode === 'internet' ? 'Только интернет' : 'Полный доступ'}{s.accountIds?.length ? ` · ${s.accountIds.map(accLabel).join(', ')}` : ''}
						</span>
					</div>
				</div>

				<!-- Clearly Separated Nested Users Section -->
				<div class="kl-users-section">
					<div class="flex items-center justify-between gap-2">
						<span class="inline-flex items-center gap-1.5 text-[13px] font-semibold" style="color: var(--text-muted);">
							<svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M17 21v-2a4 4 0 0 0-4-4H5a4 4 0 0 0-4 4v2" /><circle cx="9" cy="7" r="4" /><path d="M23 21v-2a4 4 0 0 0-3-3.87" /><path d="M16 3.13a4 4 0 0 1 0 7.75" /></svg>
							<span>Пользователи · {s.users?.length ?? 0}</span>
						</span>
						<button type="button" class="kl-btn kl-btn-sm !py-1 !px-2.5" onclick={() => openAddUser(s)}>
							+ Добавить
						</button>
					</div>

					{#if s.users && s.users.length > 0}
						<div class="kl-users-list">
							{#each s.users as u (u.id)}
								<div class="kl-user-row">
									<div class="flex items-center gap-2.5 flex-wrap min-w-0">
										<strong class="truncate" style={!u.enabled ? 'opacity: 0.5; text-decoration: line-through;' : ''}>{u.name}</strong>
										<span class="mono text-[13px]" style="color: var(--text-muted);">{u.maxWorkers} потоков</span>
									</div>
									<div class="flex items-center gap-1.5">
										<button
											type="button"
											class="kl-act-btn sm"
											title="Скопировать ссылку"
											aria-label="Скопировать ссылку {u.name}"
											onclick={() => quickCopyUserLink(s, u.id)}
										>
											<svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><rect x="9" y="9" width="13" height="13" rx="2" /><path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1" /></svg>
										</button>
										<button
											type="button"
											class="kl-act-btn sm"
											title="QR-код и ссылка"
											aria-label="QR-код {u.name}"
											onclick={() => showUserLink(s, u.id, u.name)}
										>
											<svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><rect x="3" y="3" width="7" height="7" /><rect x="14" y="3" width="7" height="7" /><rect x="3" y="14" width="7" height="7" /><path d="M14 14h3v3h-3zM19 19h2v2h-2zM14 20h2" /></svg>
										</button>
										<button
											type="button"
											class="kl-act-btn sm"
											title="Редактировать пользователя"
											aria-label="Редактировать {u.name}"
											onclick={() => openEditUser(s, u)}
										>
											<svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M12 20h9" /><path d="M16.5 3.5a2.12 2.12 0 1 1 3 3L7 19l-4 1 1-4Z" /></svg>
										</button>
										<button
											type="button"
											class="kl-act-btn sm"
											title="Перевыпустить ключ"
											aria-label="Перевыпустить ключ {u.name}"
											disabled={rotatingUserId === u.id}
											onclick={() => rotateUserKey(s, u)}
										>
											<svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><circle cx="7.5" cy="15.5" r="5.5" /><path d="m21 2-9.6 9.6" /><path d="m15.5 7.5 3 3L22 7l-3-3" /></svg>
										</button>
										<button
											type="button"
											class="kl-act-btn sm is-danger"
											title="Удалить пользователя"
											aria-label="Удалить {u.name}"
											onclick={() => api.deleteServerUser(s.id, u.id).then(load)}
										>
											<svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><polyline points="3 6 5 6 21 6" /><path d="M19 6l-1 14a2 2 0 0 1-2 2H8a2 2 0 0 1-2-2L5 6" /></svg>
										</button>
										<span class="kl-act-divider" aria-hidden="true"></span>
										<input
											type="checkbox"
											switch
											checked={u.enabled}
											title={u.enabled ? `Отключить ${u.name}` : `Включить ${u.name}`}
											onchange={() => toggleUserEnabled(s, u)}
											aria-label="Переключить {u.name}"
										/>
									</div>
								</div>
							{/each}
						</div>
					{:else}
						<div class="text-[13px] px-1" style="color: var(--text-muted);">
							Пользователей пока нет — нажмите «+ Добавить».
						</div>
					{/if}
				</div>
			</article>
		{/each}
	{/if}
</div>

<!-- Add Server Modal (Simple form + Collapsed Advanced Parameters) -->
<dialog
	bind:this={addDlg}
	closedby="any"
	aria-labelledby="addSrvTitle"
	class="kl-dialog"
	onclick={(e) => { if (e.target === addDlg) addDlg?.close(); }}
>
	<div class="px-5 py-3.5 border-b flex items-center justify-between" style="border-color: var(--border);">
		<h2 id="addSrvTitle" class="text-[16px] font-bold m-0">Создать сервер</h2>
		<button type="button" class="kl-icon-btn" onclick={() => addDlg?.close()} aria-label="Закрыть">✕</button>
	</div>
	<form onsubmit={createServer} class="p-5 flex flex-col gap-3.5 overflow-y-auto max-h-[calc(100dvh-120px)]">
		<div class="grid grid-cols-1 sm:grid-cols-2 gap-3.5">
			<div class="flex flex-col gap-1.5">
				<label for="srvName" class="kl-label">Имя сервера</label>
				<input id="srvName" class="kl-input" type="text" bind:value={srvName} required />
			</div>
			<div class="flex flex-col gap-1.5">
				<label for="srvEng" class="kl-label">Движок</label>
				<select
					id="srvEng"
					name="srvEng"
					class="kl-select"
					bind:value={srvEngine}
					onchange={() => applySuggestion(srvEngine, true)}
				>
					<option value="qwdtt">qWDTT (Raw-IP + DTLS)</option>
					<option value="mrtt">MRTT 1.5 (Server-Binding)</option>
				</select>
			</div>
		</div>

		<div class="flex flex-col gap-1.5">
			<label for="srvHost" class="kl-label">Внешний хост (белый IP или KeenDNS / Netcraze)</label>
			<div class="flex gap-2">
				<input id="srvHost" class="kl-input mono flex-1" type="text" placeholder="109.106.138.237 или home.keenetic.pro" bind:value={srvHost} required />
				<button
					type="button"
					class="kl-btn whitespace-nowrap"
					disabled={detectingHost}
					onclick={() => detectExternalHost('add')}
				>
					{detectingHost ? 'Поиск…' : 'Определить IP'}
				</button>
			</div>
			{#if hostInfo && hostInfo.candidates?.length > 0}
				<div class="flex flex-wrap gap-1.5 mt-0.5">
					{#each hostInfo.candidates as cand}
						<button
							type="button"
							class="kl-btn kl-btn-sm mono"
							style={srvHost === cand.value ? 'background: var(--accent-soft); color: var(--accent); border-color: var(--accent);' : ''}
							onclick={() => (srvHost = cand.value)}
						>{cand.label}: {cand.value}</button>
					{/each}
				</div>
			{/if}
			{#if hostInfo?.behindNat}
				<span class="kl-hint" style="color: var(--warn);">
					Внимание: на WAN-интерфейсе серый IP ({hostInfo.wanIp}) — возможен CGNAT или двойной NAT.
				</span>
			{/if}
		</div>

		<div class="flex flex-col gap-1.5">
			<label for="srvAccessMode" class="kl-label">Доступ клиентов сервера</label>
			<select id="srvAccessMode" name="srvAccessMode" class="kl-select" bind:value={srvAccessMode}>
				<option value="full">Полный доступ (Интернет + домашняя сеть LAN)</option>
				<option value="internet">Только интернет (изоляция LAN и сервисов роутера)</option>
			</select>
		</div>

		{#if srvEngine === 'mrtt' && accounts.length > 0}
			<div class="flex flex-col gap-1.5">
				<span class="kl-label">Пул аккаунтов VK / MAX</span>
				<div class="flex flex-wrap gap-2">
					{#each accounts as a}
						<label
							class="text-[13px] flex items-center gap-1.5 px-2.5 py-1.5 rounded-md border cursor-pointer"
							style="border-color: var(--border-strong); background: var(--bg-input);"
							title={a.id}
						>
							<input type="checkbox" checked={srvAccIds.includes(a.id)} onchange={() => toggleAcc(a.id)} />
							{a.label}
						</label>
					{/each}
				</div>
			</div>
		{/if}

		<!-- Collapsed Advanced Parameters (auto-suggested!) -->
		<details class="kl-adv">
			<summary>
				<span>Сеть и порты</span>
				<span class="ml-auto mono text-xs" style="color: var(--text-faint);">
					{loadingSuggest ? 'подбор…' : addAdvPreview}
				</span>
			</summary>
			<div class="kl-adv-body">
				{#if srvEngine === 'qwdtt'}
					<div class="flex flex-col gap-1.5 mb-3">
						<label for="srvQwdttMode" class="kl-label">Режим работы</label>
						<select id="srvQwdttMode" class="kl-select" value="raw">
							<option value="raw">RAW (встроенный TUN)</option>
							<option value="wg" disabled>WireGuard (скоро)</option>
						</select>
					</div>
				{/if}
				<div class="grid grid-cols-1 sm:grid-cols-2 gap-3">
					<div class="flex flex-col gap-1.5">
						<label for="srvUdp" class="kl-label">
							{srvEngine === 'qwdtt' ? 'Порт сервера / DTLS (UDP)' : 'Порт сервера (UDP)'}
						</label>
						<input
							id="srvUdp"
							class="kl-input mono"
							type="number"
							min="1"
							max="65535"
							bind:value={srvUdp}
							oninput={() => {
								if (srvEngine === 'qwdtt' && !srvRawPortCustomized) {
									srvRawPort = Math.min(65535, Number(srvUdp) + 1);
								}
							}}
							required
						/>
					</div>
					{#if srvEngine === 'qwdtt'}
						<div class="flex flex-col gap-1.5">
							<label for="srvRawPort" class="kl-label">Порт RAW (UDP · активный)</label>
							<input
								id="srvRawPort"
								class="kl-input mono"
								type="number"
								min="1"
								max="65535"
								bind:value={srvRawPort}
								oninput={() => (srvRawPortCustomized = true)}
								required
							/>
						</div>
					{:else}
						<div class="flex flex-col gap-1.5">
							<label for="srvBind" class="kl-label">Порт привязки (TCP)</label>
							<input id="srvBind" class="kl-input mono" type="number" min="0" max="65535" bind:value={srvBind} />
							<span class="kl-hint">Может совпадать с UDP-портом</span>
						</div>
					{/if}
					<div class="flex flex-col gap-1.5">
						<label for="srvSubnet" class="kl-label">Подсеть туннеля (CIDR)</label>
						<input id="srvSubnet" class="kl-input mono" type="text" bind:value={srvSubnet} required />
					</div>
					{#if srvEngine === 'qwdtt'}
						<div class="flex flex-col gap-1.5">
							<label for="srvVkHash" class="kl-label">VK-хеш звонка (опц.)</label>
							<input id="srvVkHash" class="kl-input mono" type="text" placeholder="vk.ru/call/join/..." bind:value={srvDefaultVkHash} />
						</div>
					{/if}
				</div>
			</div>
		</details>

		<div class="flex justify-end gap-2 pt-2 border-t" style="border-color: var(--border);">
			<button type="button" class="kl-btn" onclick={() => addDlg?.close()}>Отмена</button>
			<button type="submit" class="kl-btn kl-btn-primary" disabled={creating}>Создать сервер</button>
		</div>
	</form>
</dialog>

<!-- Edit Server Modal (2 clean tabs) -->
<dialog
	bind:this={editDlg}
	closedby="any"
	aria-labelledby="editSrvTitle"
	class="kl-dialog"
	onclick={(e) => { if (e.target === editDlg) editDlg?.close(); }}
>
	<div class="px-5 py-3.5 border-b flex items-center justify-between gap-2" style="border-color: var(--border);">
		<div class="flex items-center gap-2">
			<h2 id="editSrvTitle" class="text-[16px] font-bold m-0">Редактировать сервер</h2>
			<span class="kl-badge {editEngine === 'qwdtt' ? 'kl-badge-teal' : 'kl-badge-blue'} uppercase">{editEngine}</span>
		</div>
		<button type="button" class="kl-icon-btn" onclick={() => editDlg?.close()} aria-label="Закрыть">✕</button>
	</div>

	<div class="kl-tablist px-5 !mb-0" role="tablist" aria-label="Разделы редактирования сервера">
		<button type="button" role="tab" class="kl-tab" aria-selected={editTab === 'main'} onclick={() => (editTab = 'main')}>
			Основные
		</button>
		<button type="button" role="tab" class="kl-tab" aria-selected={editTab === 'net'} onclick={() => (editTab = 'net')}>
			Сеть и порты
		</button>
	</div>

	<form onsubmit={saveEdit} class="p-5 flex flex-col gap-3.5 overflow-y-auto max-h-[calc(100dvh-160px)]">
		{#if editTab === 'main'}
			<div class="kl-section">
				<div class="kl-section-head">
					<span class="kl-section-title">Общее и доступ</span>
				</div>
				<div class="grid grid-cols-1 sm:grid-cols-2 gap-3">
					<div class="flex flex-col gap-1.5">
						<div class="kl-label-row">
							<label for="editSrvName" class="kl-label">Имя сервера</label>
						</div>
						<input id="editSrvName" class="kl-input" type="text" bind:value={editName} required />
					</div>
					<div class="flex flex-col gap-1.5">
						<div class="kl-label-row">
							<label for="editSrvAccessMode" class="kl-label">Доступ клиентов</label>
							<InfoTip text="«Только интернет» изолирует домашнюю сеть LAN и веб-интерфейс роутера от подключённых клиентов." />
						</div>
						<select id="editSrvAccessMode" name="editSrvAccessMode" class="kl-select" bind:value={editAccessMode}>
							<option value="full">Полный доступ (Интернет + LAN)</option>
							<option value="internet">Только интернет</option>
						</select>
					</div>
				</div>
			</div>

			<div class="kl-section">
				<div class="kl-section-head">
					<span class="kl-section-title">Адрес и {editEngine === 'mrtt' ? 'аккаунты' : 'VK-звонок'}</span>
				</div>
				<div class="flex flex-col gap-1.5">
					<div class="kl-label-row">
						<label for="editSrvHost" class="kl-label">Внешний хост</label>
						<InfoTip text="Белый IP или домен KeenDNS / Netcraze, на который подключаются клиенты." />
					</div>
					<div class="flex gap-2">
						<input id="editSrvHost" class="kl-input mono flex-1 min-w-0" type="text" bind:value={editHost} required />
						<button
							type="button"
							class="kl-btn kl-btn-sm whitespace-nowrap"
							disabled={detectingHost}
							onclick={() => detectExternalHost('edit')}
						>
							{detectingHost ? 'Поиск…' : 'Определить IP'}
						</button>
					</div>
					{#if hostInfo && hostInfo.candidates?.length > 0}
						<div class="flex flex-wrap gap-1.5 mt-0.5">
							{#each hostInfo.candidates as cand}
								<button
									type="button"
									class="kl-btn kl-btn-sm mono"
									style={editHost === cand.value ? 'background: var(--accent-soft); color: var(--accent); border-color: var(--accent);' : ''}
									onclick={() => (editHost = cand.value)}
								>{cand.label}: {cand.value}</button>
							{/each}
						</div>
					{/if}
					{#if hostInfo?.behindNat}
						<span class="kl-hint" style="color: var(--warn);">
							Внимание: на WAN-интерфейсе серый IP ({hostInfo.wanIp}) — возможен CGNAT или двойной NAT.
						</span>
					{/if}
				</div>

				{#if editEngine === 'mrtt' && accounts.length > 0}
					<div class="flex flex-col gap-1.5">
						<div class="kl-label-row">
							<span class="kl-label">Пул аккаунтов VK / MAX</span>
							<InfoTip text="Аккаунты для Server-Binding — клиенты смогут подключаться без собственного аккаунта VK." />
						</div>
						<div class="flex flex-wrap gap-2">
							{#each accounts as a}
								<label
									class="text-[13px] flex items-center gap-1.5 px-2.5 py-1.5 rounded-md border cursor-pointer"
									style="border-color: var(--border-strong); background: var(--bg-input);"
									title={a.id}
								>
									<input type="checkbox" checked={editAccIds.includes(a.id)} onchange={() => toggleEditAcc(a.id)} />
									{a.label}
								</label>
							{/each}
						</div>
					</div>
				{:else if editEngine === 'qwdtt'}
					<div class="flex flex-col gap-1.5">
						<div class="kl-label-row">
							<label for="editSrvVkHash" class="kl-label">VK-хеш звонка (опц.)</label>
							<InfoTip text="Постоянная ссылка звонка VK для добавления в клиентские ссылки подключения." />
						</div>
						<input id="editSrvVkHash" class="kl-input mono" type="text" placeholder="vk.ru/call/join/..." bind:value={editDefaultVkHash} />
					</div>
				{/if}
			</div>
		{:else}
			<div class="kl-section">
				<div class="kl-section-head">
					<span class="kl-section-title">Порты и подсеть</span>
					<span class="kl-mini-pill kl-mini-pill-ok">{editEngine === 'mrtt' ? 'UDP + TCP' : 'RAW активен'}</span>
				</div>

				{#if editEngine === 'qwdtt'}
					<div class="flex flex-col gap-1.5">
						<div class="kl-label-row">
							<label for="editQwdttMode" class="kl-label">Режим работы</label>
							<InfoTip text="Сейчас активен RAW (встроенный TUN). Режим WireGuard появится в следующих версиях." />
						</div>
						<select id="editQwdttMode" class="kl-select" value="raw">
							<option value="raw">RAW (встроенный TUN)</option>
							<option value="wg" disabled>WireGuard (скоро)</option>
						</select>
					</div>

					<div class="grid grid-cols-1 sm:grid-cols-3 gap-2.5">
						<div class="flex flex-col gap-1.5">
							<div class="kl-label-row">
								<span class="kl-active-dot"></span>
								<label for="editSrvRawPort" class="kl-label">Порт RAW</label>
								<InfoTip text="Активный UDP-порт для RAW-трафика." />
							</div>
							<input id="editSrvRawPort" class="kl-input mono kl-port-active" type="number" min="1" max="65535" bind:value={editRawPort} required />
						</div>
						<div class="flex flex-col gap-1.5 kl-field-dim">
							<div class="kl-label-row">
								<label for="editSrvUdp" class="kl-label">Порт DTLS</label>
								<InfoTip text="UDP-порт сервера / DTLS (пинг и будущий режим WireGuard)." />
							</div>
							<input id="editSrvUdp" class="kl-input mono" type="number" min="1" max="65535" bind:value={editUdp} required />
						</div>
						<div class="flex flex-col gap-1.5">
							<div class="kl-label-row">
								<label for="editSrvSubnet" class="kl-label">Подсеть (CIDR)</label>
								<InfoTip text="Внутренняя подсеть туннеля для клиентов сервера." />
							</div>
							<input id="editSrvSubnet" class="kl-input mono" type="text" bind:value={editSubnet} required />
						</div>
					</div>
				{:else}
					<div class="grid grid-cols-1 sm:grid-cols-3 gap-2.5">
						<div class="flex flex-col gap-1.5">
							<div class="kl-label-row">
								<span class="kl-active-dot"></span>
								<label for="editSrvUdp" class="kl-label">Порт UDP</label>
								<InfoTip text="Основной UDP-порт сервера MRTT для туннельного трафика." />
							</div>
							<input id="editSrvUdp" class="kl-input mono kl-port-active" type="number" min="1" max="65535" bind:value={editUdp} required />
						</div>
						<div class="flex flex-col gap-1.5">
							<div class="kl-label-row">
								<label for="editSrvBind" class="kl-label">Порт TCP</label>
								<InfoTip text="TCP-порт Server-Binding API. Может совпадать с UDP-портом." />
							</div>
							<input id="editSrvBind" class="kl-input mono" type="number" min="0" max="65535" bind:value={editBind} />
						</div>
						<div class="flex flex-col gap-1.5">
							<div class="kl-label-row">
								<label for="editSrvSubnet" class="kl-label">Подсеть (CIDR)</label>
								<InfoTip text="Внутренняя подсеть туннеля для клиентов сервера." />
							</div>
							<input id="editSrvSubnet" class="kl-input mono" type="text" bind:value={editSubnet} required />
						</div>
					</div>
				{/if}
			</div>
		{/if}

		<div class="flex items-center justify-between gap-2 pt-2 border-t flex-wrap" style="border-color: var(--border);">
			<span class="kl-hint">Запущенный сервер перезапустится после сохранения.</span>
			<div class="flex gap-2 ml-auto">
				<button type="button" class="kl-btn" onclick={() => editDlg?.close()}>Отмена</button>
				<button type="submit" class="kl-btn kl-btn-primary" disabled={savingEdit}>
					{savingEdit ? 'Сохранение…' : 'Сохранить'}
				</button>
			</div>
		</div>
	</form>
</dialog>

<!-- Add User Modal -->
<dialog
	bind:this={userDlg}
	closedby="any"
	aria-labelledby="addUserTitle"
	class="kl-dialog"
	style="width: min(440px, calc(100vw - 24px));"
	onclick={(e) => { if (e.target === userDlg) userDlg?.close(); }}
>
	<div class="px-5 py-3.5 border-b flex items-center justify-between" style="border-color: var(--border);">
		<h2 id="addUserTitle" class="text-[16px] font-bold m-0">Новый пользователь: {userSrvName}</h2>
		<button type="button" class="kl-icon-btn" onclick={() => userDlg?.close()} aria-label="Закрыть">✕</button>
	</div>
	<form onsubmit={submitAddUser} class="p-5 flex flex-col gap-3.5">
		<div class="flex flex-col gap-1.5">
			<label for="uName" class="kl-label">Имя пользователя / устройства</label>
			<input id="uName" class="kl-input" type="text" bind:value={userName} required />
		</div>
		<div class="flex flex-col gap-1.5">
			<label for="uWorkers" class="kl-label">Лимит потоков клиента (кратно 9)</label>
			<div class="flex gap-1.5 items-center flex-wrap">
				<input id="uWorkers" class="kl-input mono w-20" type="number" min="9" max="72" step="9" bind:value={userWorkers} />
				{#each WORKER_PRESETS as n}
					<button
						type="button"
						class="kl-btn kl-btn-sm mono"
						style={userWorkers === n ? 'background: var(--accent-soft); color: var(--accent); border-color: var(--accent);' : ''}
						onclick={() => (userWorkers = n)}
					>{n}</button>
				{/each}
			</div>
			<span class="kl-hint">
				{userSrvEngine === 'mrtt'
					? 'Для MRTT это жёсткий лимит сервера при выдаче TURN (клиент не сможет превысить).'
					: 'Для qWDTT это значение по умолчанию, зашиваемое в ссылку подключения.'}
			</span>
		</div>
		<div class="flex justify-end gap-2 pt-2 border-t" style="border-color: var(--border);">
			<button type="button" class="kl-btn" onclick={() => userDlg?.close()}>Отмена</button>
			<button type="submit" class="kl-btn kl-btn-primary" disabled={addingUser}>
				{addingUser ? 'Добавление…' : 'Добавить'}
			</button>
		</div>
	</form>
</dialog>

<!-- Edit User Modal -->
<dialog
	bind:this={editUserDlg}
	closedby="any"
	aria-labelledby="editUserTitle"
	class="kl-dialog"
	style="width: min(440px, calc(100vw - 24px));"
	onclick={(e) => { if (e.target === editUserDlg) editUserDlg?.close(); }}
>
	<div class="px-5 py-3.5 border-b flex items-center justify-between" style="border-color: var(--border);">
		<h2 id="editUserTitle" class="text-[16px] font-bold m-0">Редактировать пользователя: {editUserSrvName}</h2>
		<button type="button" class="kl-icon-btn" onclick={() => editUserDlg?.close()} aria-label="Закрыть">✕</button>
	</div>
	<form onsubmit={submitEditUser} class="p-5 flex flex-col gap-3.5">
		<div class="flex flex-col gap-1.5">
			<label for="euName" class="kl-label">Имя пользователя / устройства</label>
			<input id="euName" class="kl-input" type="text" bind:value={editUserName} required />
		</div>
		<div class="flex flex-col gap-1.5">
			<label for="euWorkers" class="kl-label">Лимит потоков клиента (кратно 9)</label>
			<div class="flex gap-1.5 items-center flex-wrap">
				<input id="euWorkers" class="kl-input mono w-20" type="number" min="9" max="72" step="9" bind:value={editUserWorkers} />
				{#each WORKER_PRESETS as n}
					<button
						type="button"
						class="kl-btn kl-btn-sm mono"
						style={editUserWorkers === n ? 'background: var(--accent-soft); color: var(--accent); border-color: var(--accent);' : ''}
						onclick={() => (editUserWorkers = n)}
					>{n}</button>
				{/each}
			</div>
			<span class="kl-hint">
				{editUserSrvEngine === 'mrtt'
					? 'Для MRTT это жёсткий лимит сервера при выдаче TURN (клиент не сможет превысить).'
					: 'Для qWDTT это значение по умолчанию, зашиваемое в ссылку подключения.'}
			</span>
		</div>
		<div class="flex justify-end gap-2 pt-2 border-t" style="border-color: var(--border);">
			<button type="button" class="kl-btn" onclick={() => editUserDlg?.close()}>Отмена</button>
			<button type="submit" class="kl-btn kl-btn-primary" disabled={savingUser}>
				{savingUser ? 'Сохранение…' : 'Сохранить'}
			</button>
		</div>
	</form>
</dialog>

<!-- Link & QR Modal -->
<dialog
	bind:this={linkDlg}
	closedby="any"
	aria-labelledby="linkDlgTitle"
	class="kl-dialog"
	style="width: min(500px, calc(100vw - 24px));"
	onclick={(e) => { if (e.target === linkDlg) linkDlg?.close(); }}
>
	<div class="px-5 py-3.5 border-b flex items-center justify-between" style="border-color: var(--border);">
		<h2 id="linkDlgTitle" class="text-[16px] font-bold m-0">Ссылка: {activeLinkTitle}</h2>
		<button type="button" class="kl-icon-btn" onclick={() => linkDlg?.close()} aria-label="Закрыть">✕</button>
	</div>
	<div class="p-5 flex flex-col gap-3.5">
		{#if activeLinkQR}
			<div class="flex flex-col items-center gap-2">
				<div class="p-3 rounded-lg bg-white border" style="border-color: var(--border);">
					<img src={activeLinkQR} alt="QR-код ссылки подключения" class="w-[220px] h-[220px] block" />
				</div>
				<span class="kl-hint">Отсканируйте камерой в Rawline / qWDTT / MRTT</span>
			</div>
		{/if}
		<textarea
			readonly
			rows="3"
			class="kl-input mono break-all resize-none"
			value={activeLink}
			onclick={(e) => (e.currentTarget as HTMLTextAreaElement).select()}
		></textarea>
		<div class="flex justify-end gap-2">
			<button type="button" class="kl-btn" onclick={() => linkDlg?.close()}>Закрыть</button>
			<button type="button" class="kl-btn kl-btn-primary" onclick={copyLink}>
				{linkCopied ? 'Скопировано ✓' : 'Скопировать ссылку'}
			</button>
		</div>
	</div>
</dialog>

<!-- Unified Live Log Modal (PID shown here!) -->
<dialog
	bind:this={logDlg}
	closedby="any"
	onclose={() => (logInstId = '')}
	aria-labelledby="srvLogTitle"
	class="kl-dialog"
	style="width: min(680px, calc(100vw - 24px));"
	onclick={(e) => { if (e.target === logDlg) logDlg?.close(); }}
>
	<div class="px-5 py-3.5 border-b flex items-center justify-between gap-2" style="border-color: var(--border);">
		<div class="flex items-center gap-2.5 min-w-0">
			<span class="kl-status-dot" class:up={logState === 'up'} class:err={logState === 'error'}></span>
			<h2 id="srvLogTitle" class="text-[16px] font-bold m-0 truncate">Живой лог: {logTitle}</h2>
			{#if logPid}
				<span class="kl-badge mono">pid {logPid}</span>
			{/if}
		</div>
		<button type="button" class="kl-icon-btn" onclick={() => logDlg?.close()} aria-label="Закрыть">✕</button>
	</div>
	<div class="p-0">
		<pre
			bind:this={logPreEl}
			class="mono text-[13px] leading-relaxed p-4 overflow-auto max-h-[380px] m-0 whitespace-pre-wrap break-all"
			style="background: var(--bg-code); color: var(--text-muted);"
		>{logLines.length ? logLines.join('\n') : 'Лог пока пуст — запустите сервер, чтобы увидеть вывод процесса в реальном времени.'}</pre>
	</div>
	<div class="px-5 py-3 border-t flex items-center justify-between gap-2" style="background: var(--surface-2); border-color: var(--border);">
		<div class="flex items-center gap-2">
			<button type="button" class="kl-btn kl-btn-sm" onclick={refreshLogModal}>Обновить</button>
			<button type="button" class="kl-btn kl-btn-sm" onclick={() => (logLines = [])}>Очистить</button>
			<button type="button" class="kl-btn kl-btn-sm" onclick={copyLog}>Копировать</button>
		</div>
		<button type="button" class="kl-btn kl-btn-primary kl-btn-sm" onclick={() => logDlg?.close()}>Закрыть</button>
	</div>
</dialog>
