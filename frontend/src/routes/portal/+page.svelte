<script lang="ts">
	import { onMount } from 'svelte';
	import { api, type HubNodeView, type HubPortalNodeView, type HubPortalView, type NodeService } from '$lib/api';
	import { app } from '$lib/app.svelte';
	import { copyText } from '$lib/clipboard';
	import { theme } from '$lib/theme.svelte';
	import CopyButton from '$lib/components/ui/CopyButton.svelte';
	import Icon from '$lib/components/ui/Icon.svelte';
	import ServiceIcon from '$lib/features/hub/ServiceIcon.svelte';
	import Uptime from '$lib/features/hub/Uptime.svelte';
	import { serviceLink, virtualSource } from '$lib/features/hub/services';
	import { getErrorMessage } from '$lib/utils/errors';
	import { stripMask } from '$lib/utils/format';

	let portal = $state<HubPortalView | null>(null);
	let loading = $state(true);
	let refreshing = $state(false);
	let error = $state('');
	let tab = $state<0 | 1>(0); // 0 = Ссылки, 1 = Моя сеть
	let query = $state('');
	let nodeFilter = $state('all');
	let groupByNode = $state(loadGrouped());
	let favorites = $state<string[]>(loadFavorites());

	function loadGrouped(): boolean {
		try {
			const raw = localStorage.getItem('kl_portal_grouped');
			return raw === null ? true : raw === '1';
		} catch {
			return true;
		}
	}

	function toggleGrouped() {
		groupByNode = !groupByNode;
		try {
			localStorage.setItem('kl_portal_grouped', groupByNode ? '1' : '0');
		} catch {
			// игнорируем ошибки storage
		}
	}

	function loadFavorites(): string[] {
		try {
			const raw = localStorage.getItem('kl_portal_favs');
			return raw ? JSON.parse(raw) : [];
		} catch {
			return [];
		}
	}

	function toggleFavorite(key: string) {
		favorites = favorites.includes(key) ? favorites.filter((k) => k !== key) : [...favorites, key];
		try {
			localStorage.setItem('kl_portal_favs', JSON.stringify(favorites));
		} catch {
			// игнорируем ошибки storage
		}
	}

	async function loadPortal(silent = false) {
		if (!silent) loading = true;
		refreshing = true;
		error = '';
		try {
			const res = await api.hubPortal();
			if (!res || !res.hubName) {
				throw new Error('Сервер вернул пустой ответ портала. Обновите страницу.');
			}
			portal = res;
		} catch (err) {
			error = getErrorMessage(err);
		} finally {
			loading = false;
			refreshing = false;
		}
	}

	onMount(() => {
		void loadPortal(false);
		const onVisible = () => {
			if (document.visibilityState === 'visible') {
				void loadPortal(true);
			}
		};
		document.addEventListener('visibilitychange', onVisible);
		return () => document.removeEventListener('visibilitychange', onVisible);
	});

	function toNodeView(p: HubPortalView): HubNodeView {
		return {
			id: 'hub',
			name: p.hubName,
			kind: 'keenloom',
			enabled: true,
			online: true,
			transport: 'ndms-wg',
			tunnelIp: p.hubTunnelIp,
			profile: 'bidirectional',
			allowSpokeToSpoke: false,
			approvedSubnets: p.hubLocalSubnets,
			subnetNames: p.hubSubnetNames,
			virtualSubnet: p.hubVirtualSubnet,
			services: p.hubServices ?? [],
			meta: {
				displayModel: p.hubModel,
				osVersion: p.hubOsVersion,
				remoteAdmin: p.showAdminLinks,
				keenloomPort: p.hubKeenloomPort,
				ndmsHttpPort: p.hubNdmsHttpPort
			}
		};
	}

	function peerToNodeView(n: HubPortalNodeView): HubNodeView {
		return {
			id: n.id,
			name: n.name,
			kind: n.kind,
			enabled: true,
			online: n.online,
			transport: 'ndms-wg',
			tunnelIp: n.tunnelIp,
			profile: n.profile,
			allowSpokeToSpoke: false,
			approvedSubnets: n.approvedSubnets,
			subnetNames: n.subnetNames,
			virtualSubnet: n.virtualSubnet,
			virtualSourceBridge: n.virtualSourceBridge,
			virtualSourceCidr: n.virtualSourceCidr,
			services: n.services ?? [],
			minutesUp: n.minutesUp,
			observedMin: n.observedMin,
			meta: {
				displayModel: n.model,
				osVersion: n.osVersion,
				keenloomVer: n.keenloomVer,
				remoteAdmin: Boolean(n.remoteAdmin),
				keenloomPort: n.keenloomPort,
				ndmsHttpPort: n.ndmsHttpPort
			}
		};
	}

	const allNodes = $derived.by<HubNodeView[]>(() => {
		if (!portal) return [];
		return [toNodeView(portal), ...(portal.nodes ?? []).map(peerToNodeView)];
	});

	const nodesWithServices = $derived(allNodes.filter((n) => (n.services ?? []).length > 0));
	const effectiveNodeFilter = $derived(
		nodeFilter !== 'all' && nodesWithServices.some((n) => n.id === nodeFilter) ? nodeFilter : 'all'
	);

	const allServices = $derived(
		allNodes.flatMap((node) =>
			(node.services ?? []).map((service) => {
				const link = serviceLink(node, service);
				const key = JSON.stringify([node.id, service.name, service.target ?? '', service.ip ?? '', service.port ?? 0]);
				return { node, service, key, link, starred: favorites.includes(key) };
			})
		)
	);

	const matchedServices = $derived(
		allServices.filter(({ node, service }) => {
			if (effectiveNodeFilter !== 'all' && node.id !== effectiveNodeFilter) return false;
			const haystack = `${node.name} ${service.name}`.toLowerCase();
			return query
				.trim()
				.toLowerCase()
				.split(/\s+/)
				.every((word) => haystack.includes(word));
		})
	);

	const favoriteServices = $derived(matchedServices.filter((item) => item.starred));
	const regularServices = $derived(matchedServices.filter((item) => !item.starred));
	const groupedRegularServices = $derived.by(() => {
		const groups: { node: HubNodeView; items: typeof regularServices }[] = [];
		const byId = new Map<string, (typeof groups)[number]>();
		for (const item of regularServices) {
			let g = byId.get(item.node.id);
			if (!g) {
				g = { node: item.node, items: [] };
				byId.set(item.node.id, g);
				groups.push(g);
			}
			g.items.push(item);
		}
		return groups;
	});

	async function openService(node: HubNodeView, service: NodeService) {
		const link = serviceLink(node, service);
		if (link.error) {
			app.notifyError(link.error);
			return;
		}
		if (link.copy) {
			const ok = await copyText(link.copy);
			if (ok) app.notifySuccess('Команда скопирована в буфер обмена');
			else app.notifyError('Не удалось скопировать');
			return;
		}
		if (link.href) {
			window.open(link.href, '_blank', 'noopener,noreferrer');
		}
	}

	function adminHref(node: HubNodeView, kind: 'kl' | 'os'): string | null {
		if (!portal?.showAdminLinks) return null;
		const ip = stripMask(node.tunnelIp);
		if (!ip) return null;
		if (kind === 'kl') {
			const port = node.meta?.keenloomPort;
			if (!port) return null;
			return `http://${ip}:${port}/`;
		}
		const port = node.meta?.ndmsHttpPort;
		if (!port) return null;
		return port === 80 ? `http://${ip}/` : `http://${ip}:${port}/`;
	}

	function subnetLabel(node: HubNodeView, cidr: string): string {
		return node.subnetNames?.[cidr] || cidr;
	}
