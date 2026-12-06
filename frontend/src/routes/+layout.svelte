<script lang="ts">
	import '../app.css';
	import { onMount } from 'svelte';
	import { page } from '$app/state';
	import { APIError } from '$lib/api';
	import { app } from '$lib/app.svelte';
	import { theme } from '$lib/theme.svelte';
	import { ui } from '$lib/ui.svelte';

	let { children } = $props();

	let mobileOpen = $state(false);
	let loginUser = $state('admin');
	let loginPass = $state('');
	let loginBusy = $state(false);
	let loginErr = $state('');
	let retryCountdown = $state(0);

	const vkTurnRoutes = ['/clients', '/servers', '/accounts', '/cores'];
	const isVkTurn = $derived(vkTurnRoutes.includes(page.url.pathname));

	const vkTabs = $derived([
		{ href: '/clients', label: 'Клиенты', count: app.counts.clients },
		{ href: '/servers', label: 'Серверы', count: app.counts.servers },
		{ href: '/accounts', label: 'Аккаунты', count: app.counts.accounts },
		{
			href: '/cores',
			label: 'Ядра',
			count: app.counts.coreUpdates && app.counts.coreUpdates > 0 ? `${app.counts.coreUpdates} обн.` : null
		}
	]);

	const vkTotalTunnels = $derived(
		app.counts.clients !== null || app.counts.servers !== null
			? (app.counts.clients ?? 0) + (app.counts.servers ?? 0)
			: null
	);

	const pageMeta = $derived.by(() => {
		const path = page.url.pathname;
		if (vkTurnRoutes.includes(path)) {
			return {
				title: 'VK TURN',
				sub: 'Управление TURN-туннелями через VK Calls, VK Teams и MAX: клиенты, серверы раздачи, аккаунты и независимые ядра.',
				badge: 'MRTT + qWDTT'
			};
		}
		switch (path) {
			case '/':
				return {
					title: 'Обзор системы',
					sub: 'Состояние роутера, активные интерфейсы OpkgTun и интеграция с KeeneticOS.',
					badge: ''
				};
			case '/settings':
				return {
					title: 'Настройки',
					sub: 'Параметры интерфейса, ветки обновлений GitHub, доступ и системная диагностика.',
					badge: ''
				};
			case '/singbox':
				return {
					title: 'sing-box',
					sub: 'Будущий модуль VLESS / Reality / Hysteria2 и подписок в единой экосистеме KeenLoom.',
					badge: 'Скоро'
				};
			case '/wireguard':
				return {
					title: 'WireGuard / AmneziaWG',
					sub: 'Прямые WG/AWG интерфейсы и связка с серверами раздачи qWDTT.',
					badge: 'Скоро'
				};
			case '/routing':
				return {
					title: 'Политики и списки маршрутизации',
					sub: 'Распределение доменов, подсетей и устройств между интерфейсами OpkgTun и политиками KeeneticOS.',
					badge: 'Скоро'
				};
			default:
				return { title: 'KEENLOOM', sub: '', badge: '' };
		}
	});

	const routerModelLabel = $derived(
		app.systemInfo?.router?.model || app.systemInfo?.hostname || ''
	);

	onMount(() => {
		const stopTheme = theme.init();
		ui.init();
		void app.bootstrap();
		return () => {
			stopTheme();
			app.disconnectSSE();
		};
	});

	async function handleLogin(e: SubmitEvent) {
		e.preventDefault();
		if (loginBusy || retryCountdown > 0) return;
		loginBusy = true;
		loginErr = '';
		try {
			await app.login(loginUser.trim(), loginPass);
			loginPass = '';
		} catch (err) {
			if (err instanceof APIError) {
				loginErr = err.message;
				if (err.retryAfter && err.retryAfter > 0) {
					retryCountdown = err.retryAfter;
					const iv = setInterval(() => {
						retryCountdown = Math.max(0, retryCountdown - 1);
						if (retryCountdown === 0) clearInterval(iv);
					}, 1000);
				}
			} else {
				loginErr = 'Ошибка подключения к keenloom';
			}
		} finally {
			loginBusy = false;
		}
	}
