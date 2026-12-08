<script lang="ts">
	import { onDestroy, onMount, tick } from 'svelte';
	import { api, APIError, type AccountMeta, type AuthMode, type DecodedLink, type InstanceView, type PolicyInfo } from '$lib/api';
	import { app } from '$lib/app.svelte';
	import { copyText } from '$lib/clipboard';

	const WORKER_PRESETS = [9, 18, 27, 36];

	let clients = $state<InstanceView[]>([]);
	let accounts = $state<AccountMeta[]>([]);
	let policies = $state<PolicyInfo[]>([]);
	let loading = $state(true);

	function archDefaultWorkers(): number {
		return app.getComponent('vk-turn')?.summary?.counts?.defaultWorkers ?? 27;
	}

	function isCoreInstalled(engine: string): boolean {
		const cores = app.getComponent('vk-turn')?.cores;
		if (!cores || cores.length === 0) return true;
		const found = cores.find((c) => c.engine === engine);
		return found ? found.installed : true;
	}

	// 2-Step Add Client Wizard
	let addDlg: HTMLDialogElement | undefined;
	let addStep = $state<1 | 2>(1);
	let rawLink = $state('');
	let decoded = $state<DecodedLink | null>(null);
	let decodeErr = $state('');
	let decoding = $state(false);
	let cliName = $state('');
	let cliWorkers = $state(27);
	let cliAuthMode = $state<AuthMode>('vk_teams');
	let selectedAccId = $state('');
	let cliExposeInNdms = $state(true);
	let selectedPolicies = $state<string[]>([]);
	let creating = $state(false);
	let testingTeams = $state(false);
	let teamsTestMsg = $state('');
	let teamsTestOk = $state<boolean | null>(null);

	let editDlg: HTMLDialogElement | undefined;
	let editId = $state('');
	let editName = $state('');
	let editWorkers = $state(27);
	let editAuthMode = $state<AuthMode>('server_binding');
	let editHasSA = $state(false);
	let editAccId = $state('');
	let editExposeInNdms = $state(true);
	let editPolicies = $state<string[]>([]);
	let savingEdit = $state(false);

	// Unified Live Log Modal (SSE + tail + PID in header)
	let logDlg: HTMLDialogElement | undefined;
	let logInstId = $state('');
	let logTitle = $state('');
	let logPid = $state<number | undefined>(undefined);
	let logState = $state('');
	let logLines = $state<string[]>([]);
	let logPreEl: HTMLPreElement | undefined;
	let es: EventSource | null = null;

	const onlineCount = $derived(clients.filter((c) => c.runtime.state === 'up').length);
	const totalWorkers = $derived(
		clients.reduce((sum, c) => sum + (c.enabled ? Number(c.config?.workers ?? archDefaultWorkers()) : 0), 0)
	);
	const vkTeamsCount = $derived(clients.filter((c) => c.authMode === 'vk_teams').length);

	async function load() {
		loading = true;
		try {
			const [all, accs, pols] = await Promise.all([
				api.listInstances(),
				api.listAccounts(),
				api.listPolicies()
			]);
			clients = all.filter((x) => x.role === 'client');
			accounts = accs;
			policies = pols.policies;
			if (!selectedAccId && accounts.length > 0) selectedAccId = accounts[0].id;
			void app.refreshComponents();
		} catch (e) {
			app.notifyError(e instanceof APIError ? e.message : 'Ошибка загрузки клиентов');
		} finally {
			loading = false;
		}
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
				// ignore
			}
		});
		es.addEventListener('instance.state', () => {
			void load();
		});
	}

	onMount(() => {
		cliWorkers = archDefaultWorkers();
		void load();
		connectSSE();
	});

	onDestroy(() => {
		es?.close();
		es = null;
	});

	function openAdd() {
		addStep = 1;
		rawLink = '';
		decoded = null;
		decodeErr = '';
		cliName = '';
		cliWorkers = archDefaultWorkers();
		cliExposeInNdms = true;
		selectedPolicies = [];
		teamsTestMsg = '';
		teamsTestOk = null;
		addDlg?.showModal();
	}

	async function runVKTeamsTest() {
		testingTeams = true;
		teamsTestMsg = '';
		teamsTestOk = null;
		try {
			const res = await api.testVKTeams();
			teamsTestOk = res.ok;
			teamsTestMsg = res.ok
				? 'VK Teams доступен'
				: res.error || 'VK Teams недоступен';
		} catch (e) {
			teamsTestOk = false;
			teamsTestMsg = e instanceof APIError ? e.message : 'Ошибка проверки VK Teams';
		} finally {
			testingTeams = false;
		}
	}

	async function handleDecode(autoAdvance = true) {
		decoded = null;
		decodeErr = '';
		const val = rawLink.trim();
		if (!val) return;
		decoding = true;
		try {
			const res = await api.decodeLink(val);
			decoded = res;
			cliName = res.name || `${res.engine}-${res.host.split('.')[0]}`;
			const suggestedW = Number(res.suggestedClientConf?.workers ?? 0);
			cliWorkers = suggestedW > 0 ? suggestedW : archDefaultWorkers();
			if (res.hasServerBinding) {
				cliAuthMode = 'server_binding';
			} else if (accounts.length === 0) {
				cliAuthMode = 'vk_teams';
			} else {
				cliAuthMode = res.suggestedAuthMode;
			}
			if (autoAdvance) {
				addStep = 2;
			}
		} catch (e) {
			decodeErr = e instanceof APIError ? e.message : 'Не удалось разобрать ссылку';
		} finally {
			decoding = false;
		}
	}

	function togglePolicy(id: string) {
		selectedPolicies = selectedPolicies.includes(id)
			? selectedPolicies.filter((p) => p !== id)
			: [...selectedPolicies, id];
	}

	function toggleEditPolicy(id: string) {
		editPolicies = editPolicies.includes(id)
			? editPolicies.filter((p) => p !== id)
			: [...editPolicies, id];
	}

	async function createClient(e: SubmitEvent) {
		e.preventDefault();
		if (!decoded) return;
		creating = true;
		try {
			const coreReady = isCoreInstalled(decoded.engine);
			const cfg = { ...decoded.suggestedClientConf, workers: Number(cliWorkers) };
			await api.createInstance({
				name: cliName.trim() || decoded.name || 'client',
				role: 'client',
				engine: decoded.engine,
				enabled: coreReady,
				ifaceMode: 'rawtun',
				exposeInNdms: cliExposeInNdms,
				policies: cliExposeInNdms ? selectedPolicies : [],
				authMode: cliAuthMode,
				accountIds: cliAuthMode === 'local_account' && selectedAccId ? [selectedAccId] : [],
				config: cfg
			});
			addDlg?.close();
			if (coreReady) {
				app.notifySuccess('Клиент создан');
			} else {
				app.notify(
					`Клиент создан (отключён — установите ядро ${decoded.engine.toUpperCase()} в «Настройки → Компоненты»)`,
					'warn'
				);
			}
			await load();
		} catch (err) {
			app.notifyError(err instanceof APIError ? err.message : 'Ошибка создания клиента');
		} finally {
			creating = false;
		}
	}

	function openEdit(c: InstanceView) {
		editId = c.id;
		editName = c.name;
		editWorkers = Number(c.config?.workers ?? archDefaultWorkers());
		editAuthMode = c.authMode;
		editHasSA = Boolean(c.config?.sa);
		editAccId = c.accountIds?.[0] ?? accounts[0]?.id ?? '';
		editExposeInNdms = c.exposeInNdms !== false;
		editPolicies = [...(c.policies ?? [])];
		teamsTestMsg = '';
		teamsTestOk = null;
		editDlg?.showModal();
	}

	async function saveEdit(e: SubmitEvent) {
		e.preventDefault();
		savingEdit = true;
		try {
			await api.updateInstance(editId, {
				name: editName.trim(),
				exposeInNdms: editExposeInNdms,
				policies: editExposeInNdms ? editPolicies : [],
				authMode: editAuthMode,
				accountIds: editAuthMode === 'local_account' && editAccId ? [editAccId] : [],
				config: { workers: Number(editWorkers) }
			});
			editDlg?.close();
			app.notifySuccess('Настройки клиента обновлены');
			await load();
		} catch (err) {
			app.notifyError(err instanceof APIError ? err.message : 'Ошибка сохранения клиента');
		} finally {
			savingEdit = false;
		}
	}

	async function toggleEnabled(c: InstanceView) {
		try {
			if (c.enabled) await api.stopInstance(c.id);
			else await api.startInstance(c.id);
			await load();
		} catch (e) {
			app.notifyError(e instanceof APIError ? e.message : 'Ошибка переключения');
			await load();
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

	async function openLogs(c: InstanceView) {
		logInstId = c.id;
		logTitle = `${c.name} (${c.engine.toUpperCase()})`;
		logPid = c.runtime.pid;
		logState = c.runtime.state;
		logDlg?.showModal();
		await refreshLogModal();
	}

	async function copyLog() {
		const ok = await copyText(logLines.join('\n'), logDlg);
		app.notify(ok ? 'Лог скопирован' : 'Не удалось скопировать лог');
	}

	async function removeClient(id: string) {
		try {
			await api.deleteInstance(id);
			app.notify('Клиент удалён');
			await load();
		} catch (e) {
			app.notifyError(e instanceof APIError ? e.message : 'Ошибка удаления');
		}
	}
</script>

<div class="flex flex-col gap-4">
	<div class="kl-toolbar-c">
		<div class="kl-summary-chips kl-summary-strip">
			<span class="kl-summary-chip">
				<span class="kl-status-dot" class:up={onlineCount > 0}></span>
				Онлайн <strong>{onlineCount} / {clients.length}</strong>
			</span>
			<span class="kl-summary-chip">Потоки <strong>{totalWorkers}</strong></span>
		</div>
		<button type="button" class="kl-btn kl-btn-primary" onclick={openAdd}>
			+ Подключить по ссылке
		</button>
	</div>

	{#if loading}
		<div class="kl-card p-5 text-[14px]" style="color: var(--text-muted);">Загрузка…</div>
	{:else if clients.length === 0}
		<div class="kl-card p-5 text-[14px]" style="color: var(--text-muted);">
			Клиентов пока нет. Нажмите «+ Подключить по ссылке», чтобы вставить <span class="mono">mrtt://</span>, <span class="mono">qwdtt://</span> или <span class="mono">wdtt://</span>.
		</div>
	{:else}
		{#each clients as c (c.id)}
			{@const coreReady = isCoreInstalled(c.engine)}
			<article class="kl-card overflow-hidden">
				<div class="px-3.5 py-2.5 border-b flex items-center justify-between flex-wrap gap-2" style="border-color: var(--border);">
					<div class="flex items-center gap-2.5 min-w-0">
						<span
							class="kl-status-dot"
							class:up={c.runtime.state === 'up'}
							class:err={c.runtime.state === 'error'}
							class:warn={c.runtime.state === 'connecting' || c.runtime.state === 'starting'}
							title={c.runtime.state}
						></span>
						<h2 class="text-[16px] font-semibold m-0 truncate">{c.name}</h2>
						<span class="kl-badge {c.engine === 'qwdtt' ? 'kl-badge-teal' : 'kl-badge-blue'}">{c.engine.toUpperCase()}</span>
						{#if c.exposeInNdms === false}
							<span class="kl-badge" title="Интерфейс скрыт из «Приоритетов подключений» Keenetic (только маршрутизация ПО)">Скрыт из NDMS</span>
						{:else}
							<span class="kl-badge kl-badge-ok" title="Интерфейс виден в «Приоритетах подключений» Keenetic">Keenetic</span>
						{/if}
					</div>

					<div class="flex items-center gap-1.5">
						<button type="button" class="kl-act-btn" title="Живые логи" aria-label="Логи {c.name}" onclick={() => openLogs(c)}>
							<svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><polyline points="4 17 10 11 4 5" /><line x1="12" y1="19" x2="20" y2="19" /></svg>
						</button>
						<button type="button" class="kl-act-btn" title={coreReady ? 'Перезапустить' : `Установите ядро ${c.engine.toUpperCase()}`} aria-label="Перезапустить {c.name}" disabled={!coreReady} onclick={() => api.restartInstance(c.id).then(load).catch((e) => { app.notifyError(e instanceof APIError ? e.message : 'Ошибка перезапуска'); void load(); })}>
							<svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><polyline points="23 4 23 10 17 10" /><path d="M20.49 15a9 9 0 1 1-2.12-9.36L23 10" /></svg>
						</button>
						<button type="button" class="kl-act-btn" title="Изменить" aria-label="Изменить {c.name}" onclick={() => openEdit(c)}>
							<svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M12 20h9" /><path d="M16.5 3.5a2.12 2.12 0 1 1 3 3L7 19l-4 1 1-4Z" /></svg>
						</button>
						<button type="button" class="kl-act-btn is-danger" title="Удалить" aria-label="Удалить {c.name}" onclick={() => removeClient(c.id)}>
							<svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><polyline points="3 6 5 6 21 6" /><path d="M19 6l-1 14a2 2 0 0 1-2 2H8a2 2 0 0 1-2-2L5 6" /><path d="M10 11v6M14 11v6" /><path d="M9 6V4a1 1 0 0 1 1-1h4a1 1 0 0 1 1 1v2" /></svg>
						</button>
						<span class="kl-act-divider" aria-hidden="true"></span>
						<input
							type="checkbox"
							switch
							checked={c.enabled}
							disabled={!coreReady && !c.enabled}
							title={!coreReady && !c.enabled ? `Ядро ${c.engine.toUpperCase()} не установлено — установите в «Настройки → Компоненты»` : `Переключить ${c.name}`}
							onchange={() => toggleEnabled(c)}
							aria-label="Переключить {c.name}"
						/>
					</div>
				</div>

				{#if !isCoreInstalled(c.engine)}
					<div class="px-3.5 py-2 border-b text-[13px] flex items-center justify-between gap-2 flex-wrap" style="background: var(--warn-soft); color: var(--warn); border-color: var(--border);">
						<span>Ядро <strong class="uppercase">{c.engine}</strong> не установлено — включение недоступно.</span>
						<a href="/settings?tab=components" class="underline font-semibold" style="color: var(--warn);">Установить в Компонентах →</a>
					</div>
				{/if}

				<div class="kl-specs-bar">
					<div class="kl-spec-cell">
						<span class="kl-spec-k">Интерфейс / IP</span>
						<span class="kl-spec-v mono">{c.ndmsIface || c.kernelIface || '—'} · {c.runtime.ip || 'ожидание'}</span>
					</div>
					<div class="kl-spec-cell">
						<span class="kl-spec-k">Авторизация TURN</span>
						<span class="kl-spec-v" style={c.authMode === 'vk_teams' ? 'color: var(--indigo); font-weight: 600;' : ''}>
							{#if c.authMode === 'server_binding'}
								Server-Binding
							{:else if c.authMode === 'vk_teams'}
								VK Teams (без акк.)
							{:else}
								TURN Broker ({c.accountIds?.join(', ') || '—'})
							{/if}
						</span>
					</div>
					<div class="kl-spec-cell">
						<span class="kl-spec-k">Потоки</span>
						<span class="kl-spec-v mono">{Number(c.config?.workers ?? archDefaultWorkers())}</span>
					</div>
					<div class="kl-spec-cell">
						<span class="kl-spec-k">Keenetic / Политики</span>
						<span class="kl-spec-v" style={c.exposeInNdms === false || !c.policies?.length ? 'color: var(--text-faint); font-weight: 450;' : ''}>
							{#if c.exposeInNdms === false}
								Скрыт из меню роутера
							{:else if c.policies?.length}
								{c.policies.join(', ')}
							{:else}
								Виден в Keenetic
							{/if}
						</span>
					</div>
				</div>

				{#if c.runtime.lastError}
					<div class="px-3.5 py-2 text-[13px] border-t" style="background: var(--err-soft); color: var(--err); border-color: var(--border);">
						{c.runtime.lastError}
					</div>
				{/if}
			</article>
		{/each}
	{/if}
</div>

<!-- 2-Step Add Client Wizard -->
<dialog
	bind:this={addDlg}
	closedby="any"
	aria-labelledby="addCliTitle"
	class="kl-dialog"
	onclick={(e) => { if (e.target === addDlg) addDlg?.close(); }}
>
	<div class="px-5 py-3.5 border-b flex items-center justify-between" style="border-color: var(--border);">
		<h2 id="addCliTitle" class="text-[16px] font-bold m-0">Подключить клиент</h2>
		<button type="button" class="kl-icon-btn" onclick={() => addDlg?.close()} aria-label="Закрыть">✕</button>
	</div>

	<div class="kl-stepper" aria-label="Шаги подключения">
		<span class="kl-step" class:is-active={addStep === 1} class:is-done={addStep === 2}>
			<span class="kl-step-num">1</span>
			<span>Ссылка</span>
		</span>
		<span class="kl-step-line"></span>
		<span class="kl-step" class:is-active={addStep === 2}>
			<span class="kl-step-num">2</span>
			<span>Параметры</span>
		</span>
	</div>

	{#if addStep === 1}
		<div class="p-5 flex flex-col gap-3.5">
			<div class="flex flex-col gap-1.5">
				<label for="rawLink" class="kl-label">Ссылка подключения (<span class="mono">mrtt://</span>, <span class="mono">qwdtt://</span> или <span class="mono">wdtt://</span>)</label>
				<textarea
					id="rawLink"
					class="kl-input mono min-h-[86px]"
					placeholder="Вставьте ссылку подключения…"
					bind:value={rawLink}
					oninput={() => void handleDecode(true)}
					required
				></textarea>
				<span class="kl-hint">После вставки корректной ссылки мастер автоматически перейдёт к параметрам.</span>
			</div>

			{#if decodeErr}
				<div class="text-[13px] px-3 py-2 rounded-md" style="background: var(--warn-soft); color: var(--warn);">{decodeErr}</div>
			{/if}

			<div class="flex justify-between items-center pt-2 border-t" style="border-color: var(--border);">
				<button type="button" class="kl-btn" onclick={() => addDlg?.close()}>Отмена</button>
				<button type="button" class="kl-btn kl-btn-primary" disabled={!rawLink.trim() || decoding} onclick={() => void handleDecode(true)}>
					{decoding ? 'Проверка…' : 'Далее →'}
				</button>
			</div>
		</div>
	{:else if decoded}
		<form onsubmit={createClient} class="p-5 flex flex-col gap-3.5 overflow-y-auto max-h-[calc(100dvh-160px)]">
			<div
				class="px-3.5 py-2.5 rounded-lg border flex items-center justify-between gap-3 flex-wrap"
				style="background: var(--accent-soft); border-color: var(--accent-border);"
			>
				<div>
					<div class="font-semibold text-[14px] mono">{decoded.engine.toUpperCase()} · {decoded.host}:{decoded.peerPort}</div>
					<div class="text-[13px]" style="color: var(--text-muted);">
						{decoded.hasServerBinding ? 'Поддерживает авторизацию ключом сервера' : 'Поддерживает VK Teams (без аккаунта) или ваш аккаунт VK/MAX'}
					</div>
				</div>
				<button type="button" class="kl-btn kl-btn-sm" onclick={() => (addStep = 1)}>Другая ссылка</button>
			</div>

			<div class="flex flex-col gap-1.5">
				<label for="cliName" class="kl-label">Название туннеля</label>
				<input id="cliName" class="kl-input" type="text" bind:value={cliName} required />
			</div>

			<div class="flex flex-col gap-1.5">
				<label for="cliAuthMode" class="kl-label">Способ авторизации</label>
				<div class="flex gap-2">
					<select id="cliAuthMode" name="cliAuthMode" class="kl-select flex-1" bind:value={cliAuthMode}>
						{#if decoded.hasServerBinding}
							<option value="server_binding">Ключ сервера (без вашего аккаунта)</option>
						{/if}
						<option value="vk_teams">VK Teams (анонимно, без аккаунта VK)</option>
						<option value="local_account" disabled={accounts.length === 0}>
							Мой аккаунт VK / MAX{accounts.length === 0 ? ' (нет аккаунтов)' : ''}
						</option>
					</select>
					{#if cliAuthMode === 'vk_teams'}
						<button type="button" class="kl-btn whitespace-nowrap" disabled={testingTeams} onclick={runVKTeamsTest}>
							{testingTeams ? 'Проверка…' : 'Проверить'}
						</button>
					{/if}
				</div>
				{#if cliAuthMode === 'vk_teams'}
					<span class="kl-hint" style={teamsTestOk === true ? 'color: var(--ok);' : teamsTestOk === false ? 'color: var(--err);' : ''}>
						{teamsTestMsg || 'Гостевой звонок VK Teams (~8 ч), не требует аккаунта VK.'}
					</span>
				{/if}
			</div>

			{#if cliAuthMode === 'local_account'}
				<div class="flex flex-col gap-1.5">
					<label for="cliAcc" class="kl-label">Мой аккаунт VK / MAX</label>
					<select id="cliAcc" name="cliAcc" class="kl-select" bind:value={selectedAccId} required>
						{#each accounts as a}
							<option value={a.id}>{a.label} ({a.id}, {a.provider.toUpperCase()})</option>
						{/each}
					</select>
				</div>
			{/if}

			<div class="flex flex-col gap-1.5">
				<label class="flex items-center justify-between gap-3 px-3 py-2.5 rounded-lg border cursor-pointer" style="border-color: var(--border-strong); background: var(--bg-input);">
					<span class="flex flex-col gap-0.5">
						<span class="text-[14px] font-medium">Показывать в «Приоритетах подключений» Keenetic</span>
						<span class="text-[12px]" style="color: var(--text-muted);">
							{cliExposeInNdms
								? 'Туннель виден в «Приоритетах подключений» Keenetic — его можно назначить устройствам.'
								: 'Туннель скрыт из меню Keenetic и используется только для внутренней маршрутизации.'}
						</span>
					</span>
					<input type="checkbox" switch bind:checked={cliExposeInNdms} aria-label="Показывать в Keenetic" />
				</label>
			</div>

			{#if cliExposeInNdms && policies.length > 0}
				<div class="flex flex-col gap-1.5">
					<span class="kl-label">Политики Keenetic</span>
					<div class="flex flex-wrap gap-2">
						{#each policies as p}
							<label class="text-[13px] flex items-center gap-1.5 px-2.5 py-1.5 rounded-md border cursor-pointer" style="border-color: var(--border-strong); background: var(--bg-input);">
								<input type="checkbox" checked={selectedPolicies.includes(p.id)} onchange={() => togglePolicy(p.id)} />
								{p.id} {p.description ? `· ${p.description}` : ''}
							</label>
						{/each}
					</div>
				</div>
			{/if}

			<details class="kl-adv">
				<summary>
					<span>Дополнительные параметры</span>
					<span class="ml-auto mono text-xs" style="color: var(--text-faint);">{cliWorkers} потоков</span>
				</summary>
				<div class="kl-adv-body">
					<div class="flex flex-col gap-1.5">
						<label for="cliWorkers" class="kl-label">Потоки TURN (-n, кратно 9)</label>
						<div class="flex gap-1.5 items-center flex-wrap">
							<input id="cliWorkers" class="kl-input mono w-24" type="number" min="9" max="72" step="9" bind:value={cliWorkers} />
							{#each WORKER_PRESETS as n}
								<button
									type="button"
									class="kl-btn kl-btn-sm mono"
									style={cliWorkers === n ? 'background: var(--accent-soft); color: var(--accent); border-color: var(--accent);' : ''}
									onclick={() => (cliWorkers = n)}
								>{n}</button>
							{/each}
						</div>
					</div>
				</div>
			</details>

			<div class="flex justify-between items-center pt-2 border-t" style="border-color: var(--border);">
				<button type="button" class="kl-btn" onclick={() => (addStep = 1)}>← Назад</button>
				<button type="submit" class="kl-btn kl-btn-primary" disabled={creating}>
					{creating ? 'Подключение…' : 'Подключить'}
				</button>
			</div>
		</form>
	{/if}
</dialog>

<!-- Edit Client Modal -->
<dialog
	bind:this={editDlg}
	closedby="any"
	aria-labelledby="editCliTitle"
	class="kl-dialog"
	onclick={(e) => { if (e.target === editDlg) editDlg?.close(); }}
>
	<div class="px-5 py-3.5 border-b flex items-center justify-between" style="border-color: var(--border);">
		<h2 id="editCliTitle" class="text-[16px] font-bold m-0">Редактировать клиент</h2>
		<button type="button" class="kl-icon-btn" onclick={() => editDlg?.close()} aria-label="Закрыть">✕</button>
	</div>
	<form onsubmit={saveEdit} class="p-5 flex flex-col gap-3.5 overflow-y-auto max-h-[calc(100dvh-120px)]">
		<div class="flex flex-col gap-1.5">
			<label for="editCliName" class="kl-label">Название</label>
			<input id="editCliName" class="kl-input" type="text" bind:value={editName} required />
		</div>

		<div class="flex flex-col gap-1.5">
			<label for="editCliAuthMode" class="kl-label">Способ авторизации</label>
			<div class="flex gap-2">
				<select id="editCliAuthMode" name="editCliAuthMode" class="kl-select flex-1" bind:value={editAuthMode}>
					{#if editHasSA || editAuthMode === 'server_binding'}
						<option value="server_binding">Ключ сервера (без вашего аккаунта)</option>
					{/if}
					<option value="vk_teams">VK Teams (анонимно, без аккаунта VK)</option>
					<option value="local_account" disabled={accounts.length === 0}>
						Мой аккаунт VK / MAX{accounts.length === 0 ? ' (нет аккаунтов)' : ''}
					</option>
				</select>
				{#if editAuthMode === 'vk_teams'}
					<button type="button" class="kl-btn whitespace-nowrap" disabled={testingTeams} onclick={runVKTeamsTest}>
						{testingTeams ? 'Проверка…' : 'Проверить'}
					</button>
				{/if}
			</div>
			{#if editAuthMode === 'vk_teams' && teamsTestMsg}
				<span class="kl-hint" style="color: {teamsTestOk ? 'var(--ok)' : 'var(--err)'};">{teamsTestMsg}</span>
			{/if}
		</div>

		{#if editAuthMode === 'local_account' && accounts.length > 0}
			<div class="flex flex-col gap-1.5">
				<label for="editCliAcc" class="kl-label">Мой аккаунт VK / MAX</label>
				<select id="editCliAcc" name="editCliAcc" class="kl-select" bind:value={editAccId}>
					{#each accounts as a}
						<option value={a.id}>{a.label} ({a.id}, {a.provider.toUpperCase()})</option>
					{/each}
				</select>
			</div>
		{/if}

		<div class="flex flex-col gap-1.5">
			<label class="flex items-center justify-between gap-3 px-3 py-2.5 rounded-lg border cursor-pointer" style="border-color: var(--border-strong); background: var(--bg-input);">
				<span class="flex flex-col gap-0.5">
					<span class="text-[14px] font-medium">Показывать в «Приоритетах подключений» Keenetic</span>
					<span class="text-[12px]" style="color: var(--text-muted);">
						{editExposeInNdms
							? 'Туннель виден в «Приоритетах подключений» Keenetic — его можно назначить устройствам.'
							: 'Туннель скрыт из меню Keenetic и используется только для внутренней маршрутизации.'}
					</span>
				</span>
				<input type="checkbox" switch bind:checked={editExposeInNdms} aria-label="Показывать в Keenetic" />
			</label>
		</div>

		{#if editExposeInNdms && policies.length > 0}
			<div class="flex flex-col gap-1.5">
				<span class="kl-label">Политики Keenetic</span>
				<div class="flex flex-wrap gap-2">
					{#each policies as p}
						<label class="text-[13px] flex items-center gap-1.5 px-2.5 py-1.5 rounded-md border cursor-pointer" style="border-color: var(--border-strong); background: var(--bg-input);">
							<input type="checkbox" checked={editPolicies.includes(p.id)} onchange={() => toggleEditPolicy(p.id)} />
							{p.id} {p.description ? `· ${p.description}` : ''}
						</label>
					{/each}
				</div>
			</div>
		{/if}

		<details class="kl-adv">
			<summary>
				<span>Дополнительные параметры</span>
				<span class="ml-auto mono text-xs" style="color: var(--text-faint);">{editWorkers} потоков</span>
			</summary>
			<div class="kl-adv-body">
				<div class="flex flex-col gap-1.5">
					<label for="editCliWorkers" class="kl-label">Потоки TURN (-n, кратно 9)</label>
					<div class="flex gap-1.5 items-center flex-wrap">
						<input id="editCliWorkers" class="kl-input mono w-24" type="number" min="9" max="72" step="9" bind:value={editWorkers} />
						{#each WORKER_PRESETS as n}
							<button
								type="button"
								class="kl-btn kl-btn-sm mono"
								style={editWorkers === n ? 'background: var(--accent-soft); color: var(--accent); border-color: var(--accent);' : ''}
								onclick={() => (editWorkers = n)}
							>{n}</button>
						{/each}
					</div>
					<span class="kl-hint">Запущенный клиент перезапустится после сохранения.</span>
				</div>
			</div>
		</details>

		<div class="flex justify-end gap-2 pt-2 border-t" style="border-color: var(--border);">
			<button type="button" class="kl-btn" onclick={() => editDlg?.close()}>Отмена</button>
			<button type="submit" class="kl-btn kl-btn-primary" disabled={savingEdit}>
				{savingEdit ? 'Сохранение…' : 'Сохранить'}
			</button>
		</div>
	</form>
</dialog>

<!-- Unified Live Log Modal (PID displayed here!) -->
<dialog
	bind:this={logDlg}
	closedby="any"
	onclose={() => (logInstId = '')}
	aria-labelledby="logDlgTitle"
	class="kl-dialog"
	style="width: min(680px, calc(100vw - 24px));"
	onclick={(e) => { if (e.target === logDlg) logDlg?.close(); }}
>
	<div class="px-5 py-3.5 border-b flex items-center justify-between gap-2" style="border-color: var(--border);">
		<div class="flex items-center gap-2.5 min-w-0">
			<span class="kl-status-dot" class:up={logState === 'up'} class:err={logState === 'error'}></span>
			<h2 id="logDlgTitle" class="text-[16px] font-bold m-0 truncate">Живой лог: {logTitle}</h2>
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
		>{logLines.length ? logLines.join('\n') : 'Лог пока пуст'}</pre>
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
