<script lang="ts">
	import { onMount } from 'svelte';
	import { api, APIError, type AccountMeta, type AuthMode, type DecodedLink, type InstanceView, type PolicyInfo } from '$lib/api';
	import { app } from '$lib/app.svelte';

	const WORKER_PRESETS = [9, 18, 27, 36];

	let clients = $state<InstanceView[]>([]);
	let accounts = $state<AccountMeta[]>([]);
	let policies = $state<PolicyInfo[]>([]);
	let loading = $state(true);

	function archDefaultWorkers(): number {
		return app.systemInfo?.defaultWorkers ?? 27;
	}

	let addDlg: HTMLDialogElement | undefined;
	let rawLink = $state('');
	let decoded = $state<DecodedLink | null>(null);
	let decodeErr = $state('');
	let cliName = $state('');
	let cliWorkers = $state(27);
	let cliAuthMode = $state<AuthMode>('vk_teams');
	let selectedAccId = $state('');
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
	let editPolicies = $state<string[]>([]);
	let savingEdit = $state(false);

	let logDlg: HTMLDialogElement | undefined;
	let logTitle = $state('');
	let logLines = $state<string[]>([]);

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
		} catch (e) {
			app.notify(e instanceof APIError ? e.message : 'Ошибка загрузки клиентов');
		} finally {
			loading = false;
		}
	}

	onMount(() => {
		cliWorkers = archDefaultWorkers();
		void load();
	});

	function openAdd() {
		cliWorkers = archDefaultWorkers();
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
				? `VK Teams доступен · получено TURN: ${res.urls?.length ?? 0}`
				: res.error || 'VK Teams недоступен';
		} catch (e) {
			teamsTestOk = false;
			teamsTestMsg = e instanceof APIError ? e.message : 'Ошибка проверки VK Teams';
		} finally {
			testingTeams = false;
		}
	}

	async function handleDecode() {
		decoded = null;
		decodeErr = '';
		const val = rawLink.trim();
		if (!val) return;
		try {
			decoded = await api.decodeLink(val);
			if (!cliName && decoded.name) cliName = decoded.name;
			if (!cliName) cliName = `${decoded.engine}-${decoded.host.split('.')[0]}`;
			const suggestedW = Number(decoded.suggestedClientConf?.workers ?? 0);
			cliWorkers = suggestedW > 0 ? suggestedW : archDefaultWorkers();
			if (decoded.hasServerBinding) {
				cliAuthMode = 'server_binding';
			} else if (accounts.length === 0) {
				cliAuthMode = 'vk_teams';
			} else {
				cliAuthMode = decoded.suggestedAuthMode;
			}
		} catch (e) {
			decodeErr = e instanceof APIError ? e.message : 'Не удалось разобрать ссылку';
		}
	}

	function togglePolicy(id: string) {
		if (selectedPolicies.includes(id)) {
			selectedPolicies = selectedPolicies.filter((p) => p !== id);
		} else {
			selectedPolicies = [...selectedPolicies, id];
		}
	}

	function toggleEditPolicy(id: string) {
		if (editPolicies.includes(id)) {
			editPolicies = editPolicies.filter((p) => p !== id);
		} else {
			editPolicies = [...editPolicies, id];
		}
	}

	async function createClient(e: SubmitEvent) {
		e.preventDefault();
		if (!decoded) return;
		creating = true;
		try {
			const cfg = { ...decoded.suggestedClientConf, workers: Number(cliWorkers) };
			await api.createInstance({
				name: cliName.trim() || decoded.name || 'client',
				role: 'client',
				engine: decoded.engine,
				enabled: true,
				ifaceMode: 'rawtun',
				policies: selectedPolicies,
				authMode: cliAuthMode,
				accountIds: cliAuthMode === 'local_account' && selectedAccId ? [selectedAccId] : [],
				config: cfg
			});
			addDlg?.close();
			rawLink = '';
			decoded = null;
			cliName = '';
			selectedPolicies = [];
			app.notify('Клиент создан');
			await load();
		} catch (err) {
			app.notify(err instanceof APIError ? err.message : 'Ошибка создания клиента');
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
				policies: editPolicies,
				authMode: editAuthMode,
				accountIds: editAuthMode === 'local_account' && editAccId ? [editAccId] : [],
				config: { workers: Number(editWorkers) }
			});
			editDlg?.close();
			app.notify('Настройки клиента обновлены');
			await load();
		} catch (err) {
			app.notify(err instanceof APIError ? err.message : 'Ошибка сохранения клиента');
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
			app.notify(e instanceof APIError ? e.message : 'Ошибка переключения');
		}
	}

	async function openLogs(c: InstanceView) {
		logTitle = `${c.name} (${c.id})`;
		try {
			const res = await api.instanceLogs(c.id, 200);
			logLines = res.lines ?? [];
		} catch {
			logLines = [];
		}
		logDlg?.showModal();
	}

	async function removeClient(id: string) {
		try {
			await api.deleteInstance(id);
			app.notify('Клиент удалён');
			await load();
		} catch (e) {
			app.notify(e instanceof APIError ? e.message : 'Ошибка удаления');
		}
	}
