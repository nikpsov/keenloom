<script lang="ts">
	import { onDestroy, onMount, tick } from 'svelte';
	import { api, APIError, type AccountMeta, type ExternalHostInfo, type InstanceView } from '$lib/api';
	import { app } from '$lib/app.svelte';
	import { copyText } from '$lib/clipboard';

	const WORKER_PRESETS = [9, 18, 27, 36];

	function archDefaultWorkers(): number {
		return app.systemInfo?.defaultWorkers ?? 27;
	}

	let servers = $state<InstanceView[]>([]);
	let accounts = $state<AccountMeta[]>([]);
	let loading = $state(true);

	// Живые логи прямо под карточкой каждого сервера (через SSE /api/events + начальный tail).
	let openLogs = $state<Record<string, boolean>>({});
	let logsByServer = $state<Record<string, string[]>>({});
	let logEls = $state<Record<string, HTMLPreElement | null>>({});
	let es: EventSource | null = null;

	let addDlg: HTMLDialogElement | undefined;
	let srvName = $state('home-mrtt');
	let srvEngine = $state('mrtt');
	let srvHost = $state('');
	let srvUdp = $state(56100);
	let srvBind = $state(56100);
	let srvSubnet = $state('10.77.66.1/24');
	let srvDefaultWorkers = $state(27);
	let srvAccessMode = $state<'full' | 'internet'>('full');
	let srvDefaultVkHash = $state('');
	let srvAccIds = $state<string[]>([]);
	let creating = $state(false);
	let loadingSuggest = $state(false);
	let detectingHost = $state(false);
	let hostInfo = $state<ExternalHostInfo | null>(null);

	let editDlg: HTMLDialogElement | undefined;
	let editId = $state('');
	let editEngine = $state('mrtt');
	let editName = $state('');
	let editHost = $state('');
	let editUdp = $state(56100);
	let editBind = $state(56100);
	let editSubnet = $state('10.77.66.1/24');
	let editDefaultWorkers = $state(27);
	let editAccessMode = $state<'full' | 'internet'>('full');
	let editDefaultVkHash = $state('');
	let editAccIds = $state<string[]>([]);
	let savingEdit = $state(false);

	let userDlg: HTMLDialogElement | undefined;
	let userSrvId = $state('');
	let userSrvName = $state('');
	let userName = $state('');
	let userWorkers = $state(27);
	let addingUser = $state(false);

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

	async function load() {
		loading = true;
		try {
			const [all, accs] = await Promise.all([api.listInstances(), api.listAccounts()]);
			servers = all.filter((x) => x.role === 'server');
			accounts = accs;
			void app.refreshCounts();
		} catch (e) {
			app.notify(e instanceof APIError ? e.message : 'Ошибка загрузки серверов');
		} finally {
			loading = false;
		}
	}

	async function loadServerLogs(id: string) {
		try {
			const res = await api.instanceLogs(id, 200);
			logsByServer = { ...logsByServer, [id]: res.lines ?? [] };
			await tick();
			const el = logEls[id];
			if (el) el.scrollTop = el.scrollHeight;
		} catch {
			logsByServer = { ...logsByServer, [id]: [] };
		}
	}

	async function toggleLogs(id: string) {
		const next = !openLogs[id];
		openLogs = { ...openLogs, [id]: next };
		if (next) {
			await loadServerLogs(id);
		}
	}

	function connectSSE() {
		if (typeof EventSource === 'undefined') return;
		es = new EventSource('/api/events');
		es.addEventListener('log.line', (ev) => {
			try {
				const msg = JSON.parse((ev as MessageEvent).data) as { instanceId: string; ts: string; line: string };
				if (!msg.instanceId || !openLogs[msg.instanceId]) return;
				const prev = logsByServer[msg.instanceId] ?? [];
				const next = [...prev, `${msg.ts} ${msg.line}`].slice(-300);
				logsByServer = { ...logsByServer, [msg.instanceId]: next };
				void tick().then(() => {
					const el = logEls[msg.instanceId];
					if (el) el.scrollTop = el.scrollHeight;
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
		srvDefaultWorkers = archDefaultWorkers();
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
			if (engine === 'mrtt' && s.bindPort) {
				srvBind = s.bindPort;
			}
			srvSubnet = s.subnet;
			srvDefaultWorkers = s.defaultWorkers || archDefaultWorkers();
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
				app.notify(e instanceof APIError ? e.message : 'Ошибка определения внешнего IP');
			}
		} finally {
			detectingHost = false;
		}
	}

	async function openAdd() {
		srvDefaultWorkers = archDefaultWorkers();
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
		if (srvAccIds.includes(id)) srvAccIds = srvAccIds.filter((x) => x !== id);
		else srvAccIds = [...srvAccIds, id];
	}

	function toggleEditAcc(id: string) {
		if (editAccIds.includes(id)) editAccIds = editAccIds.filter((x) => x !== id);
		else editAccIds = [...editAccIds, id];
	}

	async function createServer(e: SubmitEvent) {
		e.preventDefault();
		creating = true;
		try {
			await api.createInstance({
				name: srvName.trim(),
				role: 'server',
				engine: srvEngine,
				enabled: false,
				ifaceMode: 'rawtun',
				authMode: 'server_binding',
				accountIds: srvAccIds,
				provider: 'vk',
				config: {
					externalHost: srvHost.trim(),
					udpPort: Number(srvUdp),
					bindPort: Number(srvBind),
					subnet: srvSubnet.trim(),
					dns: '8.8.8.8',
					accessMode: srvAccessMode,
					defaultWorkers: Number(srvDefaultWorkers),
					defaultVkHash: srvDefaultVkHash.trim() || undefined
				}
			});
			addDlg?.close();
			app.notify('Сервер создан');
			await load();
		} catch (err) {
			app.notify(err instanceof APIError ? err.message : 'Ошибка создания сервера');
		} finally {
			creating = false;
		}
	}

	function openEdit(s: InstanceView) {
		editId = s.id;
		editEngine = s.engine;
		editName = s.name;
		editHost = String(s.config?.externalHost ?? '');
		editUdp = Number(s.config?.udpPort ?? (s.engine === 'qwdtt' ? 56100 : 56000));
		editBind = Number(s.config?.bindPort ?? editUdp);
		editSubnet = String(s.config?.subnet ?? '10.77.66.1/24');
		editDefaultWorkers = Number(s.config?.defaultWorkers ?? archDefaultWorkers());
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
			await api.updateInstance(editId, {
				name: editName.trim(),
				accountIds: editAccIds,
				config: {
					externalHost: editHost.trim(),
					udpPort: Number(editUdp),
					bindPort: Number(editBind),
					subnet: editSubnet.trim(),
					accessMode: editAccessMode,
					defaultWorkers: Number(editDefaultWorkers),
					defaultVkHash: editDefaultVkHash.trim()
				}
			});
			editDlg?.close();
			app.notify('Настройки сервера обновлены');
			await load();
		} catch (err) {
			app.notify(err instanceof APIError ? err.message : 'Ошибка сохранения сервера');
		} finally {
			savingEdit = false;
		}
	}

	async function toggleStartStop(s: InstanceView) {
		try {
			if (s.enabled) {
				await api.stopInstance(s.id);
			} else {
				await api.startInstance(s.id);
				openLogs = { ...openLogs, [s.id]: true };
				void loadServerLogs(s.id);
			}
			await load();
		} catch (e) {
			app.notify(e instanceof APIError ? e.message : 'Ошибка управления сервером');
			await load();
		}
	}

	function openAddUser(srv: InstanceView) {
		userSrvId = srv.id;
		userSrvName = srv.name;
		userName = `Клиент #${(srv.users?.length ?? 0) + 1}`;
		userWorkers = Number(srv.config?.defaultWorkers ?? archDefaultWorkers());
		userDlg?.showModal();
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
			app.notify(err instanceof APIError ? err.message : 'Ошибка добавления пользователя');
		} finally {
			addingUser = false;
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
	<div class="kl-kpi-grid kl-summary-strip">
		<div class="kl-kpi-card">
			<span class="text-[11.5px] font-medium" style="color: var(--text-muted);">Серверы раздачи</span>
			<span class="text-xl font-bold tabular">
				{upServers} <span class="text-xs font-medium" style="color: var(--text-muted);">/ {servers.length}</span>
			</span>
			<span class="text-[11.5px]" style="color: var(--text-faint);">qWDTT + MRTT на роутере</span>
		</div>
		<div class="kl-kpi-card">
			<span class="text-[11.5px] font-medium" style="color: var(--text-muted);">Пользователей</span>
			<span class="text-xl font-bold tabular">{totalUsers}</span>
			<span class="text-[11.5px]" style="color: var(--text-faint);">Уникальные ключи и QR</span>
		</div>
		<div class="kl-kpi-card">
			<span class="text-[11.5px] font-medium" style="color: var(--text-muted);">Внешний хост</span>
			<span class="text-sm font-bold mono mt-1 truncate">{primaryHost}</span>
			<span class="text-[11.5px]" style="color: var(--text-faint);">WAN IP или KeenDNS</span>
		</div>
		<div class="kl-kpi-card">
			<span class="text-[11.5px] font-medium" style="color: var(--text-muted);">Firewall / NAT</span>
			<span class="text-sm font-bold mt-1">{app.systemInfo?.hooksInstalled ? 'NDM auto' : 'Ручной'}</span>
			<span class="text-[11.5px]" style="color: var(--text-faint);">Автоподбор свободных портов</span>
		</div>
	</div>

	<div class="flex items-center justify-between flex-wrap gap-2">
		<div class="text-xs" style="color: var(--text-muted);">
			Потоки по умолчанию для <span class="mono">{app.systemInfo?.goArch ?? '—'}</span>:
			<strong class="mono" style="color: var(--text);">{archDefaultWorkers()}</strong>
			(свободные порты, подсети и OpkgTun подбираются автоматически)
		</div>
		<button type="button" class="kl-btn kl-btn-primary" onclick={openAdd}>
			+ Создать сервер
		</button>
	</div>

	{#if loading}
		<div class="kl-card p-6 text-xs" style="color: var(--text-muted);">Загрузка…</div>
	{:else if servers.length === 0}
		<div class="kl-card p-6 text-xs" style="color: var(--text-muted);">
			Серверов пока нет. Создайте хост MRTT или qWDTT на роутере и раздавайте клиентские ссылки или QR-коды.
		</div>
	{:else}
		{#each servers as s (s.id)}
			<article class="kl-card overflow-hidden">
				<div class="px-4 py-3 border-b flex items-center justify-between flex-wrap gap-2" style="border-color: var(--border);">
					<div class="flex items-center gap-2 flex-wrap">
						<h2 class="text-[14.5px] font-semibold m-0">{s.name}</h2>
						<span class="kl-badge {s.engine === 'qwdtt' ? 'kl-badge-teal' : 'kl-badge-blue'}">{s.engine.toUpperCase()}</span>
						{#if s.ndmsIface}<span class="kl-badge mono">{s.ndmsIface}</span>{/if}
						<span class="kl-badge mono">потоки: {Number(s.config?.defaultWorkers ?? archDefaultWorkers())}</span>
						{#if s.config?.accessMode === 'internet'}
							<span class="kl-badge kl-badge-warn">Только интернет</span>
						{/if}
						<span
							class="kl-badge"
							class:kl-badge-ok={s.runtime.state === 'up'}
							class:kl-badge-err={s.runtime.state === 'error'}
						>
							<span class="w-1.5 h-1.5 rounded-full bg-current"></span>
							{s.runtime.state}{s.runtime.pid ? ` · pid ${s.runtime.pid}` : ''}
						</span>
					</div>
					<div class="flex items-center gap-2 flex-wrap">
						<button type="button" class="kl-btn kl-btn-sm" onclick={() => toggleStartStop(s)}>
							{s.enabled ? 'Остановить' : 'Запустить'}
						</button>
						{#if s.enabled}
							<button type="button" class="kl-btn kl-btn-sm" onclick={() => api.restartInstance(s.id).then(load)}>
								Перезапустить
							</button>
						{/if}
						<button
							type="button"
							class="kl-btn kl-btn-sm"
							style={openLogs[s.id] ? 'background: var(--accent-soft); color: var(--accent); border-color: var(--accent-border);' : ''}
							onclick={() => toggleLogs(s.id)}
						>
							{openLogs[s.id] ? 'Скрыть логи' : 'Логи (live)'}
						</button>
						<button type="button" class="kl-btn kl-btn-sm" onclick={() => openEdit(s)}>
							Изменить
						</button>
						<button type="button" class="kl-btn kl-btn-primary kl-btn-sm" onclick={() => openAddUser(s)}>
							+ Пользователь
						</button>
						<button type="button" class="kl-btn kl-btn-sm kl-btn-danger" onclick={() => api.deleteInstance(s.id).then(load)}>
							Удалить
						</button>
					</div>
				</div>

				{#if s.engine === 'mrtt' && (!s.accountIds || s.accountIds.length === 0)}
					<div class="px-4 py-2.5 border-b text-xs" style="background: var(--warn-soft); color: var(--warn); border-color: var(--border);">
						<strong>Аккаунт VK / MAX не привязан:</strong> ссылки выдаются без Server-Binding (клиентам потребуется собственный аккаунт VK/MAX).
						Чтобы клиенты подключались без логина, добавьте аккаунт на вкладке «Аккаунты» и выберите его в «Изменить».
					</div>
				{/if}

				{#if s.runtime.lastError}
					<div class="px-4 py-2.5 border-b text-xs" style="background: var(--err-soft); color: var(--err); border-color: var(--border);">
						Ошибка: {s.runtime.lastError}
					</div>
				{/if}

				<div class="px-4 py-3 border-b text-xs grid grid-cols-1 sm:grid-cols-3 gap-3" style="background: color-mix(in srgb, var(--surface-2) 55%, transparent); border-color: var(--border);">
					<div>
						<div class="text-[11px] uppercase tracking-wider" style="color: var(--text-faint);">Внешний хост</div>
						<div class="mono font-medium mt-0.5">{String(s.config?.externalHost ?? '—')}</div>
					</div>
					<div>
						<div class="text-[11px] uppercase tracking-wider" style="color: var(--text-faint);">Порты / Подсеть</div>
						<div class="mono font-medium mt-0.5">
							{#if s.engine === 'qwdtt'}
								{@const dtlsPort = Number(s.config?.udpPort ?? 56100)}
								DTLS :{dtlsPort} · RAW :{dtlsPort + 1} · {String(s.config?.subnet ?? '')}
							{:else}
								UDP :{String(s.config?.udpPort ?? 56000)} · TCP :{String(s.config?.bindPort ?? 56002)} · {String(s.config?.subnet ?? '')}
							{/if}
						</div>
					</div>
					<div>
						<div class="text-[11px] uppercase tracking-wider" style="color: var(--text-faint);">Пул VK / MAX / Доступ</div>
						<div class="font-medium mt-0.5">
							<span class="mono">{s.accountIds?.length ? s.accountIds.join(', ') : 'Без привязки'}</span>
							<span style="color: var(--text-faint);"> · {s.config?.accessMode === 'internet' ? 'Только интернет' : 'Полный доступ'}</span>
						</div>
					</div>
				</div>

				{#if s.users && s.users.length > 0}
					<div class="kl-table-wrap">
						<table class="kl-table">
							<thead>
								<tr>
									<th>Пользователь</th>
									<th>Потоки</th>
									<th style="text-align: right;">Подключение</th>
								</tr>
							</thead>
							<tbody>
								{#each s.users as u (u.id)}
									<tr>
										<td><strong>{u.name}</strong></td>
										<td class="mono tabular">{u.maxWorkers}</td>
										<td>
											<div class="flex items-center justify-end gap-2">
												<button type="button" class="kl-btn kl-btn-sm" onclick={() => showUserLink(s, u.id, u.name)}>
													Ссылка / QR
												</button>
												<button type="button" class="kl-btn kl-btn-sm kl-btn-danger" onclick={() => api.deleteServerUser(s.id, u.id).then(load)}>
													Удалить
												</button>
											</div>
										</td>
									</tr>
								{/each}
							</tbody>
						</table>
					</div>
				{:else}
					<div class="px-4 py-3 text-xs" style="color: var(--text-muted);">Пользователей пока нет — нажмите «+ Пользователь».</div>
				{/if}

				{#if openLogs[s.id]}
					<div class="border-t" style="border-color: var(--border);">
						<div class="px-4 py-2 flex items-center justify-between" style="background: var(--surface-2);">
							<span class="text-xs font-semibold flex items-center gap-1.5">
								<span class="inline-block w-2 h-2 rounded-full" style="background: var(--ok);"></span>
								Живой лог: {s.name} ({s.engine})
							</span>
							<div class="flex gap-1.5">
								<button type="button" class="kl-btn kl-btn-sm !py-0.5 !px-2 !text-[11px]" onclick={() => loadServerLogs(s.id)}>Обновить</button>
								<button
									type="button"
									class="kl-btn kl-btn-sm !py-0.5 !px-2 !text-[11px]"
									onclick={() => (logsByServer = { ...logsByServer, [s.id]: [] })}
								>Очистить</button>
							</div>
						</div>
						<pre
							bind:this={logEls[s.id]}
							class="mono text-[11.5px] leading-relaxed p-3.5 overflow-auto max-h-[260px] m-0 whitespace-pre-wrap break-all border-t"
							style="background: var(--bg-code); color: var(--text-muted); border-color: var(--border);"
						>{logsByServer[s.id]?.length ? logsByServer[s.id].join('\n') : 'Лог пока пуст — запустите сервер, чтобы увидеть вывод процесса в реальном времени.'}</pre>
					</div>
				{/if}
			</article>
		{/each}
	{/if}
</div>

<dialog
	bind:this={addDlg}
	closedby="any"
	aria-labelledby="addSrvTitle"
	class="kl-dialog"
	style="width: min(560px, calc(100vw - 24px));"
	onclick={(e) => { if (e.target === addDlg) addDlg?.close(); }}
>
	<div class="px-4 py-3 border-b flex items-center justify-between" style="border-color: var(--border);">
		<h2 id="addSrvTitle" class="text-[15px] font-bold m-0">Создать сервер на роутере</h2>
		<button type="button" class="kl-icon-btn" onclick={() => addDlg?.close()} aria-label="Закрыть">✕</button>
	</div>
	<form onsubmit={createServer} class="p-4 flex flex-col gap-3 overflow-y-auto max-h-[calc(100dvh-120px)]">
		<div class="grid grid-cols-1 sm:grid-cols-2 gap-3">
			<div class="flex flex-col gap-1">
				<label for="srvName" class="text-xs font-semibold">Имя</label>
				<input id="srvName" class="kl-input" type="text" bind:value={srvName} required />
			</div>
			<div class="flex flex-col gap-1">
				<label for="srvEng" class="text-xs font-semibold">Движок</label>
				<select
					id="srvEng"
					class="kl-input"
					bind:value={srvEngine}
					onchange={() => applySuggestion(srvEngine, true)}
				>
					<option value="mrtt">MRTT 1.5 (Server-Binding VK / MAX)</option>
					<option value="qwdtt">qWDTT (Raw-IP + DTLS пинг)</option>
				</select>
			</div>
			<div class="flex flex-col gap-1 sm:col-span-2">
				<label for="srvHost" class="text-xs font-semibold">Внешний хост (белый IP или KeenDNS / Netcraze)</label>
				<div class="flex gap-2">
					<input id="srvHost" class="kl-input mono flex-1" type="text" placeholder="109.106.138.237 или home.keenetic.pro" bind:value={srvHost} required />
					<button
						type="button"
						class="kl-btn kl-btn-sm whitespace-nowrap"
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
								class="kl-btn kl-btn-sm !py-0.5 !px-2 !text-[11px] mono"
								style={srvHost === cand.value ? 'background: var(--accent-soft); color: var(--accent); border-color: var(--accent);' : ''}
								onclick={() => (srvHost = cand.value)}
							>{cand.label}: {cand.value}</button>
						{/each}
					</div>
				{/if}
				{#if hostInfo?.behindNat}
					<span class="text-[11px]" style="color: var(--warn);">
						Внимание: на WAN-интерфейсе серый IP ({hostInfo.wanIp}) — возможен CGNAT или двойной NAT.
					</span>
				{/if}
			</div>
			<div class="flex flex-col gap-1">
				<label for="srvUdp" class="text-xs font-semibold">
					{srvEngine === 'qwdtt' ? 'UDP порт (DTLS / пинг)' : 'UDP порт'}
				</label>
				<input id="srvUdp" class="kl-input mono" type="number" min="1" max={srvEngine === 'qwdtt' ? 65534 : 65535} bind:value={srvUdp} required />
				{#if srvEngine === 'qwdtt'}
					<span class="text-[11px]" style="color: var(--text-muted);">
						RAW-трафик займёт порт <strong class="mono">{Number(srvUdp) + 1}</strong> (откроются оба)
					</span>
				{/if}
			</div>
			{#if srvEngine === 'mrtt'}
				<div class="flex flex-col gap-1">
					<label for="srvBind" class="text-xs font-semibold">TCP порт Binding API</label>
					<input id="srvBind" class="kl-input mono" type="number" min="0" max="65535" bind:value={srvBind} />
					<span class="text-[11px]" style="color: var(--text-muted);">Может совпадать с UDP (разные протоколы)</span>
				</div>
			{:else}
				<div class="flex flex-col gap-1">
					<label for="srvVkHash" class="text-xs font-semibold">VK-хеш звонка по ум. (опц.)</label>
					<input id="srvVkHash" class="kl-input mono" type="text" placeholder="vk.ru/call/join/..." bind:value={srvDefaultVkHash} />
				</div>
			{/if}
			<div class="flex flex-col gap-1">
				<label for="srvSubnet" class="text-xs font-semibold">Подсеть туннеля (CIDR)</label>
				<input id="srvSubnet" class="kl-input mono" type="text" bind:value={srvSubnet} required />
				<span class="text-[11px]" style="color: var(--text-muted);">
					{loadingSuggest ? 'Подбираем свободные порты и подсеть…' : 'Подобраны свободные порты и подсеть'}
				</span>
			</div>
			<div class="flex flex-col gap-1">
				<label for="srvWorkers" class="text-xs font-semibold">Потоки на клиента по ум. (кратно 9)</label>
				<div class="flex gap-1.5 items-center flex-wrap">
					<input id="srvWorkers" class="kl-input mono w-20" type="number" min="9" max="72" step="9" bind:value={srvDefaultWorkers} />
					{#each WORKER_PRESETS as n}
						<button
							type="button"
							class="kl-btn kl-btn-sm mono"
							style={srvDefaultWorkers === n ? 'background: var(--accent-soft); color: var(--accent); border-color: var(--accent);' : ''}
							onclick={() => (srvDefaultWorkers = n)}
						>{n}</button>
					{/each}
				</div>
				<span class="text-[11px]" style="color: var(--text-muted);">MIPS: 9 · ARM64: 27</span>
			</div>
			<div class="flex flex-col gap-1 sm:col-span-2">
				<label for="srvAccessMode" class="text-xs font-semibold">Доступ клиентов сервера</label>
				<select id="srvAccessMode" class="kl-input" bind:value={srvAccessMode}>
					<option value="full">Полный доступ (Интернет + домашняя сеть LAN)</option>
					<option value="internet">Только интернет (изоляция LAN 192.168/172.16 и сервисов роутера)</option>
				</select>
			</div>
		</div>

		{#if accounts.length > 0}
			<div class="flex flex-col gap-1">
				<span class="text-xs font-semibold">Пул аккаунтов VK / MAX</span>
				<div class="flex flex-wrap gap-2">
					{#each accounts as a}
						<label class="text-xs flex items-center gap-1.5 px-2.5 py-1 rounded border cursor-pointer" style="border-color: var(--border-strong);">
							<input type="checkbox" checked={srvAccIds.includes(a.id)} onchange={() => toggleAcc(a.id)} />
							{a.label} ({a.id})
						</label>
					{/each}
				</div>
			</div>
		{/if}

		<div class="flex justify-end gap-2 pt-2">
			<button type="button" class="kl-btn" onclick={() => addDlg?.close()}>Отмена</button>
			<button type="submit" class="kl-btn kl-btn-primary" disabled={creating}>Создать сервер</button>
		</div>
	</form>
</dialog>

<dialog
	bind:this={editDlg}
	closedby="any"
	aria-labelledby="editSrvTitle"
	class="kl-dialog"
	style="width: min(560px, calc(100vw - 24px));"
	onclick={(e) => { if (e.target === editDlg) editDlg?.close(); }}
>
	<div class="px-4 py-3 border-b flex items-center justify-between" style="border-color: var(--border);">
		<h2 id="editSrvTitle" class="text-[15px] font-bold m-0">Редактировать сервер ({editEngine.toUpperCase()})</h2>
		<button type="button" class="kl-icon-btn" onclick={() => editDlg?.close()} aria-label="Закрыть">✕</button>
	</div>
	<form onsubmit={saveEdit} class="p-4 flex flex-col gap-3 overflow-y-auto max-h-[calc(100dvh-120px)]">
		<div class="grid grid-cols-1 sm:grid-cols-2 gap-3">
			<div class="flex flex-col gap-1 sm:col-span-2">
				<label for="editSrvName" class="text-xs font-semibold">Имя</label>
				<input id="editSrvName" class="kl-input" type="text" bind:value={editName} required />
			</div>
			<div class="flex flex-col gap-1 sm:col-span-2">
				<label for="editSrvHost" class="text-xs font-semibold">Внешний хост (белый IP или KeenDNS / Netcraze)</label>
				<div class="flex gap-2">
					<input id="editSrvHost" class="kl-input mono flex-1" type="text" bind:value={editHost} required />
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
								class="kl-btn kl-btn-sm !py-0.5 !px-2 !text-[11px] mono"
								style={editHost === cand.value ? 'background: var(--accent-soft); color: var(--accent); border-color: var(--accent);' : ''}
								onclick={() => (editHost = cand.value)}
							>{cand.label}: {cand.value}</button>
						{/each}
					</div>
				{/if}
				{#if hostInfo?.behindNat}
					<span class="text-[11px]" style="color: var(--warn);">
						Внимание: на WAN-интерфейсе серый IP ({hostInfo.wanIp}) — возможен CGNAT или двойной NAT.
					</span>
				{/if}
			</div>
			<div class="flex flex-col gap-1">
				<label for="editSrvUdp" class="text-xs font-semibold">
					{editEngine === 'qwdtt' ? 'UDP порт (DTLS / пинг)' : 'UDP порт'}
				</label>
				<input id="editSrvUdp" class="kl-input mono" type="number" min="1" max={editEngine === 'qwdtt' ? 65534 : 65535} bind:value={editUdp} required />
				{#if editEngine === 'qwdtt'}
					<span class="text-[11px]" style="color: var(--text-muted);">
						RAW-трафик займёт порт <strong class="mono">{Number(editUdp) + 1}</strong>
					</span>
				{/if}
			</div>
			{#if editEngine === 'mrtt'}
				<div class="flex flex-col gap-1">
					<label for="editSrvBind" class="text-xs font-semibold">TCP порт Binding API</label>
					<input id="editSrvBind" class="kl-input mono" type="number" bind:value={editBind} />
				</div>
			{:else}
				<div class="flex flex-col gap-1">
					<label for="editSrvVkHash" class="text-xs font-semibold">VK-хеш звонка по ум. (опц.)</label>
					<input id="editSrvVkHash" class="kl-input mono" type="text" placeholder="vk.ru/call/join/..." bind:value={editDefaultVkHash} />
				</div>
			{/if}
			<div class="flex flex-col gap-1">
				<label for="editSrvSubnet" class="text-xs font-semibold">Подсеть туннеля (CIDR)</label>
				<input id="editSrvSubnet" class="kl-input mono" type="text" bind:value={editSubnet} required />
			</div>
			<div class="flex flex-col gap-1">
				<label for="editSrvWorkers" class="text-xs font-semibold">Потоки на клиента по ум. (кратно 9)</label>
				<div class="flex gap-1.5 items-center flex-wrap">
					<input id="editSrvWorkers" class="kl-input mono w-20" type="number" min="9" max="72" step="9" bind:value={editDefaultWorkers} />
					{#each WORKER_PRESETS as n}
						<button
							type="button"
							class="kl-btn kl-btn-sm mono"
							style={editDefaultWorkers === n ? 'background: var(--accent-soft); color: var(--accent); border-color: var(--accent);' : ''}
							onclick={() => (editDefaultWorkers = n)}
						>{n}</button>
					{/each}
				</div>
				<span class="text-[11px]" style="color: var(--text-muted);">Запущенный сервер перезапустится после сохранения.</span>
			</div>
			<div class="flex flex-col gap-1 sm:col-span-2">
				<label for="editSrvAccessMode" class="text-xs font-semibold">Доступ клиентов сервера</label>
				<select id="editSrvAccessMode" class="kl-input" bind:value={editAccessMode}>
					<option value="full">Полный доступ (Интернет + домашняя сеть LAN)</option>
					<option value="internet">Только интернет (изоляция LAN 192.168/172.16 и сервисов роутера)</option>
				</select>
			</div>
		</div>

		{#if accounts.length > 0}
			<div class="flex flex-col gap-1">
				<span class="text-xs font-semibold">Пул аккаунтов VK / MAX</span>
				<div class="flex flex-wrap gap-2">
					{#each accounts as a}
						<label class="text-xs flex items-center gap-1.5 px-2.5 py-1 rounded border cursor-pointer" style="border-color: var(--border-strong);">
							<input type="checkbox" checked={editAccIds.includes(a.id)} onchange={() => toggleEditAcc(a.id)} />
							{a.label} ({a.id})
						</label>
					{/each}
				</div>
			</div>
		{/if}

		<div class="flex justify-end gap-2 pt-2">
			<button type="button" class="kl-btn" onclick={() => editDlg?.close()}>Отмена</button>
			<button type="submit" class="kl-btn kl-btn-primary" disabled={savingEdit}>
				{savingEdit ? 'Сохранение…' : 'Сохранить'}
			</button>
		</div>
	</form>
</dialog>

<dialog
	bind:this={userDlg}
	closedby="any"
	aria-labelledby="addUserTitle"
	class="kl-dialog"
	style="width: min(440px, calc(100vw - 24px));"
	onclick={(e) => { if (e.target === userDlg) userDlg?.close(); }}
>
	<div class="px-4 py-3 border-b flex items-center justify-between" style="border-color: var(--border);">
		<h2 id="addUserTitle" class="text-[15px] font-bold m-0">Новый пользователь: {userSrvName}</h2>
		<button type="button" class="kl-icon-btn" onclick={() => userDlg?.close()} aria-label="Закрыть">✕</button>
	</div>
	<form onsubmit={submitAddUser} class="p-4 flex flex-col gap-3">
		<div class="flex flex-col gap-1">
			<label for="uName" class="text-xs font-semibold">Имя пользователя / устройства</label>
			<input id="uName" class="kl-input" type="text" bind:value={userName} required />
		</div>
		<div class="flex flex-col gap-1">
			<label for="uWorkers" class="text-xs font-semibold">Лимит потоков клиента (кратно 9)</label>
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
			<span class="text-[11px]" style="color: var(--text-muted);">
				Для слабых MIPS-роутеров: 9 · Для ARM64 / ПК / смартфонов: 27
			</span>
		</div>
		<div class="flex justify-end gap-2 pt-2">
			<button type="button" class="kl-btn" onclick={() => userDlg?.close()}>Отмена</button>
			<button type="submit" class="kl-btn kl-btn-primary" disabled={addingUser}>
				{addingUser ? 'Добавление…' : 'Добавить'}
			</button>
		</div>
	</form>
</dialog>

<dialog
	bind:this={linkDlg}
	closedby="any"
	aria-labelledby="linkDlgTitle"
	class="kl-dialog"
	style="width: min(520px, calc(100vw - 24px));"
	onclick={(e) => { if (e.target === linkDlg) linkDlg?.close(); }}
>
	<div class="px-4 py-3 border-b flex items-center justify-between" style="border-color: var(--border);">
		<h2 id="linkDlgTitle" class="text-[15px] font-bold m-0">Ссылка: {activeLinkTitle}</h2>
		<button type="button" class="kl-icon-btn" onclick={() => linkDlg?.close()} aria-label="Закрыть">✕</button>
	</div>
	<div class="p-4 flex flex-col gap-3">
		{#if activeLinkQR}
			<div class="flex flex-col items-center gap-1.5">
				<div class="p-3 rounded-lg bg-white border" style="border-color: var(--border);">
					<img src={activeLinkQR} alt="QR-код ссылки подключения" class="w-[220px] h-[220px] block" />
				</div>
				<span class="text-[11px]" style="color: var(--text-muted);">Отсканируйте камерой в Rawline / qWDTT / MRTT</span>
			</div>
		{/if}
		<textarea
			readonly
			rows="3"
			class="kl-input mono text-xs break-all resize-none"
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
