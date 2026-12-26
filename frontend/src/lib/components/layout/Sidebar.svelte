<script lang="ts">
	import { onMount } from 'svelte';
	import { page } from '$app/state';
	import type { ComponentInfo } from '$lib/api';
	import { app } from '$lib/app.svelte';
	import { ui } from '$lib/ui.svelte';
	import Icon from '$lib/components/ui/Icon.svelte';

	const GH_STARS_KEY = 'keenloom.gh.stars.v1';
	const GH_STARS_TTL_MS = 6 * 60 * 60 * 1000;
	const GH_STARS_RETRY_MS = 30 * 60 * 1000;

	let ghStars = $state<number | null>(null);

	function formatStars(n: number): string {
		if (n >= 1000) return `${(n / 1000).toFixed(1).replace(/\.0$/, '')}k`;
		return String(n);
	}

	function readStarsCache(): { stars: number | null; fetchedAt: number; retryAfter: number } {
		try {
			const raw = localStorage.getItem(GH_STARS_KEY);
			if (!raw) return { stars: null, fetchedAt: 0, retryAfter: 0 };
			const parsed = JSON.parse(raw) as { stars?: unknown; fetchedAt?: unknown; retryAfter?: unknown };
			return {
				stars: typeof parsed.stars === 'number' && Number.isFinite(parsed.stars) ? parsed.stars : null,
				fetchedAt: typeof parsed.fetchedAt === 'number' ? parsed.fetchedAt : 0,
				retryAfter: typeof parsed.retryAfter === 'number' ? parsed.retryAfter : 0
			};
		} catch {
			return { stars: null, fetchedAt: 0, retryAfter: 0 };
		}
	}

	function writeStarsCache(stars: number | null, fetchedAt: number, retryAfter = 0) {
		try {
			localStorage.setItem(GH_STARS_KEY, JSON.stringify({ stars, fetchedAt, retryAfter }));
		} catch {
			// ignore storage quota/privacy errors
		}
	}

	onMount(() => {
		const cached = readStarsCache();
		if (cached.stars !== null) ghStars = cached.stars;
		const now = Date.now();
		if (
			(cached.stars !== null && now - cached.fetchedAt < GH_STARS_TTL_MS) ||
			(cached.retryAfter > 0 && now < cached.retryAfter)
		) {
			return;
		}
		const ctrl = new AbortController();
		const timer = setTimeout(() => ctrl.abort(), 4000);
		void (async () => {
			try {
				const res = await fetch('https://api.github.com/repos/nikpsov/keenloom', {
					headers: { Accept: 'application/vnd.github+json' },
					signal: ctrl.signal
				});
				if (!res.ok) {
					writeStarsCache(cached.stars, cached.fetchedAt, Date.now() + GH_STARS_RETRY_MS);
					return;
				}
				const data = (await res.json()) as { stargazers_count?: unknown };
				if (typeof data.stargazers_count === 'number' && Number.isFinite(data.stargazers_count)) {
					ghStars = data.stargazers_count;
					writeStarsCache(data.stargazers_count, Date.now(), 0);
				}
			} catch {
				writeStarsCache(cached.stars, cached.fetchedAt, Date.now() + GH_STARS_RETRY_MS);
			} finally {
				clearTimeout(timer);
			}
		})();
		return () => {
			clearTimeout(timer);
			ctrl.abort();
		};
	});

	/**
	 * Левый сайдбар с server-driven навигацией по активным компонентам и мобильным drawer.
	 * В свёрнутом состоянии сохраняет доступность через `aria-label`, а мобильный drawer закрывается по `Escape`.
	 */
	let {
		mobileOpen = $bindable(false),
		onOpenSupport
	}: {
		mobileOpen: boolean;
		onOpenSupport?: () => void;
	} = $props();

	function isNavActive(comp: ComponentInfo, pathname: string): boolean {
		const prefixes = comp.nav?.matchPrefixes ?? [];
		if (prefixes.length > 0) {
			return prefixes.some((p) => pathname === p || pathname.startsWith(p + '/'));
		}
		return pathname === comp.nav?.href;
	}

	$effect(() => {
		if (!mobileOpen || typeof document === 'undefined') return;
		const prevOverflow = document.body.style.overflow;
		document.body.style.overflow = 'hidden';
		const onKey = (e: KeyboardEvent) => {
			if (e.key === 'Escape') mobileOpen = false;
		};
		document.addEventListener('keydown', onKey);
		return () => {
			document.body.style.overflow = prevOverflow;
			document.removeEventListener('keydown', onKey);
		};
	});
