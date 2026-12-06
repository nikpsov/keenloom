<script lang="ts">
	import { onMount } from 'svelte';
	import { api, APIError, type AccountMeta, type InstanceView } from '$lib/api';
	import { app } from '$lib/app.svelte';

	let servers = $state<InstanceView[]>([]);
	let accounts = $state<AccountMeta[]>([]);
	let loading = $state(true);

	let addDlg: HTMLDialogElement | undefined;
	let srvName = $state('home-mrtt');
	let srvEngine = $state('mrtt');
	let srvHost = $state('');
	let srvUdp = $state(56000);
	let srvBind = $state(56002);
	let srvSubnet = $state('10.77.66.1/24');
	let srvAccIds = $state<string[]>([]);
	let creating = $state(false);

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

	onMount(() => {
		void load();
	});

	function toggleAcc(id: string) {
		if (srvAccIds.includes(id)) srvAccIds = srvAccIds.filter((x) => x !== id);
		else srvAccIds = [...srvAccIds, id];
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
					dns: '8.8.8.8'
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

	async function addUser(srv: InstanceView) {
		const name = `Клиент #${(srv.users?.length ?? 0) + 1}`;
		try {
			await api.addServerUser(srv.id, { name, maxWorkers: 9 });
			app.notify(`Пользователь «${name}» добавлен`);
			await load();
		} catch (e) {
			app.notify(e instanceof APIError ? e.message : 'Ошибка добавления пользователя');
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
	<div class="flex justify-end">
		<button type="button" class="kl-btn kl-btn-primary" onclick={() => addDlg?.showModal()}>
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
						<span class="kl-badge" style="background: {s.runtime.state === 'up' ? 'var(--ok-soft)' : 'var(--surface-2)'}; color: {s.runtime.state === 'up' ? 'var(--ok)' : 'var(--text-muted)'};">
							{s.runtime.state}
						</span>
					</div>
					<div class="flex items-center gap-2">
						<button type="button" class="kl-btn !py-1 !px-2.5 !text-xs" onclick={() => (s.enabled ? api.stopInstance(s.id) : api.startInstance(s.id)).then(load)}>
							{s.enabled ? 'Остановить' : 'Запустить'}
						</button>
						<button type="button" class="kl-btn kl-btn-primary !py-1 !px-2.5 !text-xs" onclick={() => addUser(s)}>
							+ Пользователь
						</button>
						<button type="button" class="kl-btn !py-1 !px-2.5 !text-xs" style="color: var(--err);" onclick={() => api.deleteInstance(s.id).then(load)}>
							Удалить
						</button>
					</div>
				</div>

				<div class="p-4 border-b text-xs grid grid-cols-1 sm:grid-cols-3 gap-3" style="border-color: var(--border);">
					<div>
						<div style="color: var(--text-muted);">Внешний хост</div>
						<div class="mono font-medium mt-0.5">{String(s.config?.externalHost ?? '—')}</div>
					</div>
					<div>
						<div style="color: var(--text-muted);">Порты / Подсеть</div>
						<div class="mono font-medium mt-0.5">UDP {String(s.config?.udpPort ?? 56000)} · TCP {String(s.config?.bindPort ?? 56002)} · {String(s.config?.subnet ?? '')}</div>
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
									<span class="mono ml-2" style="color: var(--text-muted);">воркеры: {u.maxWorkers}</span>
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
			</article>
		{/each}
	{/if}
</div>

<dialog
	bind:this={addDlg}
	aria-labelledby="addSrvTitle"
	class="p-0 rounded-[10px] border w-[min(540px,calc(100vw-24px))] m-auto"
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
				<select id="srvEng" class="kl-input" bind:value={srvEngine}>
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
			<div class="flex flex-col gap-1">
				<label for="srvBind" class="text-xs font-semibold">TCP порт Binding API</label>
				<input id="srvBind" class="kl-input mono" type="number" bind:value={srvBind} />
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
