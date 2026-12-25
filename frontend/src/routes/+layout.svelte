<script lang="ts">
	import '../app.css';
	import { onMount } from 'svelte';
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { app } from '$lib/app.svelte';
	import { theme } from '$lib/theme.svelte';
	import { ui } from '$lib/ui.svelte';
	import LoginScreen from '$lib/components/layout/LoginScreen.svelte';
	import PageHeader from '$lib/components/layout/PageHeader.svelte';
	import Sidebar from '$lib/components/layout/Sidebar.svelte';
	import ToastHost from '$lib/components/layout/ToastHost.svelte';
	import Topbar from '$lib/components/layout/Topbar.svelte';
	import SupportModal from '$lib/components/layout/SupportModal.svelte';
	import ConfirmDialog from '$lib/components/ui/ConfirmDialog.svelte';

	let { children } = $props();

	let mobileOpen = $state(false);
	let supportOpen = $state(false);
	let portalProbeDone = $state(false);
	const isPortal = $derived(page.url.pathname === '/portal' || page.url.pathname.startsWith('/portal/'));

	$effect(() => {
		if (isPortal || !app.authReady || app.auth.authenticated || portalProbeDone) return;
		if (page.url.pathname !== '/' || page.url.searchParams.get('admin') === '1') {
			portalProbeDone = true;
			return;
		}
		portalProbeDone = true;
		void fetch('/api/portal/hub/data', { credentials: 'same-origin' })
			.then((res) => {
				if (res.ok) {
					void goto('/portal', { replaceState: true });
				}
			})
			.catch(() => {});
	});

	const pageMeta = $derived.by(() => {
		switch (page.url.pathname) {
			case '/':
				return {
					title: 'Обзор системы',
					sub: 'Состояние роутера, активные выходы и подключённые компоненты keenloom.'
				};
			case '/settings':
				return {
					title: 'Настройки',
					sub: 'Управление компонентами, обновления GitHub, доступ и системная диагностика.'
				};
			case '/hub':
				return {
					title: 'Хаб',
					sub: 'Объединение подсетей роутеров Keenetic и удалённое администрирование.'
				};
			default:
				return null;
		}
	});

	function isDefaultHostname(raw: string): boolean {
		const s = raw.trim().toLowerCase();
		return !s || s === 'keenetic' || s === 'netcraze' || s === 'localhost';
	}

	const routerMeta = $derived.by(() => {
		const fullModel = (
			app.systemInfo?.router?.displayModel ||
			app.auth.routerModel ||
			app.systemInfo?.router?.model ||
			app.auth.routerShort ||
			''
		).trim();
		const shortModel = (
			app.systemInfo?.router?.model ||
			app.auth.routerShort ||
			fullModel
		).trim();
		const host = (app.systemInfo?.hostname || app.auth.hostname || '').trim();
		const customHost = !isDefaultHostname(host) ? host : '';

		const loginLabel = customHost
			? (fullModel ? `${customHost} · ${fullModel}` : customHost)
			: fullModel;
		const headerFull = customHost
			? (shortModel ? `${customHost} · ${shortModel}` : customHost)
			: fullModel;
		const headerShort = customHost || shortModel;
		const titleSuffix = customHost
			? (shortModel ? `${customHost} (${shortModel})` : customHost)
			: shortModel;
		return {
			loginLabel,
			headerFull,
			headerShort,
			pageTitle: titleSuffix ? `keenloom — ${titleSuffix}` : 'keenloom'
		};
	});

	onMount(() => {
		const stopTheme = theme.init();
		ui.init();
		if (!isPortal) {
			void app.bootstrap();
		}
		return () => {
			stopTheme();
			app.disconnectSSE();
		};
	});
</script>

<svelte:head>
	<title>{routerMeta.pageTitle}</title>
</svelte:head>

{#if isPortal}
	{@render children()}
	<ToastHost />
{:else if !app.authReady}
	<div class="min-h-[100dvh] grid place-items-center p-6">
		<div class="text-sm text-muted">Загрузка keenloom…</div>
	</div>
{:else if !app.auth.authenticated}
	<LoginScreen routerLabel={routerMeta.loginLabel} />
{:else}
	<div class="kl-shell" class:is-collapsed={ui.sidebarCollapsed}>
		<Topbar
			bind:mobileOpen
			headerFull={routerMeta.headerFull}
			headerShort={routerMeta.headerShort}
			loginLabel={routerMeta.loginLabel}
		/>
		<Sidebar bind:mobileOpen onOpenSupport={() => (supportOpen = true)} />

		<main class="kl-main">
			<div class="kl-container">
				{#if pageMeta}
					<PageHeader title={pageMeta.title} subtitle={pageMeta.sub} />
				{/if}

				{@render children()}
			</div>
		</main>
	</div>

	<ToastHost />
	<ConfirmDialog />
	<SupportModal bind:open={supportOpen} />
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

	.kl-main {
		grid-area: main;
		min-width: 0;
		padding: 22px 28px 44px;
	}

	.kl-container {
		container: panel / inline-size;
		max-width: 1120px;
		margin: 0 auto;
	}

	@media (max-width: 960px) {
		.kl-shell {
			grid-template-columns: minmax(0, 1fr);
			grid-template-areas:
				"topbar"
				"main";
		}

		.kl-main {
			padding: 16px 14px 40px;
		}
	}
</style>