</script>

{#if !app.authReady}
	<div class="min-h-[100dvh] grid place-items-center p-6">
		<div class="text-sm" style="color: var(--text-muted);">Загрузка keenloom…</div>
	</div>
{:else if !app.auth.authenticated}
	<main class="min-h-[100dvh] grid place-items-center p-4">
		<div class="kl-card w-full max-w-[390px] p-6">
			<div class="flex items-center gap-3 mb-5">
				<div class="w-9 h-9 rounded-lg grid place-items-center text-white font-extrabold tracking-wider" style="background: var(--accent);">
					K
				</div>
				<div>
					<h1 class="text-base font-bold leading-tight m-0 tracking-wide">KEENLOOM</h1>
					<p class="text-xs m-0 mt-0.5" style="color: var(--text-muted);">Учётная запись администратора Keenetic</p>
				</div>
			</div>

			<form onsubmit={handleLogin} class="flex flex-col gap-3.5">
				<div class="flex flex-col gap-1">
					<label for="loginUser" class="text-xs font-semibold">Логин роутера</label>
					<input
						id="loginUser"
						class="kl-input"
						type="text"
						autocomplete="username"
						bind:value={loginUser}
						required
					/>
				</div>

				<div class="flex flex-col gap-1">
					<label for="loginPass" class="text-xs font-semibold">Пароль роутера</label>
					<input
						id="loginPass"
						class="kl-input"
						type="password"
						autocomplete="current-password"
						placeholder="Введите пароль"
						bind:value={loginPass}
						required
					/>
				</div>

				{#if loginErr}
					<div class="text-xs px-3 py-2 rounded-md" style="background: var(--err-soft); color: var(--err);">
						{loginErr}{#if retryCountdown > 0} ({retryCountdown} с){/if}
					</div>
				{/if}

				<button type="submit" class="kl-btn kl-btn-primary w-full mt-1" disabled={loginBusy || retryCountdown > 0}>
					{#if loginBusy}Проверка…{:else if retryCountdown > 0}Подождите {retryCountdown} с{:else}Войти{/if}
				</button>
			</form>
		</div>
	</main>
{:else}
	<div class="kl-shell" class:is-collapsed={ui.sidebarCollapsed} class:is-drawer-open={mobileOpen}>
		<!-- Full-width KeeneticOS-style Top Bar -->
		<header class="kl-topbar">
			<div class="kl-topbar-left">
				<button
					type="button"
					class="kl-mobile-menu-btn"
					aria-label="Открыть меню навигации"
					onclick={() => (mobileOpen = !mobileOpen)}
				>
					<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round">
						<path d="M4 6h16M4 12h16M4 18h16" />
					</svg>
				</button>

				<a href="/clients" class="kl-brand">
					<span class="kl-brand-word">KEENLOOM</span>
					{#if routerModelLabel}
						<span class="kl-brand-model">{routerModelLabel}</span>
					{/if}
					{#if app.systemInfo?.version}
						<span class="kl-badge kl-badge-blue mono !py-0 !text-[11px]">{app.systemInfo.version}</span>
					{/if}
					{#if app.settings?.updateBranch && app.settings.updateBranch !== 'main'}
						<span class="kl-badge kl-badge-indigo mono !py-0 !text-[11px]" title="Активная ветка обновлений">
							{app.settings.updateBranch}
						</span>
					{/if}
				</a>
			</div>

			<div class="kl-topbar-right">
				<span
					class="kl-badge"
					class:kl-badge-ok={app.sseConnected}
					class:kl-badge-warn={!app.sseConnected}
					title="Живой поток телеметрии через SSE"
				>
					<span class="w-1.5 h-1.5 rounded-full bg-current"></span>
					<span class="hidden sm:inline">{app.sseConnected ? 'SSE онлайн' : 'SSE переподкл.'}</span>
					<span class="sm:hidden">SSE</span>
				</span>

				<button
					type="button"
					class="kl-icon-btn"
					title="Переключить тему ({theme.effective === 'dark' ? 'Тёмная' : 'Светлая'})"
					aria-label="Переключить тему"
					onclick={() => theme.toggleQuick()}
				>
					{#if theme.effective === 'dark'}
						<svg width="17" height="17" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
							<path d="M21 12.79A9 9 0 1 1 11.21 3 7 7 0 0 0 21 12.79z" />
						</svg>
					{:else}
						<svg width="17" height="17" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
							<circle cx="12" cy="12" r="5" />
							<path d="M12 1v2M12 21v2M4.22 4.22l1.42 1.42M18.36 18.36l1.42 1.42M1 12h2M21 12h2M4.22 19.78l1.42-1.42M18.36 5.64l1.42-1.42" />
						</svg>
					{/if}
				</button>

				<a
					href="/settings"
					class="kl-icon-btn"
					class:is-active={page.url.pathname === '/settings'}
					title="Настройки"
					aria-label="Перейти в настройки"
				>
					<svg width="17" height="17" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
						<circle cx="12" cy="12" r="3" />
						<path d="M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 1 1-2.83 2.83l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 1 1-4 0v-.09A1.65 1.65 0 0 0 9 19.4a1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 1 1-2.83-2.83l.06-.06a1.65 1.65 0 0 0 .33-1.82 1.65 1.65 0 0 0-1.51-1H3a2 2 0 1 1 0-4h.09A1.65 1.65 0 0 0 4.6 9a1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 1 1 2.83-2.83l.06.06a1.65 1.65 0 0 0 1.82.33H9a1.65 1.65 0 0 0 1-1.51V3a2 2 0 1 1 4 0v.09a1.65 1.65 0 0 0 1 1.51 1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 1 1 2.83 2.83l-.06.06a1.65 1.65 0 0 0-.33 1.82V9c.26.6.85 1 1.51 1H21a2 2 0 1 1 0 4h-.09a1.65 1.65 0 0 0-1.51 1z" />
					</svg>
				</a>
			</div>
		</header>

		{#if mobileOpen}
			<button
				type="button"
				class="kl-drawer-backdrop"
				aria-label="Закрыть меню"
				onclick={() => (mobileOpen = false)}
			></button>
		{/if}

		<!-- Collapsible Grouped Left Sidebar -->
		<aside class="kl-sidebar" aria-label="Основная навигация">
			<nav class="kl-sidebar-nav">
				<div class="kl-nav-group">
					<div class="kl-nav-group-label">
						<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
							<rect x="3" y="3" width="7" height="7" rx="1" />
							<rect x="14" y="3" width="7" height="7" rx="1" />
							<rect x="3" y="14" width="7" height="7" rx="1" />
							<rect x="14" y="14" width="7" height="7" rx="1" />
						</svg>
						<span>Статус</span>
					</div>
					<a
						href="/"
						class="kl-nav-item"
						aria-current={page.url.pathname === '/' ? 'page' : undefined}
						title="Обзор системы"
						onclick={() => (mobileOpen = false)}
					>
						<svg class="kl-nav-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
							<path d="M3 13h8V3H3v10zm0 8h8v-6H3v6zm10 0h8V11h-8v10zm0-18v6h8V3h-8z" />
						</svg>
						<span class="kl-nav-label">Обзор системы</span>
					</a>
				</div>

				<div class="kl-nav-group">
					<div class="kl-nav-group-label">
						<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
							<circle cx="12" cy="12" r="9" />
							<path d="M3.6 9h16.8M3.6 15h16.8M12 3a14 14 0 0 1 0 18M12 3a14 14 0 0 0 0 18" />
						</svg>
						<span>Туннели</span>
					</div>
					<a
						href="/clients"
						class="kl-nav-item"
						aria-current={isVkTurn ? 'page' : undefined}
						title="VK TURN"
						onclick={() => (mobileOpen = false)}
					>
						<svg class="kl-nav-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
							<path d="M12 2L2 7l10 5 10-5-10-5z" />
							<path d="M2 17l10 5 10-5" />
							<path d="M2 12l10 5 10-5" />
						</svg>
						<span class="kl-nav-label">VK TURN</span>
						{#if vkTotalTunnels !== null}
							<span class="kl-nav-pill tabular">{vkTotalTunnels}</span>
						{/if}
					</a>
					<a
						href="/singbox"
						class="kl-nav-item"
						aria-current={page.url.pathname === '/singbox' ? 'page' : undefined}
						title="sing-box"
						onclick={() => (mobileOpen = false)}
					>
						<svg class="kl-nav-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
							<path d="M21 16V8a2 2 0 0 0-1-1.73l-7-4a2 2 0 0 0-2 0l-7 4A2 2 0 0 0 3 8v8a2 2 0 0 0 1 1.73l7 4a2 2 0 0 0 2 0l7-4A2 2 0 0 0 21 16z" />
						</svg>
						<span class="kl-nav-label">sing-box</span>
						<span class="kl-nav-soon">скоро</span>
					</a>
					<a
						href="/wireguard"
						class="kl-nav-item"
						aria-current={page.url.pathname === '/wireguard' ? 'page' : undefined}
						title="WireGuard / AWG"
						onclick={() => (mobileOpen = false)}
					>
						<svg class="kl-nav-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
							<path d="M12 22s8-4 8-10V5l-8-3-8 3v7c0 6 8 10 8 10z" />
						</svg>
						<span class="kl-nav-label">WireGuard / AWG</span>
						<span class="kl-nav-soon">скоро</span>
					</a>
				</div>

				<div class="kl-nav-group">
					<div class="kl-nav-group-label">
						<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
							<path d="M6 3v12" />
							<circle cx="18" cy="6" r="3" />
							<circle cx="6" cy="18" r="3" />
							<path d="M18 9a9 9 0 0 1-9 9" />
						</svg>
						<span>Маршрутизация</span>
					</div>
					<a
						href="/routing"
						class="kl-nav-item"
						aria-current={page.url.pathname === '/routing' ? 'page' : undefined}
						title="Политики и списки"
						onclick={() => (mobileOpen = false)}
					>
						<svg class="kl-nav-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
							<path d="M16 3h5v5M4 20L21 3M21 16v5h-5M15 15l6 6M4 4l5 5" />
						</svg>
						<span class="kl-nav-label">Политики и списки</span>
						<span class="kl-nav-soon">скоро</span>
					</a>
				</div>

				<div class="kl-nav-group">
					<div class="kl-nav-group-label">
						<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
							<circle cx="12" cy="12" r="3" />
							<path d="M12 1v4M12 19v4M4.22 4.22l2.83 2.83M16.95 16.95l2.83 2.83M1 12h4M19 12h4M4.22 19.78l2.83-2.83M16.95 7.05l2.83-2.83" />
						</svg>
						<span>Система</span>
					</div>
					<a
						href="/settings"
						class="kl-nav-item"
						aria-current={page.url.pathname === '/settings' ? 'page' : undefined}
						title="Настройки"
						onclick={() => (mobileOpen = false)}
					>
						<svg class="kl-nav-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
							<circle cx="12" cy="12" r="3" />
							<path d="M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 1 1-2.83 2.83l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 1 1-4 0v-.09A1.65 1.65 0 0 0 9 19.4a1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 1 1-2.83-2.83l.06-.06a1.65 1.65 0 0 0 .33-1.82 1.65 1.65 0 0 0-1.51-1H3a2 2 0 1 1 0-4h.09A1.65 1.65 0 0 0 4.6 9a1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 1 1 2.83-2.83l.06.06a1.65 1.65 0 0 0 1.82.33H9a1.65 1.65 0 0 0 1-1.51V3a2 2 0 1 1 4 0v.09a1.65 1.65 0 0 0 1 1.51 1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 1 1 2.83 2.83l-.06.06a1.65 1.65 0 0 0-.33 1.82V9c.26.6.85 1 1.51 1H21a2 2 0 1 1 0 4h-.09a1.65 1.65 0 0 0-1.51 1z" />
						</svg>
						<span class="kl-nav-label">Настройки</span>
					</a>
				</div>
			</nav>

			<div class="kl-sidebar-footer">
				<div class="kl-router-chip">
					<div class="flex items-center justify-between gap-2">
						<span class="mono text-[11.5px] truncate">{app.auth.login ?? 'admin'} · :{app.systemInfo?.listenPort ?? 7780}</span>
						<span class="kl-badge !py-0 !px-1.5 !text-[10.5px] mono">{app.systemInfo?.goArch ?? ''}</span>
					</div>
					{#if !app.auth.devMode}
						<button type="button" class="kl-btn kl-btn-sm w-full mt-2" onclick={() => app.logout()}>
							Выйти
						</button>
					{/if}
				</div>

				<button
					type="button"
					class="kl-collapse-btn"
					aria-expanded={!ui.sidebarCollapsed}
					onclick={() => ui.setSidebarCollapsed(!ui.sidebarCollapsed)}
				>
					<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
						<path d="M19 12H5M12 19l-7-7 7-7" />
					</svg>
					<span>Свернуть меню</span>
				</button>
			</div>
		</aside>

		<!-- Main Content Canvas -->
		<main class="kl-main">
			<div class="kl-container">
				<div class="mb-4">
					<div class="flex items-center gap-2.5 flex-wrap">
						<h1 class="text-[22px] font-bold tracking-tight m-0 leading-tight">{pageMeta.title}</h1>
						{#if pageMeta.badge}
							<span class="kl-badge kl-badge-blue">{pageMeta.badge}</span>
						{/if}
					</div>
					{#if pageMeta.sub}
						<p class="text-[13px] m-0 mt-1" style="color: var(--text-muted);">{pageMeta.sub}</p>
					{/if}
				</div>

				{#if isVkTurn}
					<nav class="kl-tablist kl-tablist-vk" aria-label="Разделы VK TURN">
						{#each vkTabs as tab}
							{@const active = page.url.pathname === tab.href}
							<a href={tab.href} class="kl-tab" aria-current={active ? 'page' : undefined}>
								<span>{tab.label}</span>
								{#if tab.count !== null && tab.count !== undefined}
									<span class="kl-tab-count tabular">{tab.count}</span>
								{/if}
							</a>
						{/each}
					</nav>
				{/if}

				{@render children()}
			</div>
		</main>
	</div>

	<div class="fixed right-5 bottom-5 z-50 flex flex-col gap-2 pointer-events-none" aria-live="polite">
		{#each app.toasts as t (t.id)}
			<div
				class="pointer-events-auto px-3.5 py-2.5 rounded-md text-[13px] font-medium"
				style="background: var(--surface-2); color: var(--text); border: 1px solid var(--accent-border); border-left: 3px solid var(--accent); box-shadow: var(--shadow-md);"
			>
				{t.text}
			</div>
		{/each}
	</div>
{/if}

<style>
	.kl-shell {
		--topbar-h: 54px;
		--sidebar-w: 248px;
		display: grid;
		grid-template-rows: var(--topbar-h) 1fr;
		grid-template-columns: var(--sidebar-w) minmax(0, 1fr);
		grid-template-areas:
			"topbar topbar"
			"sidebar main";
		min-height: 100dvh;
	}

	.kl-shell.is-collapsed {
		--sidebar-w: 64px;
	}

	.kl-topbar {
		grid-area: topbar;
		position: sticky;
		top: 0;
		z-index: 40;
		height: var(--topbar-h);
		background: var(--bg-topbar);
		border-bottom: 1px solid var(--border);
		display: flex;
		align-items: center;
		justify-content: space-between;
		padding: 0 18px;
		gap: 12px;
	}

	.kl-topbar-left,
	.kl-topbar-right {
		display: flex;
		align-items: center;
		gap: 10px;
		min-width: 0;
	}

	.kl-mobile-menu-btn {
		display: none;
		align-items: center;
		justify-content: center;
		width: 34px;
		height: 34px;
		border-radius: 6px;
		border: 1px solid var(--border);
		background: transparent;
		color: var(--text);
		cursor: pointer;
	}
	.kl-mobile-menu-btn:hover {
		background: var(--bg-hover);
	}

	.kl-brand {
		display: inline-flex;
		align-items: center;
		gap: 10px;
		text-decoration: none;
		white-space: nowrap;
		min-width: 0;
	}

	.kl-brand-word {
		font-size: 16.5px;
		font-weight: 800;
		letter-spacing: 0.14em;
		color: var(--accent-nav);
	}

	.kl-brand-model {
		font-size: 14.5px;
		font-weight: 300;
		letter-spacing: 0.06em;
		color: var(--text-muted);
		text-transform: uppercase;
		overflow: hidden;
		text-overflow: ellipsis;
	}

	.kl-sidebar {
		grid-area: sidebar;
		position: sticky;
		top: var(--topbar-h);
		height: calc(100dvh - var(--topbar-h));
		background: var(--bg-sidebar);
		border-right: 1px solid var(--border);
		display: flex;
		flex-direction: column;
		overflow-y: auto;
		overflow-x: hidden;
		z-index: 30;
	}

	.kl-sidebar-nav {
		padding: 14px 0 12px;
		flex: 1;
		display: flex;
		flex-direction: column;
		gap: 16px;
	}

	.kl-nav-group {
		display: flex;
		flex-direction: column;
		gap: 2px;
	}

	.kl-nav-group-label {
		display: flex;
		align-items: center;
		gap: 8px;
		padding: 4px 18px 6px;
		font-size: 11px;
		font-weight: 700;
		letter-spacing: 0.08em;
		text-transform: uppercase;
		color: var(--accent-nav);
		white-space: nowrap;
	}

	.kl-nav-group-label svg {
		width: 14px;
		height: 14px;
		flex: none;
		opacity: 0.92;
	}

	.kl-nav-item {
		position: relative;
		display: flex;
		align-items: center;
		gap: 10px;
		padding: 9px 18px 9px 38px;
		color: var(--text-muted);
		text-decoration: none;
		font-size: 13.5px;
		font-weight: 450;
		white-space: nowrap;
		transition: background-color 140ms, color 140ms;
	}

	.kl-nav-item:hover {
		background: var(--bg-hover);
		color: var(--text);
	}

	.kl-nav-item[aria-current="page"] {
		background: var(--accent-soft);
		color: var(--text);
		font-weight: 600;
	}

	.kl-nav-item[aria-current="page"]::before {
		content: "";
		position: absolute;
		inset-inline-start: 0;
		inset-block: 4px;
		width: 3px;
		border-radius: 0 3px 3px 0;
		background: var(--accent);
	}

	.kl-nav-icon {
		display: none;
		width: 17px;
		height: 17px;
		flex: none;
	}

	.kl-nav-label {
		flex: 1;
		overflow: hidden;
		text-overflow: ellipsis;
	}

	.kl-nav-pill {
		font-size: 11px;
		font-weight: 600;
		padding: 1px 7px;
		border-radius: 999px;
		background: var(--surface-2);
		color: var(--text-muted);
		border: 1px solid var(--border);
	}

	.kl-nav-item[aria-current="page"] .kl-nav-pill {
		background: color-mix(in srgb, var(--accent) 20%, transparent);
		color: var(--accent);
		border-color: var(--accent-border);
	}

	.kl-nav-soon {
		font-size: 10px;
		font-weight: 600;
		text-transform: uppercase;
		letter-spacing: 0.04em;
		padding: 1px 6px;
		border-radius: 4px;
		color: var(--text-faint);
		background: color-mix(in srgb, var(--text-faint) 12%, transparent);
	}

	.kl-sidebar-footer {
		border-top: 1px solid var(--border);
		padding: 10px 12px;
		display: flex;
		flex-direction: column;
		gap: 8px;
	}

	.kl-router-chip {
		padding: 8px 10px;
		border-radius: 6px;
		background: var(--surface);
		border: 1px solid var(--border);
		color: var(--text-muted);
	}

	.kl-collapse-btn {
		display: flex;
		align-items: center;
		gap: 10px;
		width: 100%;
		padding: 8px 10px;
		border-radius: 6px;
		border: 0;
		background: transparent;
		color: var(--accent-nav);
		font-size: 13px;
		font-weight: 500;
		text-align: left;
		cursor: pointer;
	}
	.kl-collapse-btn:hover {
		background: var(--bg-hover);
	}
	.kl-collapse-btn svg {
		width: 16px;
		height: 16px;
		flex: none;
		transition: transform 200ms;
	}

	/* Collapsed sidebar */
	.kl-shell.is-collapsed .kl-nav-group-label span,
	.kl-shell.is-collapsed .kl-nav-label,
	.kl-shell.is-collapsed .kl-nav-pill,
	.kl-shell.is-collapsed .kl-nav-soon,
	.kl-shell.is-collapsed .kl-router-chip,
	.kl-shell.is-collapsed .kl-collapse-btn span {
		display: none;
	}
	.kl-shell.is-collapsed .kl-nav-group-label {
		justify-content: center;
		padding: 6px 0;
	}
	.kl-shell.is-collapsed .kl-nav-item {
		justify-content: center;
		padding: 10px 0;
	}
	.kl-shell.is-collapsed .kl-nav-icon {
		display: block;
	}
	.kl-shell.is-collapsed .kl-collapse-btn {
		justify-content: center;
	}
	.kl-shell.is-collapsed .kl-collapse-btn svg {
		transform: rotate(180deg);
	}

	.kl-main {
		grid-area: main;
		min-width: 0;
		padding: 24px 28px 48px;
	}

	.kl-container {
		max-width: 1220px;
		margin: 0 auto;
	}

	:global(body.kl-compact) .kl-container {
		max-width: 960px;
	}

	.kl-drawer-backdrop {
		display: none;
		position: fixed;
		inset: var(--topbar-h) 0 0 0;
		background: rgba(8, 13, 21, 0.55);
		border: 0;
		z-index: 25;
	}

	@media (max-width: 960px) {
		.kl-shell {
			grid-template-columns: 1fr;
			grid-template-areas:
				"topbar"
				"main";
		}

		.kl-mobile-menu-btn {
			display: inline-flex;
		}

		.kl-sidebar {
			position: fixed;
			top: var(--topbar-h);
			left: 0;
			width: 264px;
			transform: translateX(-100%);
			transition: transform 200ms ease;
			box-shadow: var(--shadow-md);
		}

		.kl-shell.is-drawer-open .kl-sidebar {
			transform: translateX(0);
		}
		.kl-shell.is-drawer-open .kl-drawer-backdrop {
			display: block;
		}

		.kl-collapse-btn {
			display: none;
		}

		.kl-main {
			padding: 18px 16px 40px;
		}
	}

	@media (max-width: 560px) {
		.kl-brand-model {
			display: none;
		}
	}
</style>