</script>

<svelte:head>
	<title>{portal ? `${portal.hubName} — Портал Хаба` : 'Портал Хаба Keenloom'}</title>
	<link rel="manifest" href="/portal.webmanifest" />
	<meta name="apple-mobile-web-app-capable" content="yes" />
	<meta name="apple-mobile-web-app-title" content={portal?.hubName || 'Хаб Keenloom'} />
</svelte:head>

<div class="kl-portal-shell">
	<header class="kl-portal-head">
		<div class="kl-portal-brand">
			<span class="kl-portal-logo"><Icon name="hub" size={18} /></span>
			<div class="min-w-0">
				<h1 class="kl-portal-title">{portal?.hubName || 'Портал Хаба'}</h1>
				{#if portal?.viewerName}
					<div class="kl-portal-sub">{portal.viewerName}</div>
				{/if}
			</div>
		</div>
		<div class="flex items-center gap-1.5">
			<button
				type="button"
				class="kl-icon-btn"
				title="Обновить"
				aria-label="Обновить данные портала"
				disabled={refreshing}
				onclick={() => void loadPortal(true)}
			>
				<Icon name="refresh" size={16} />
			</button>
			<button
				type="button"
				class="kl-icon-btn"
				title="Сменить тему"
				aria-label="Переключить светлую и тёмную тему"
				onclick={() => theme.toggleQuick()}
			>
				<Icon name={theme.effective === 'dark' ? 'sun' : 'moon'} size={16} />
			</button>
		</div>
	</header>

	{#if loading}
		<div class="kl-card p-6 text-center kl-hint" role="status">Загрузка портала…</div>
	{:else if error || !portal}
		<div class="kl-card p-6 flex flex-col gap-3">
			<div class="text-[15px] font-semibold">Портал недоступен</div>
			<p class="kl-hint m-0">{error || 'Не удалось загрузить данные Хаба.'}</p>
			<p class="kl-hint m-0 text-[13px]">
				Убедитесь, что на устройстве включён туннель WireGuard / AmneziaWG к Хабу, или войдите в панель Keenloom.
			</p>
			<div class="flex flex-wrap gap-2 pt-1">
				<button type="button" class="kl-btn kl-btn-primary" onclick={() => void loadPortal(false)}>Повторить</button>
				<a href="/" class="kl-btn">Войти в Keenloom</a>
			</div>
		</div>
	{:else}
		<div class="kl-tablist" role="tablist" aria-label="Разделы портала">
			<button
				type="button"
				class="kl-tab"
				role="tab"
				aria-selected={tab === 0}
				onclick={() => (tab = 0)}
			>
				Ссылки
				{#if allServices.length}<span class="kl-tab-count tabular">{allServices.length}</span>{/if}
			</button>
			<button
				type="button"
				class="kl-tab"
				role="tab"
				aria-selected={tab === 1}
				onclick={() => (tab = 1)}
			>
				Моя сеть
				<span class="kl-tab-count tabular">{allNodes.length}</span>
			</button>
		</div>

		{#if tab === 0}
			<div class="flex flex-col gap-4">
				{#if allServices.length > 0}
					<div class="flex flex-wrap items-center gap-2">
						<div class="relative flex-1 min-w-[200px]">
							<input
								class="kl-input"
								type="search"
								placeholder="Поиск сервиса или роутера…"
								aria-label="Поиск по ссылкам"
								bind:value={query}
							/>
						</div>
						{#if nodesWithServices.length > 1}
							<select class="kl-select kl-portal-filter" aria-label="Фильтр по узлу" bind:value={nodeFilter}>
								<option value="all">Все узлы</option>
								{#each nodesWithServices as n (n.id)}
									<option value={n.id}>{n.name}</option>
								{/each}
							</select>
							<label class="flex items-center gap-2 text-[13px] text-muted cursor-pointer px-1">
								<input type="checkbox" switch checked={groupByNode} onchange={toggleGrouped} />
								<span>По узлам</span>
							</label>
						{/if}
					</div>
				{/if}

				{#if allServices.length === 0}
					<div class="kl-card p-6 text-center kl-hint">
						В Хабе пока не добавлены ссылки на сервисы. Добавить их можно в панели администратора Хаба.
					</div>
				{:else if matchedServices.length === 0}
					<div class="kl-card p-6 text-center flex flex-col items-center gap-3">
						<span class="kl-hint">По запросу ничего не найдено.</span>
						<button type="button" class="kl-btn kl-btn-sm" onclick={() => { query = ''; nodeFilter = 'all'; }}>
							Сбросить фильтр
						</button>
					</div>
				{:else}
					{#if favoriteServices.length > 0}
						<section class="flex flex-col gap-2">
							<div class="kl-portal-sec-title">Избранное</div>
							<div class="kl-portal-grid">
								{#each favoriteServices as item (item.key)}
									{@render serviceTile(item)}
								{/each}
							</div>
						</section>
					{/if}

					{#if regularServices.length > 0}
						{#if groupByNode && nodesWithServices.length > 1 && effectiveNodeFilter === 'all'}
							{#each groupedRegularServices as group (group.node.id)}
								<section class="flex flex-col gap-2">
									<div class="kl-portal-sec-title">{group.node.name}</div>
									<div class="kl-portal-grid">
										{#each group.items as item (item.key)}
											{@render serviceTile(item)}
										{/each}
									</div>
								</section>
							{/each}
						{:else}
							<div class="kl-portal-grid">
								{#each regularServices as item (item.key)}
									{@render serviceTile(item)}
								{/each}
							</div>
						{/if}
					{/if}
				{/if}
			</div>
		{:else}
			<div class="flex flex-col gap-3">
				{#each allNodes as n (n.id)}
					{@const isHub = n.id === 'hub'}
					{@const klHref = adminHref(n, 'kl')}
					{@const osHref = adminHref(n, 'os')}
					{@const nets = n.profile === 'admin_only' ? [] : n.approvedSubnets ?? []}
					<div class="kl-card p-4 flex flex-col gap-3">
						<div class="flex items-start justify-between gap-3">
							<div class="flex items-center gap-3 min-w-0">
								<span
									class="kl-portal-node-icon"
									class:is-up={n.online}
									class:is-down={!n.online}
									title={n.online ? 'В сети' : 'Не в сети'}
								>
									<Icon name={isHub ? 'hub' : 'network'} size={18} />
								</span>
								<div class="min-w-0">
									<div class="flex items-center gap-1.5 flex-wrap">
										<strong class="text-[15px]">{n.name}</strong>
										{#if isHub}<span class="kl-badge">Хаб</span>{/if}
										{#if !isHub && n.kind === 'manual_router'}<span class="kl-badge">Без Keenloom</span>{/if}
									</div>
									<div class="flex items-center gap-2 flex-wrap text-[12.5px] text-muted mt-0.5">
										<CopyButton value={stripMask(n.tunnelIp)} muted />
										{#if n.meta?.displayModel}<span>· {n.meta.displayModel}</span>{/if}
									</div>
								</div>
							</div>

							{#if (klHref || osHref) && (isHub || (n.online && n.meta?.remoteAdmin))}
								<div class="flex items-center gap-1.5 shrink-0">
									{#if klHref}
										<a href={klHref} target="_blank" rel="noopener noreferrer" class="kl-btn kl-btn-sm">
											KL <Icon name="external" size={13} />
										</a>
									{/if}
									{#if osHref}
										<a href={osHref} target="_blank" rel="noopener noreferrer" class="kl-btn kl-btn-sm">
											OS <Icon name="external" size={13} />
										</a>
									{/if}
								</div>
							{/if}
						</div>

						{#if !isHub && (!n.kind || n.kind === 'keenloom')}
							<Uptime values={n.minutesUp} observed={n.observedMin} />
						{/if}

						{#if nets.length > 0 || n.virtualSubnet}
							<div class="flex flex-wrap gap-1.5">
								{#each nets as cidr}
									{@const mapped = virtualSource(n) === cidr && n.virtualSubnet}
									<span class="kl-portal-chip">
										<span>{subnetLabel(n, cidr)}</span>
										<CopyButton value={mapped ? mapped : cidr} muted />
									</span>
								{/each}
							</div>
						{/if}

						{#if (n.services ?? []).length > 0}
							<div class="flex flex-wrap gap-2 pt-1 border-t border-border">
								{#each n.services ?? [] as s}
									<button type="button" class="kl-btn kl-btn-sm" onclick={() => void openService(n, s)}>
										<ServiceIcon icon={s.icon} />
										<span>{s.name}</span>
									</button>
								{/each}
							</div>
						{/if}
					</div>
				{/each}
			</div>
		{/if}
	{/if}
</div>

{#snippet serviceTile(item: (typeof allServices)[number])}
	<div class="kl-card kl-portal-tile">
		<button type="button" class="kl-portal-tile-main" onclick={() => void openService(item.node, item.service)}>
			<span class="kl-portal-tile-icon"><ServiceIcon icon={item.service.icon} /></span>
			<span class="min-w-0 flex-1 text-left">
				<span class="block text-[14px] font-medium truncate">{item.service.name}</span>
				<span class="block text-[12px] text-muted truncate">
					{item.node.name}
					{#if item.link.error}· {item.link.error}{/if}
				</span>
			</span>
			{#if !item.link.error}
				<Icon name={item.link.copy ? 'copy' : 'external'} size={15} />
			{/if}
		</button>
		<button
			type="button"
			class="kl-icon-btn kl-portal-star"
			class:is-starred={item.starred}
			title={item.starred ? 'Убрать из избранного' : 'В избранное'}
			aria-label={item.starred ? `Убрать ${item.service.name} из избранного` : `Добавить ${item.service.name} в избранное`}
			onclick={() => toggleFavorite(item.key)}
		>
			{item.starred ? '★' : '☆'}
		</button>
	</div>
{/snippet}

<style>
	.kl-portal-shell {
		max-width: 820px;
		margin: 0 auto;
		padding: 16px;
		min-height: 100dvh;
		display: flex;
		flex-direction: column;
		gap: 14px;
	}
	.kl-portal-head {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 12px;
	}
	.kl-portal-brand {
		display: flex;
		align-items: center;
		gap: 10px;
		min-width: 0;
	}
	.kl-portal-logo {
		width: 36px;
		height: 36px;
		border-radius: var(--radius-lg);
		background: var(--accent-soft);
		color: var(--accent);
		display: grid;
		place-items: center;
		flex-shrink: 0;
	}
	.kl-portal-title {
		margin: 0;
		font-size: 18px;
		font-weight: 600;
		line-height: 1.2;
		white-space: nowrap;
		overflow: hidden;
		text-overflow: ellipsis;
	}
	.kl-portal-sub {
		font-size: 12.5px;
		color: var(--text-muted);
	}
	.kl-portal-filter {
		width: auto;
		min-width: 140px;
	}
	.kl-portal-sec-title {
		font-size: 12.5px;
		font-weight: 600;
		color: var(--text-muted);
		text-transform: uppercase;
		letter-spacing: 0.03em;
	}
	.kl-portal-grid {
		display: grid;
		grid-template-columns: repeat(auto-fill, minmax(240px, 1fr));
		gap: 10px;
	}
	.kl-portal-tile {
		display: flex;
		align-items: center;
		padding: 4px;
	}
	.kl-portal-tile-main {
		flex: 1;
		min-width: 0;
		display: flex;
		align-items: center;
		gap: 10px;
		padding: 8px 10px;
		background: transparent;
		border: 0;
		color: inherit;
		cursor: pointer;
		border-radius: var(--radius-md);
	}
	.kl-portal-tile-main:hover {
		background: var(--bg-hover);
	}
	.kl-portal-tile-icon {
		width: 32px;
		height: 32px;
		border-radius: var(--radius-md);
		background: var(--bg-subpanel);
		display: grid;
		place-items: center;
		flex-shrink: 0;
	}
	.kl-portal-star {
		font-size: 16px;
		color: var(--text-muted);
	}
	.kl-portal-star.is-starred {
		color: var(--warn);
	}
	.kl-portal-node-icon {
		width: 36px;
		height: 36px;
		border-radius: var(--radius-lg);
		display: grid;
		place-items: center;
		flex-shrink: 0;
		background: var(--bg-subpanel);
		color: var(--text-muted);
	}
	.kl-portal-node-icon.is-up {
		background: var(--ok-soft);
		color: var(--ok);
	}
	.kl-portal-node-icon.is-down {
		background: var(--err-soft);
		color: var(--err);
	}
	.kl-portal-chip {
		display: inline-flex;
		align-items: center;
		gap: 6px;
		padding: 3px 8px;
		border-radius: var(--radius-md);
		background: var(--bg-subpanel);
		font-size: 12.5px;
		color: var(--text-muted);
	}
</style>
