<script lang="ts">
	import { onDestroy, onMount, tick } from 'svelte';
	import { api, APIError, type AccountMeta, type InstanceView } from '$lib/api';
	import { app } from '$lib/app.svelte';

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
	let srvUdp = $state(56000);
	let srvBind = $state(56002);
	let srvSubnet = $state('10.77.66.1/24');
	let srvDefaultWorkers = $state(27);
	let srvDefaultVkHash = $state('');
	let srvAccIds = $state<string[]>([]);
	let creating = $state(false);

	let editDlg: HTMLDialogElement | undefined;
	let editId = $state('');
	let editEngine = $state('mrtt');
	let editName = $state('');
	let editHost = $state('');
	let editUdp = $state(56000);
	let editBind = $state(56002);
	let editSubnet = $state('10.77.66.1/24');
	let editDefaultWorkers = $state(27);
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

	async function load() {
		loading = true;
		try {
			const [all, accs] = await Promise.all([api.listInstances(), api.listAccounts()]);
			servers = all.filter((x) => x.role === 'server');
			accounts = accs;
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
	});

	function openAdd() {
		srvDefaultWorkers = archDefaultWorkers();
		addDlg?.showModal();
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
		editBind = Number(s.config?.bindPort ?? 56002);
		editSubnet = String(s.config?.subnet ?? (s.engine === 'qwdtt' ? '10.73.0.1/24' : '10.77.66.1/24'));
		editDefaultWorkers = Number(s.config?.defaultWorkers ?? archDefaultWorkers());
		editDefaultVkHash = String(s.config?.defaultVkHash ?? '');
		editAccIds = [...(s.accountIds ?? [])];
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
			activeLinkTitle = uname;
			activeLink = res.link;
			linkDlg?.showModal();
		} catch (e) {
			app.notify(e instanceof APIError ? e.message : 'Ошибка генерации ссылки');
		}
	}

	async function copyLink() {
		try {
			await navigator.clipboard.writeText(activeLink);
			app.notify('Ссылка скопирована');
		} catch {
			app.notify('Скопируйте ссылку вручную');
		}
	}
</script>