</script>

<div class="flex flex-col gap-4">
	<div class="flex items-center justify-between flex-wrap gap-2">
		<div class="text-xs" style="color: var(--text-muted);">
			Рекомендуемое число потоков для этого роутера ({app.systemInfo?.goArch ?? '—'}):
			<strong class="mono" style="color: var(--text);">{archDefaultWorkers()}</strong>
		</div>
		<button type="button" class="kl-btn kl-btn-primary" onclick={openAdd}>
			+ Подключить по ссылке
		</button>
	</div>

	{#if loading}
		<div class="kl-card p-6 text-xs" style="color: var(--text-muted);">Загрузка…</div>
	{:else if clients.length === 0}
		<div class="kl-card p-6 text-xs" style="color: var(--text-muted);">
			Клиентов пока нет. Нажмите «+ Подключить по ссылке», чтобы вставить mrtt://, qwdtt:// или wdtt://.
		</div>
	{:else}
		{#each clients as c (c.id)}
			<article class="kl-card overflow-hidden">
				<div class="px-4 py-3 border-b flex items-center justify-between flex-wrap gap-2" style="border-color: var(--border);">
					<div class="flex items-center gap-2 flex-wrap">
						<h2 class="text-sm font-semibold m-0">{c.name}</h2>
						<span class="kl-badge" style="background: var(--accent-soft); color: var(--accent);">{c.engine.toUpperCase()}</span>
						{#if c.ndmsIface}<span class="kl-badge mono" style="background: var(--surface-2); color: var(--text-muted);">{c.ndmsIface}</span>{/if}
						<span class="kl-badge mono" style="background: var(--surface-2); color: var(--text-muted);">потоки: {Number(c.config?.workers ?? archDefaultWorkers())}</span>
						<span
							class="kl-badge"
							style="
								background: {c.runtime.state === 'up' ? 'var(--ok-soft)' : c.runtime.state === 'error' ? 'var(--err-soft)' : 'var(--surface-2)'};
								color: {c.runtime.state === 'up' ? 'var(--ok)' : c.runtime.state === 'error' ? 'var(--err)' : 'var(--text-muted)'};
							"
						>
							{c.runtime.state}
						</span>
					</div>
					<button type="button" class="kl-btn !py-1 !px-2.5 !text-xs" onclick={() => toggleEnabled(c)}>
						{c.enabled ? 'Остановить' : 'Запустить'}
					</button>
				</div>
				<div class="p-4 grid grid-cols-1 sm:grid-cols-3 gap-3 text-xs">
					<div>
						<div style="color: var(--text-muted);">Авторизация TURN</div>
						<div class="font-medium mt-0.5">
							{#if c.authMode === 'server_binding'}
								Server-Binding (без аккаунта)
							{:else if c.authMode === 'vk_teams'}
								VK Teams (анонимно, без аккаунта VK)
							{:else}
								Локальный TURN Broker ({c.accountIds?.join(', ') || '—'})
							{/if}
						</div>
					</div>
					<div>
						<div style="color: var(--text-muted);">Интерфейс / IP</div>
						<div class="mono font-medium mt-0.5">{c.kernelIface || '—'} · {c.runtime.ip || 'ожидание'}</div>
					</div>
					<div>
						<div style="color: var(--text-muted);">Политики Keenetic</div>
						<div class="font-medium mt-0.5">{c.policies?.length ? c.policies.join(', ') : 'Не привязаны'}</div>
					</div>
				</div>
				{#if c.runtime.lastError}
					<div class="px-4 pb-3 text-xs" style="color: var(--err);">{c.runtime.lastError}</div>
				{/if}
				<div class="px-4 py-2.5 border-t flex justify-end gap-2" style="background: var(--surface-2); border-color: var(--border);">
					<button type="button" class="kl-btn !py-1 !px-2.5 !text-xs" onclick={() => openEdit(c)}>Изменить</button>
					<button type="button" class="kl-btn !py-1 !px-2.5 !text-xs" onclick={() => api.restartInstance(c.id).then(load)}>Перезапустить</button>
					<button type="button" class="kl-btn !py-1 !px-2.5 !text-xs" onclick={() => openLogs(c)}>Логи</button>
					<button type="button" class="kl-btn !py-1 !px-2.5 !text-xs" style="color: var(--err);" onclick={() => removeClient(c.id)}>Удалить</button>
				</div>
			</article>
		{/each}
	{/if}
</div>

<dialog
	bind:this={addDlg}
	aria-labelledby="addCliTitle"
	class="p-0 rounded-[10px] border w-[min(540px,calc(100vw-24px))] m-auto"
	style="background: var(--surface); color: var(--text); border-color: var(--border);"
>
	<div class="px-4 py-3 border-b flex items-center justify-between" style="border-color: var(--border);">
		<h1 id="addCliTitle" class="text-base font-bold m-0">Подключить клиент по ссылке</h1>
		<button type="button" class="kl-btn !py-1 !px-2 !text-xs" onclick={() => addDlg?.close()}>Закрыть</button>
	</div>
	<form onsubmit={createClient} class="p-4 flex flex-col gap-3">
		<div class="flex flex-col gap-1">
			<label for="rawLink" class="text-xs font-semibold">Ссылка mrtt://, qwdtt:// или wdtt://</label>
			<textarea id="rawLink" class="kl-input mono min-h-[72px]" bind:value={rawLink} oninput={handleDecode} required></textarea>
		</div>

		{#if decodeErr}
			<div class="text-xs px-3 py-2 rounded-md" style="background: var(--warn-soft); color: var(--warn);">{decodeErr}</div>
		{/if}

		{#if decoded}
			<div
				class="text-xs px-3 py-2 rounded-md border"
				style="background: {decoded.hasServerBinding ? 'var(--ok-soft)' : 'var(--accent-soft)'}; border-color: var(--border);"
			>
				<div class="font-semibold">
					{decoded.engine.toUpperCase()} · {decoded.host}:{decoded.peerPort}
					{#if decoded.hasServerBinding}
						— Поддерживает Server-Binding
					{:else}
						— Можно использовать VK Teams (без аккаунта) или локальный VK/MAX
					{/if}
				</div>
			</div>

			<div class="grid grid-cols-1 sm:grid-cols-2 gap-3">
				<div class="flex flex-col gap-1">
					<label for="cliName" class="text-xs font-semibold">Название</label>
					<input id="cliName" class="kl-input" type="text" bind:value={cliName} required />
				</div>
				<div class="flex flex-col gap-1">
					<label for="cliWorkers" class="text-xs font-semibold">Потоки (-n, кратно 9)</label>
					<div class="flex gap-1.5">
						<input id="cliWorkers" class="kl-input mono w-20" type="number" min="9" max="72" step="9" bind:value={cliWorkers} />
						<div class="flex gap-1">
							{#each WORKER_PRESETS as n}
								<button
									type="button"
									class="kl-btn !py-1 !px-2 !text-xs mono"
									style={cliWorkers === n ? 'background: var(--accent-soft); color: var(--accent); border-color: var(--accent);' : ''}
									onclick={() => (cliWorkers = n)}
								>{n}</button>
							{/each}
						</div>
					</div>
					<span class="text-[11px]" style="color: var(--text-muted);">
						MIPS: оптимально 9 · ARM64: 27 (рек. для этого роутера: {archDefaultWorkers()})
					</span>
				</div>
			</div>

			<div class="flex flex-col gap-1">
				<label for="cliAuthMode" class="text-xs font-semibold">Источник TURN-кредов</label>
				<div class="flex gap-2">
					<select id="cliAuthMode" class="kl-input flex-1" bind:value={cliAuthMode}>
						{#if decoded.hasServerBinding}
							<option value="server_binding">Server-Binding (от сервера, без аккаунта)</option>
						{/if}
						<option value="vk_teams">VK Teams (анонимно, без аккаунта VK)</option>
						<option value="local_account" disabled={accounts.length === 0}>
							Локальный аккаунт VK / MAX из Vault{accounts.length === 0 ? ' (нет аккаунтов)' : ''}
						</option>
					</select>
					{#if cliAuthMode === 'vk_teams'}
						<button type="button" class="kl-btn !py-1.5 !px-3 !text-xs whitespace-nowrap" disabled={testingTeams} onclick={runVKTeamsTest}>
							{testingTeams ? 'Проверка…' : 'Проверить'}
						</button>
					{/if}
				</div>
				{#if cliAuthMode === 'vk_teams'}
					<span class="text-[11px]" style="color: {teamsTestOk === true ? 'var(--ok)' : teamsTestOk === false ? 'var(--err)' : 'var(--text-muted)'};">
						{teamsTestMsg || 'Гостевой звонок VK Teams (~8 ч), не требует аккаунта VK и ссылок на звонки.'}
					</span>
				{/if}
			</div>

			{#if cliAuthMode === 'local_account'}
				<div class="flex flex-col gap-1">
					<label for="cliAcc" class="text-xs font-semibold">Аккаунт VK / MAX из Vault</label>
					<select id="cliAcc" class="kl-input" bind:value={selectedAccId} required>
						{#each accounts as a}
							<option value={a.id}>{a.label} ({a.id}, {a.provider.toUpperCase()})</option>
						{/each}
					</select>
				</div>
			{/if}

			{#if policies.length > 0}
				<div class="flex flex-col gap-1">
					<span class="text-xs font-semibold">Политики Keenetic</span>
					<div class="flex flex-wrap gap-2">
						{#each policies as p}
							<label class="text-xs flex items-center gap-1.5 px-2.5 py-1 rounded border cursor-pointer" style="border-color: var(--border-strong);">
								<input type="checkbox" checked={selectedPolicies.includes(p.id)} onchange={() => togglePolicy(p.id)} />
								{p.id} {p.description ? `· ${p.description}` : ''}
							</label>
						{/each}
					</div>
				</div>
			{/if}
		{/if}

		<div class="flex justify-end gap-2 pt-2">
			<button type="button" class="kl-btn" onclick={() => addDlg?.close()}>Отмена</button>
			<button type="submit" class="kl-btn kl-btn-primary" disabled={!decoded || creating}>
				{creating ? 'Создание…' : 'Создать и запустить'}
			</button>
		</div>
	</form>
</dialog>

<dialog
	bind:this={editDlg}
	aria-labelledby="editCliTitle"
	class="p-0 rounded-[10px] border w-[min(500px,calc(100vw-24px))] m-auto"
	style="background: var(--surface); color: var(--text); border-color: var(--border);"
>
	<div class="px-4 py-3 border-b flex items-center justify-between" style="border-color: var(--border);">
		<h1 id="editCliTitle" class="text-base font-bold m-0">Редактировать клиент</h1>
		<button type="button" class="kl-btn !py-1 !px-2 !text-xs" onclick={() => editDlg?.close()}>Закрыть</button>
	</div>
	<form onsubmit={saveEdit} class="p-4 flex flex-col gap-3">
		<div class="flex flex-col gap-1">
			<label for="editCliName" class="text-xs font-semibold">Название</label>
			<input id="editCliName" class="kl-input" type="text" bind:value={editName} required />
		</div>
		<div class="flex flex-col gap-1">
			<label for="editCliWorkers" class="text-xs font-semibold">Потоки (-n, кратно 9)</label>
			<div class="flex gap-1.5 items-center flex-wrap">
				<input id="editCliWorkers" class="kl-input mono w-24" type="number" min="9" max="72" step="9" bind:value={editWorkers} />
				{#each WORKER_PRESETS as n}
					<button
						type="button"
						class="kl-btn !py-1 !px-2.5 !text-xs mono"
						style={editWorkers === n ? 'background: var(--accent-soft); color: var(--accent); border-color: var(--accent);' : ''}
						onclick={() => (editWorkers = n)}
					>{n}</button>
				{/each}
			</div>
			<span class="text-[11px]" style="color: var(--text-muted);">
				Рекомендуется для этого роутера: {archDefaultWorkers()} (MIPS → 9, ARM64 → 27). Запущенный клиент перезапустится.
			</span>
		</div>
		<div class="flex flex-col gap-1">
			<label for="editCliAuthMode" class="text-xs font-semibold">Источник TURN-кредов</label>
			<div class="flex gap-2">
				<select id="editCliAuthMode" class="kl-input flex-1" bind:value={editAuthMode}>
					{#if editHasSA || editAuthMode === 'server_binding'}
						<option value="server_binding">Server-Binding (от сервера)</option>
					{/if}
					<option value="vk_teams">VK Teams (анонимно, без аккаунта VK)</option>
					<option value="local_account" disabled={accounts.length === 0}>
						Локальный аккаунт VK / MAX из Vault{accounts.length === 0 ? ' (нет аккаунтов)' : ''}
					</option>
				</select>
				{#if editAuthMode === 'vk_teams'}
					<button type="button" class="kl-btn !py-1.5 !px-3 !text-xs whitespace-nowrap" disabled={testingTeams} onclick={runVKTeamsTest}>
						{testingTeams ? 'Проверка…' : 'Проверить'}
					</button>
				{/if}
			</div>
			{#if editAuthMode === 'vk_teams' && teamsTestMsg}
				<span class="text-[11px]" style="color: {teamsTestOk ? 'var(--ok)' : 'var(--err)'};">{teamsTestMsg}</span>
			{/if}
		</div>
		{#if editAuthMode === 'local_account' && accounts.length > 0}
			<div class="flex flex-col gap-1">
				<label for="editCliAcc" class="text-xs font-semibold">Аккаунт VK / MAX из Vault</label>
				<select id="editCliAcc" class="kl-input" bind:value={editAccId}>
					{#each accounts as a}
						<option value={a.id}>{a.label} ({a.id}, {a.provider.toUpperCase()})</option>
					{/each}
				</select>
			</div>
		{/if}
		{#if policies.length > 0}
			<div class="flex flex-col gap-1">
				<span class="text-xs font-semibold">Политики Keenetic</span>
				<div class="flex flex-wrap gap-2">
					{#each policies as p}
						<label class="text-xs flex items-center gap-1.5 px-2.5 py-1 rounded border cursor-pointer" style="border-color: var(--border-strong);">
							<input type="checkbox" checked={editPolicies.includes(p.id)} onchange={() => toggleEditPolicy(p.id)} />
							{p.id} {p.description ? `· ${p.description}` : ''}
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
	bind:this={logDlg}
	aria-labelledby="logDlgTitle"
	class="p-0 rounded-[10px] border w-[min(640px,calc(100vw-24px))] m-auto"
	style="background: var(--surface); color: var(--text); border-color: var(--border);"
>
	<div class="px-4 py-3 border-b flex items-center justify-between" style="border-color: var(--border);">
		<h1 id="logDlgTitle" class="text-base font-bold m-0">Логи: {logTitle}</h1>
		<button type="button" class="kl-btn !py-1 !px-2 !text-xs" onclick={() => logDlg?.close()}>Закрыть</button>
	</div>
	<div class="p-4">
		<pre class="mono text-xs p-3 rounded-md overflow-auto max-h-[360px] m-0" style="background: #0b0f17; color: #e2e8f0;">{logLines.length ? logLines.join('\n') : 'Лог пуст'}</pre>
	</div>
</dialog>