</script>

{#if mobileOpen}
	<button
		type="button"
		class="kl-drawer-backdrop"
		aria-label="Закрыть меню"
		onclick={() => (mobileOpen = false)}
	></button>
{/if}

<aside
	id="kl-sidebar"
	class="kl-sidebar"
	class:is-collapsed={ui.sidebarCollapsed}
	class:is-drawer-open={mobileOpen}
	aria-label="Основная навигация"
>
	<nav class="kl-sidebar-nav">
		<div class="kl-nav-group">
			<div class="kl-nav-group-label">
				<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true">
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
				aria-label="Обзор системы"
				title="Обзор системы"
				onclick={() => (mobileOpen = false)}
			>
				<svg class="kl-nav-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true">
					<path d="M3 13h8V3H3v10zm0 8h8v-6H3v6zm10 0h8V11h-8v10zm0-18v6h8V3h-8z" />
				</svg>
				<span class="kl-nav-label">Обзор системы</span>
			</a>
		</div>

		{#each app.navGroups as group (group.id)}
			<div class="kl-nav-group">
				<div class="kl-nav-group-label">
					{#if group.id === 'tunnels'}
						<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true">
							<circle cx="12" cy="12" r="9" />
							<path d="M3.6 9h16.8M3.6 15h16.8M12 3a14 14 0 0 1 0 18M12 3a14 14 0 0 0 0 18" />
						</svg>
					{:else if group.id === 'routing'}
						<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true">
							<path d="M6 3v12" />
							<circle cx="18" cy="6" r="3" />
							<circle cx="6" cy="18" r="3" />
							<path d="M18 9a9 9 0 0 1-9 9" />
						</svg>
					{:else}
						<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true">
							<path d="M14.7 6.3a1 1 0 0 0 0 1.4l1.6 1.6a1 1 0 0 0 1.4 0l3.77-3.77a6 6 0 0 1-7.94 7.94l-6.91 6.91a2.12 2.12 0 0 1-3-3l6.91-6.91a6 6 0 0 1 7.94-7.94l-3.76 3.76z" />
						</svg>
					{/if}
					<span>{group.label}</span>
				</div>

				{#each group.items as comp (comp.id)}
					{#if comp.nav}
						<a
							href={comp.nav.href}
							class="kl-nav-item"
							aria-current={isNavActive(comp, page.url.pathname) ? 'page' : undefined}
							aria-label={comp.nav.label}
							title={comp.nav.label}
							onclick={() => (mobileOpen = false)}
						>
							{#if comp.nav.icon === 'layers'}
								<svg class="kl-nav-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true">
									<path d="M12 2L2 7l10 5 10-5-10-5z" />
									<path d="M2 17l10 5 10-5" />
									<path d="M2 12l10 5 10-5" />
								</svg>
							{:else if comp.nav.icon === 'box'}
								<svg class="kl-nav-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true">
									<path d="M21 16V8a2 2 0 0 0-1-1.73l-7-4a2 2 0 0 0-2 0l-7 4A2 2 0 0 0 3 8v8a2 2 0 0 0 1 1.73l7 4a2 2 0 0 0 2 0l7-4A2 2 0 0 0 21 16z" />
								</svg>
							{:else if comp.nav.icon === 'shield'}
								<span class="kl-nav-icon"><Icon name="shield" size={17} /></span>
							{:else if comp.nav.icon === 'network'}
								<span class="kl-nav-icon"><Icon name="network" size={17} /></span>
							{:else}
								<svg class="kl-nav-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true">
									<circle cx="12" cy="12" r="9" />
								</svg>
							{/if}
							<span class="kl-nav-label">{comp.nav.label}</span>
							{#if comp.summary?.badgeText}
								<span class="kl-nav-pill tabular">{comp.summary.badgeText}</span>
							{/if}
						</a>
					{/if}
				{/each}
			</div>
		{/each}

		<div class="kl-nav-group">
			<div class="kl-nav-group-label">
				<Icon name="sun" size={14} />
				<span>Система</span>
			</div>
			<a
				href="/settings"
				class="kl-nav-item"
				aria-current={page.url.pathname === '/settings' ? 'page' : undefined}
				aria-label="Настройки"
				title="Настройки"
				onclick={() => (mobileOpen = false)}
			>
				<span class="kl-nav-icon"><Icon name="settings" size={17} /></span>
				<span class="kl-nav-label">Настройки</span>
				{#if app.updateInfo?.updateAvailable}
					<span
						class="kl-nav-pill tabular bg-warn-soft text-warn"
						title="Доступно обновление {app.updateInfo.latestVersion}"
					>1</span>
				{/if}
			</a>
		</div>
	</nav>

	<div class="kl-sidebar-gh">
		<a
			href="https://github.com/nikpsov/keenloom"
			target="_blank"
			rel="noopener noreferrer"
			class="kl-footer-link kl-gh-link"
			aria-label={ghStars !== null ? `Репозиторий keenloom на GitHub, звёзд: ${ghStars}` : 'Репозиторий keenloom на GitHub'}
			title={ghStars !== null ? `GitHub · ${ghStars} ★` : 'Репозиторий keenloom на GitHub'}
		>
			<Icon name="github" size={17} />
			<span class="kl-footer-label">GitHub</span>
			{#if ghStars !== null}
				<span class="kl-nav-pill kl-gh-stars tabular" aria-hidden="true">
					<svg width="11" height="11" viewBox="0 0 24 24" fill="currentColor">
						<path d="M12 2l3.09 6.26L22 9.27l-5 4.87 1.18 6.88L12 17.77l-6.18 3.25L7 14.14 2 9.27l6.91-1.01L12 2z" />
					</svg>
					{formatStars(ghStars)}
				</span>
			{/if}
		</a>
		<button
			type="button"
			class="kl-footer-link kl-support-btn"
			aria-label="Поддержать проект"
			title="Поддержать проект"
			onclick={() => {
				mobileOpen = false;
				onOpenSupport?.();
			}}
		>
			<span class="kl-footer-emoji" aria-hidden="true">🚀</span>
			<span class="kl-footer-label">Поддержать проект</span>
		</button>
	</div>

	<div class="kl-sidebar-footer">
		<button
			type="button"
			class="kl-collapse-btn"
			aria-expanded={!ui.sidebarCollapsed}
			aria-label={ui.sidebarCollapsed ? 'Развернуть меню' : 'Свернуть меню'}
			onclick={() => ui.setSidebarCollapsed(!ui.sidebarCollapsed)}
		>
			<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
				<path d="M19 12H5M12 19l-7-7 7-7" />
			</svg>
			<span>Свернуть меню</span>
		</button>
		{#if app.systemInfo?.version}
			<div class="kl-mobile-meta">
				<span class="kl-badge kl-badge-blue mono">{app.systemInfo.version}</span>
			</div>
		{/if}
	</div>
</aside>

<style>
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
		font-size: var(--fs-badge);
		font-weight: 700;
		letter-spacing: 0.08em;
		text-transform: uppercase;
		color: var(--accent-nav);
		white-space: nowrap;
	}

	.kl-nav-group-label :global(svg) {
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
		font-size: var(--fs-body);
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
		font-size: var(--fs-badge);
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

	.kl-sidebar-gh {
		padding: 6px 12px 8px;
		display: flex;
		flex-direction: column;
		gap: 2px;
	}

	.kl-support-btn {
		border: 0;
		background: transparent;
		text-align: left;
		cursor: pointer;
		color: var(--accent-nav);
	}
	.kl-support-btn:hover {
		background: var(--accent-soft);
		color: var(--accent);
	}
	.kl-footer-emoji {
		width: 17px;
		text-align: center;
		line-height: 1;
		flex: none;
	}

	.kl-sidebar-footer {
		border-top: 1px solid var(--border);
		padding: 10px 12px;
	}

	.kl-footer-link {
		display: flex;
		align-items: center;
		gap: 10px;
		width: 100%;
		padding: 8px 10px;
		border-radius: 6px;
		color: var(--text-muted);
		font-size: var(--fs-body);
		font-weight: 500;
		text-decoration: none;
		transition: background-color 140ms, color 140ms;
	}
	.kl-footer-link:hover {
		background: var(--bg-hover);
		color: var(--text);
	}
	.kl-footer-label {
		flex: 1;
		min-width: 0;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}
	.kl-gh-link .kl-footer-label {
		flex: 0 1 auto;
	}
	.kl-gh-stars {
		display: inline-flex;
		align-items: center;
		gap: 4px;
		flex: none;
	}

	.kl-collapse-btn {
		display: flex;
		align-items: center;
		gap: 10px;
		width: 100%;
		padding: 9px 10px;
		border-radius: 6px;
		border: 0;
		background: transparent;
		color: var(--accent-nav);
		font-size: var(--fs-body);
		font-weight: 500;
		text-align: left;
		cursor: pointer;
	}
	.kl-collapse-btn:hover {
		background: var(--bg-hover);
	}
	.kl-collapse-btn svg {
		width: 17px;
		height: 17px;
		flex: none;
		transition: transform 200ms;
	}

	.kl-mobile-meta {
		display: none;
		align-items: center;
		gap: 6px;
		flex-wrap: wrap;
	}

	/* Collapsed sidebar (desktop only) */
	@media (min-width: 961px) {
		.kl-sidebar.is-collapsed .kl-nav-group-label span,
		.kl-sidebar.is-collapsed .kl-nav-label,
		.kl-sidebar.is-collapsed .kl-nav-pill,
		.kl-sidebar.is-collapsed .kl-footer-link span:not(.kl-footer-emoji),
		.kl-sidebar.is-collapsed .kl-collapse-btn span {
			display: none;
		}
		.kl-sidebar.is-collapsed .kl-nav-group-label {
			justify-content: center;
			padding: 6px 0;
		}
		.kl-sidebar.is-collapsed .kl-nav-item {
			justify-content: center;
			padding: 10px 0;
		}
		.kl-sidebar.is-collapsed .kl-nav-icon {
			display: inline-flex;
			align-items: center;
			justify-content: center;
		}
		.kl-sidebar.is-collapsed .kl-footer-link,
		.kl-sidebar.is-collapsed .kl-collapse-btn {
			justify-content: center;
		}
		.kl-sidebar.is-collapsed .kl-collapse-btn svg {
			transform: rotate(180deg);
		}
	}

	.kl-drawer-backdrop {
		display: none;
		position: fixed;
		inset: var(--topbar-h) 0 0 0;
		width: 100%;
		background: var(--backdrop-drawer);
		border: 0;
		z-index: 25;
	}

	@media (max-width: 960px) {
		.kl-sidebar {
			position: fixed;
			top: var(--topbar-h);
			left: 0;
			width: min(272px, calc(100vw - 48px));
			height: calc(100dvh - var(--topbar-h));
			transform: translateX(-100%);
			transition: transform 200ms ease;
			box-shadow: var(--shadow-md);
		}
		@media (prefers-reduced-motion: reduce) {
			.kl-sidebar {
				transition: none;
			}
		}
		.kl-sidebar.is-drawer-open {
			transform: translateX(0);
		}
		.kl-drawer-backdrop {
			display: block;
		}
		.kl-collapse-btn {
			display: none;
		}
		.kl-mobile-meta {
			display: flex;
		}
	}
</style>