<div class="flex flex-col gap-4">
	<div class="flex items-center justify-between flex-wrap gap-2">
		<div class="text-xs" style="color: var(--text-muted);">
			Потоки по умолчанию для {app.systemInfo?.goArch ?? '—'}:
			<strong class="mono" style="color: var(--text);">{archDefaultWorkers()}</strong>
			(MIPS → 9, ARM64 → 27; настраивается для каждого сервера и клиента)
		</div>
		<button type="button" class="kl-btn kl-btn-primary" onclick={openAdd}>
			+ Создать сервер
		</button>
	</div>

	{#if loading}
		<div class="kl-card p-6 text-xs" style="color: var(--text-muted);">Загрузка…</div>
	{:else if servers.length === 0}
		<div class="kl-card p-6 text-xs" style="color: var(--text-muted);">
			Серверов пока нет. Создайте хост MRTT или qWDTT на роутере, привяжите аккаунты VK/MAX и раздавайте клиентские ссылки.
		</div>
	{:else}
		{#each servers as s (s.id)}
			<article class="kl-card overflow-hidden">
				<div class="px-4 py-3 border-b flex items-center justify-between flex-wrap gap-2" style="border-color: var(--border);">
					<div class="flex items-center gap-2 flex-wrap">
						<h2 class="text-sm font-semibold m-0">{s.name}</h2>
						<span class="kl-badge" style="background: var(--accent-soft); color: var(--accent);">{s.engine.toUpperCase()}</span>
						{#if s.ndmsIface}<span class="kl-badge mono" style="background: var(--surface-2); color: var(--text-muted);">{s.ndmsIface}</span>{/if}
						<span class="kl-badge mono" style="background: var(--surface-2); color: var(--text-muted);">потоки: {Number(s.config?.defaultWorkers ?? archDefaultWorkers())}</span>
						<span
							class="kl-badge"
							style="
								background: {s.runtime.state === 'up' ? 'var(--ok-soft)' : s.runtime.state === 'error' ? 'var(--err-soft)' : 'var(--surface-2)'};
								color: {s.runtime.state === 'up' ? 'var(--ok)' : s.runtime.state === 'error' ? 'var(--err)' : 'var(--text-muted)'};
							"
						>
							{s.runtime.state}{s.runtime.pid ? ` · pid ${s.runtime.pid}` : ''}
						</span>
					</div>
					<div class="flex items-center gap-2 flex-wrap">
						<button type="button" class="kl-btn !py-1 !px-2.5 !text-xs" onclick={() => toggleStartStop(s)}>
							{s.enabled ? 'Остановить' : 'Запустить'}
						</button>
						{#if s.enabled}
							<button type="button" class="kl-btn !py-1 !px-2.5 !text-xs" onclick={() => api.restartInstance(s.id).then(load)}>
								Перезапустить
							</button>
						{/if}
						<button
							type="button"
							class="kl-btn !py-1 !px-2.5 !text-xs"
							style={openLogs[s.id] ? 'background: var(--accent-soft); color: var(--accent); border-color: var(--accent);' : ''}
							onclick={() => toggleLogs(s.id)}
						>
							{openLogs[s.id] ? 'Скрыть логи' : 'Логи (live)'}
						</button>
						<button type="button" class="kl-btn !py-1 !px-2.5 !text-xs" onclick={() => openEdit(s)}>
							Изменить
						</button>
						<button type="button" class="kl-btn kl-btn-primary !py-1 !px-2.5 !text-xs" onclick={() => openAddUser(s)}>
							+ Пользователь
						</button>
						<button type="button" class="kl-btn !py-1 !px-2.5 !text-xs" style="color: var(--err);" onclick={() => api.deleteInstance(s.id).then(load)}>
							Удалить
						</button>
					</div>
				</div>

				{#if s.engine === 'mrtt' && (!s.accountIds || s.accountIds.length === 0)}
					<div class="px-4 py-2.5 border-b text-xs" style="background: var(--warn-soft); color: var(--warn); border-color: var(--border);">
						<strong>Аккаунт VK / MAX не привязан:</strong> ссылки выдаются без Server-Binding (клиентам потребуется собственный аккаунт VK/MAX).
						Чтобы клиенты подключались без логина, добавьте аккаунт в разделе «Аккаунты» и выберите его в «Изменить».
					</div>
				{/if}

				{#if s.runtime.lastError}
					<div class="px-4 py-2.5 border-b text-xs" style="background: var(--err-soft); color: var(--err); border-color: var(--border);">
						Ошибка: {s.runtime.lastError}
					</div>
				{/if}

				<div class="p-4 border-b text-xs grid grid-cols-1 sm:grid-cols-3 gap-3" style="border-color: var(--border);">
					<div>
						<div style="color: var(--text-muted);">Внешний хост</div>
						<div class="mono font-medium mt-0.5">{String(s.config?.externalHost ?? '—')}</div>
					</div>
					<div>
						<div style="color: var(--text-muted);">Порты / Подсеть</div>
						<div class="mono font-medium mt-0.5">
							UDP {String(s.config?.udpPort ?? (s.engine === 'qwdtt' ? 56100 : 56000))}
							{#if s.engine === 'mrtt'} · TCP {String(s.config?.bindPort ?? 56002)}{/if}
							· {String(s.config?.subnet ?? '')}
						</div>
					</div>
					<div>
						<div style="color: var(--text-muted);">Пул VK / MAX</div>
						<div class="mono font-medium mt-0.5">{s.accountIds?.length ? s.accountIds.join(', ') : 'Не выбран'}</div>
					</div>
				</div>

				{#if s.users && s.users.length > 0}
					<div class="divide-y" style="border-color: var(--border);">
						{#each s.users as u (u.id)}
							<div class="px-4 py-2.5 flex items-center justify-between flex-wrap gap-2 text-xs">
								<div>
									<span class="font-semibold">{u.name}</span>
									<span class="mono ml-2" style="color: var(--text-muted);">потоки: {u.maxWorkers}</span>
								</div>
								<div class="flex items-center gap-2">
									<button type="button" class="kl-btn !py-1 !px-2.5 !text-xs" onclick={() => showUserLink(s, u.id, u.name)}>
										Получить ссылку
									</button>
									<button type="button" class="kl-btn !py-1 !px-2.5 !text-xs" style="color: var(--err);" onclick={() => api.deleteServerUser(s.id, u.id).then(load)}>
										Удалить
									</button>
								</div>
							</div>
						{/each}
					</div>
				{:else}
					<div class="px-4 py-3 text-xs" style="color: var(--text-muted);">Пользователей пока нет — нажмите «+ Пользователь».</div>
				{/if}

				{#if openLogs[s.id]}
					<div class="border-t p-3" style="background: var(--surface-2); border-color: var(--border);">
						<div class="flex items-center justify-between mb-2">
							<span class="text-xs font-semibold flex items-center gap-1.5">
								<span class="inline-block w-2 h-2 rounded-full" style="background: var(--ok);"></span>
								Живой лог: {s.name} ({s.engine})
							</span>
							<div class="flex gap-1.5">
								<button type="button" class="kl-btn !py-0.5 !px-2 !text-[11px]" onclick={() => loadServerLogs(s.id)}>Обновить</button>
								<button
									type="button"
									class="kl-btn !py-0.5 !px-2 !text-[11px]"
									onclick={() => (logsByServer = { ...logsByServer, [s.id]: [] })}
								>Очистить экран</button>
							</div>
						</div>
						<pre
							bind:this={logEls[s.id]}
							class="mono text-[11.5px] leading-relaxed p-3 rounded-md overflow-auto max-h-[280px] m-0 whitespace-pre-wrap break-all"
							style="background: #0b0f17; color: #e2e8f0;"
						>{logsByServer[s.id]?.length ? logsByServer[s.id].join('\n') : 'Лог пока пуст — запустите сервер, чтобы увидеть вывод процесса в реальном времени.'}</pre>
					</div>
				{/if}
			</article>
		{/each}
	{/if}
</div>

<dialog
	bind:this={addDlg}
	aria-labelledby="addSrvTitle"
	class="p-0 rounded-[10px] border w-[min(560px,calc(100vw-24px))] m-auto"
	style="background: var(--surface); color: var(--text); border-color: var(--border);"
>
	<div class="px-4 py-3 border-b flex items-center justify-between" style="border-color: var(--border);">
		<h1 id="addSrvTitle" class="text-base font-bold m-0">Создать сервер на роутере</h1>
		<button type="button" class="kl-btn !py-1 !px-2 !text-xs" onclick={() => addDlg?.close()}>Закрыть</button>
	</div>
	<form onsubmit={createServer} class="p-4 flex flex-col gap-3">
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
					onchange={() => {
						if (srvEngine === 'qwdtt') {
							if (srvSubnet === '10.77.66.1/24') srvSubnet = '10.70.66.1/16';
							if (srvUdp === 56000) srvUdp = 56100;
						} else {
							if (srvSubnet === '10.70.66.1/16') srvSubnet = '10.77.66.1/24';
							if (srvUdp === 56100) srvUdp = 56000;
						}
					}}
				>
					<option value="mrtt">MRTT 1.5 (Server-Binding VK / MAX)</option>
					<option value="qwdtt">qWDTT / WDTT (VK Creator)</option>
				</select>
			</div>
			<div class="flex flex-col gap-1 sm:col-span-2">
				<label for="srvHost" class="text-xs font-semibold">Внешний хост (белый IP или KeenDNS / Netcraze)</label>
				<input id="srvHost" class="kl-input mono" type="text" placeholder="home.keenetic.link" bind:value={srvHost} required />
			</div>
			<div class="flex flex-col gap-1">
				<label for="srvUdp" class="text-xs font-semibold">UDP порт</label>
				<input id="srvUdp" class="kl-input mono" type="number" bind:value={srvUdp} required />
			</div>
			{#if srvEngine === 'mrtt'}
				<div class="flex flex-col gap-1">
					<label for="srvBind" class="text-xs font-semibold">TCP порт Binding API</label>
					<input id="srvBind" class="kl-input mono" type="number" bind:value={srvBind} />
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
			</div>
			<div class="flex flex-col gap-1">
				<label for="srvWorkers" class="text-xs font-semibold">Потоки на клиента по ум. (кратно 9)</label>
				<div class="flex gap-1.5 items-center flex-wrap">
					<input id="srvWorkers" class="kl-input mono w-20" type="number" min="9" max="72" step="9" bind:value={srvDefaultWorkers} />
					{#each WORKER_PRESETS as n}
						<button
							type="button"
							class="kl-btn !py-1 !px-2 !text-xs mono"
							style={srvDefaultWorkers === n ? 'background: var(--accent-soft); color: var(--accent); border-color: var(--accent);' : ''}
							onclick={() => (srvDefaultWorkers = n)}
						>{n}</button>
					{/each}
				</div>
				<span class="text-[11px]" style="color: var(--text-muted);">MIPS: 9 · ARM64: 27 (для 30+ Мбит/с)</span>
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
	aria-labelledby="editSrvTitle"
	class="p-0 rounded-[10px] border w-[min(560px,calc(100vw-24px))] m-auto"
	style="background: var(--surface); color: var(--text); border-color: var(--border);"
>
	<div class="px-4 py-3 border-b flex items-center justify-between" style="border-color: var(--border);">
		<h1 id="editSrvTitle" class="text-base font-bold m-0">Редактировать сервер ({editEngine.toUpperCase()})</h1>
		<button type="button" class="kl-btn !py-1 !px-2 !text-xs" onclick={() => editDlg?.close()}>Закрыть</button>
	</div>
	<form onsubmit={saveEdit} class="p-4 flex flex-col gap-3">
		<div class="grid grid-cols-1 sm:grid-cols-2 gap-3">
			<div class="flex flex-col gap-1">
				<label for="editSrvName" class="text-xs font-semibold">Имя</label>
				<input id="editSrvName" class="kl-input" type="text" bind:value={editName} required />
			</div>
			<div class="flex flex-col gap-1">
				<label for="editSrvHost" class="text-xs font-semibold">Внешний хост</label>
				<input id="editSrvHost" class="kl-input mono" type="text" bind:value={editHost} required />
			</div>
			<div class="flex flex-col gap-1">
				<label for="editSrvUdp" class="text-xs font-semibold">UDP порт</label>
				<input id="editSrvUdp" class="kl-input mono" type="number" bind:value={editUdp} required />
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
							class="kl-btn !py-1 !px-2 !text-xs mono"
							style={editDefaultWorkers === n ? 'background: var(--accent-soft); color: var(--accent); border-color: var(--accent);' : ''}
							onclick={() => (editDefaultWorkers = n)}
						>{n}</button>
					{/each}
				</div>
				<span class="text-[11px]" style="color: var(--text-muted);">Запущенный сервер перезапустится после сохранения.</span>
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
	aria-labelledby="addUserTitle"
	class="p-0 rounded-[10px] border w-[min(440px,calc(100vw-24px))] m-auto"
	style="background: var(--surface); color: var(--text); border-color: var(--border);"
>
	<div class="px-4 py-3 border-b flex items-center justify-between" style="border-color: var(--border);">
		<h1 id="addUserTitle" class="text-base font-bold m-0">Новый пользователь: {userSrvName}</h1>
		<button type="button" class="kl-btn !py-1 !px-2 !text-xs" onclick={() => userDlg?.close()}>Закрыть</button>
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
						class="kl-btn !py-1 !px-2.5 !text-xs mono"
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
	aria-labelledby="linkDlgTitle"
	class="p-0 rounded-[10px] border w-[min(520px,calc(100vw-24px))] m-auto"
	style="background: var(--surface); color: var(--text); border-color: var(--border);"
>
	<div class="px-4 py-3 border-b flex items-center justify-between" style="border-color: var(--border);">
		<h1 id="linkDlgTitle" class="text-base font-bold m-0">Ссылка: {activeLinkTitle}</h1>
		<button type="button" class="kl-btn !py-1 !px-2 !text-xs" onclick={() => linkDlg?.close()}>Закрыть</button>
	</div>
	<div class="p-4 flex flex-col gap-3">
		<div class="mono text-xs p-3 rounded-md border break-all max-h-[140px] overflow-auto" style="background: var(--surface-2); border-color: var(--border);">
			{activeLink}
		</div>
		<div class="flex justify-end gap-2">
			<button type="button" class="kl-btn" onclick={() => linkDlg?.close()}>Закрыть</button>
			<button type="button" class="kl-btn kl-btn-primary" onclick={copyLink}>Скопировать ссылку</button>
		</div>
	</div>
</dialog>
