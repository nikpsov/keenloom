<script lang="ts">
	import '../app.css';
	import { onMount } from 'svelte';
	import { page } from '$app/state';
	import { APIError } from '$lib/api';
	import { app } from '$lib/app.svelte';
	import { theme } from '$lib/theme.svelte';

	let { children } = $props();

	let mobileOpen = $state(false);
	let loginUser = $state('admin');
	let loginPass = $state('');
	let loginBusy = $state(false);
	let loginErr = $state('');
	let retryCountdown = $state(0);

	const navItems = [
		{ href: '/', label: 'Обзор' },
		{ href: '/clients', label: 'Клиенты' },
		{ href: '/servers', label: 'Серверы' },
		{ href: '/accounts', label: 'Аккаунты VK / MAX' },
		{ href: '/cores', label: 'Ядра' },
		{ href: '/settings', label: 'Настройки' }
	];

	const pageTitles: Record<string, { title: string; sub: string }> = {
		'/': { title: 'Обзор системы', sub: 'Состояние роутера, активные TURN-туннели и аккаунты VK / MAX' },
		'/clients': { title: 'Клиенты (Выходы)', sub: 'Исходящие TURN-туннели через OpkgTun и политики Keenetic' },
		'/servers': { title: 'Серверы (Хосты)', sub: 'Приём подключений с серверной привязкой VK / MAX' },
		'/accounts': { title: 'Аккаунты VK / MAX', sub: 'Зашифрованное хранилище для серверной привязки и локального TURN Broker' },
		'/cores': { title: 'Ядра протоколов', sub: 'Установка и независимое обновление бинарников MRTT и qWDTT' },
		'/settings': { title: 'Настройки keenloom', sub: 'Порт Web UI, цветовая схема, зеркало обновлений и сессия' }
	};

	const currentMeta = $derived(pageTitles[page.url.pathname] ?? pageTitles['/']);

	onMount(() => {
		const stopTheme = theme.init();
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
		<div class="kl-card w-full max-w-[380px] p-6">
			<div class="flex items-center gap-2.5 mb-5">
				<div class="w-8 h-8 rounded-lg grid place-items-center text-white font-bold" style="background: var(--accent);">K</div>
				<div>
					<h1 class="text-base font-bold leading-tight m-0">Вход в keenloom</h1>
					<p class="text-xs m-0" style="color: var(--text-muted);">Учётная запись администратора Keenetic</p>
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
	<!-- Mobile topbar -->
	<div
		class="lg:hidden sticky top-0 z-20 flex items-center justify-between px-4 py-2.5 border-b"
		style="background: var(--surface); border-color: var(--border);"
	>
		<button type="button" class="kl-btn !py-1 !px-2.5 !text-xs" onclick={() => (mobileOpen = !mobileOpen)}>
			Меню
		</button>
		<span class="font-bold text-sm">keenloom</span>
		<span
			class="kl-badge"
			style="background: {app.sseConnected ? 'var(--ok-soft)' : 'var(--warn-soft)'}; color: {app.sseConnected ? 'var(--ok)' : 'var(--warn)'};"
		>
			SSE
		</span>
	</div>

	{#if mobileOpen}
		<button
			type="button"
			aria-label="Закрыть меню"
			class="lg:hidden fixed inset-0 z-20 bg-black/45 border-0"
			onclick={() => (mobileOpen = false)}
		></button>
	{/if}

	<div class="grid lg:grid-cols-[244px_minmax(0,1fr)] min-h-[100dvh]">
		<aside
			class="fixed lg:sticky top-0 left-0 z-30 h-[100dvh] w-[244px] flex flex-col justify-between p-3 border-r transition-transform duration-200 {mobileOpen ? 'translate-x-0' : '-translate-x-full lg:translate-x-0'}"
			style="background: var(--surface); border-color: var(--border);"
		>
			<div class="flex flex-col gap-4">
				<div class="flex items-center gap-2.5 px-2 py-1">
					<div class="w-7 h-7 rounded-md grid place-items-center text-white text-xs font-bold" style="background: var(--accent);">K</div>
					<div class="font-bold text-[15px] tracking-tight">
						keenloom <span class="mono text-[11px] font-medium" style="color: var(--text-muted);">{app.systemInfo?.version ?? ''}</span>
					</div>
				</div>

				<nav class="flex flex-col gap-0.5" aria-label="Основная навигация">
					{#each navItems as item}
						{@const active = page.url.pathname === item.href}
						<a
							href={item.href}
							onclick={() => (mobileOpen = false)}
							aria-current={active ? 'page' : undefined}
							class="flex items-center justify-between px-2.5 py-2 rounded-md text-[13.5px] no-underline border transition-colors"
							style="
								background: {active ? 'var(--accent-soft)' : 'transparent'};
								color: {active ? 'var(--accent)' : 'var(--text-muted)'};
								border-color: {active ? 'var(--accent-border)' : 'transparent'};
								font-weight: {active ? 600 : 500};
							"
						>
							<span>{item.label}</span>
						</a>
					{/each}
				</nav>
			</div>

			<div class="flex flex-col gap-2 pt-3 border-t" style="border-color: var(--border);">
				<div class="px-2.5 py-2 rounded-md border text-xs" style="background: var(--surface-2); border-color: var(--border);">
					<div class="font-semibold flex items-center justify-between">
						<span class="truncate">{app.systemInfo?.hostname || 'Keenetic'}</span>
						<span class="mono text-[11px]" style="color: var(--text-muted);">{app.systemInfo?.goArch ?? ''}</span>
					</div>
					<div class="mono text-[11px] mt-0.5" style="color: var(--text-muted);">
						{app.auth.login ?? 'admin'} · :{app.systemInfo?.listenPort ?? 2223}
					</div>
				</div>
				<div class="flex items-center justify-between gap-1">
					<button type="button" class="kl-btn !py-1 !px-2 !text-xs" onclick={() => theme.toggleQuick()}>
						Тема: {theme.effective === 'dark' ? 'Тёмная' : 'Светлая'}
					</button>
					{#if !app.auth.devMode}
						<button type="button" class="kl-btn !py-1 !px-2 !text-xs" onclick={() => app.logout()}>
							Выйти
						</button>
					{/if}
				</div>
			</div>
		</aside>

		<div class="flex flex-col min-w-0">
			<header
				class="flex items-center justify-between flex-wrap gap-3 px-5 lg:px-7 py-4 border-b"
				style="background: var(--surface); border-color: var(--border);"
			>
				<div>
					<h1 class="text-[19px] font-bold tracking-tight m-0 leading-snug">{currentMeta.title}</h1>
					<p class="text-xs m-0 mt-0.5" style="color: var(--text-muted);">{currentMeta.sub}</p>
				</div>
				<span
					class="kl-badge"
					style="background: {app.sseConnected ? 'var(--ok-soft)' : 'var(--warn-soft)'}; color: {app.sseConnected ? 'var(--ok)' : 'var(--warn)'};"
				>
					<span class="w-1.5 h-1.5 rounded-full bg-current"></span>
					{app.sseConnected ? 'SSE подключён' : 'SSE переподключение'}
				</span>
			</header>

			<main class="p-5 lg:p-7 max-w-[1180px] w-full">
				{@render children()}
			</main>
		</div>
	</div>

	<div class="fixed right-4 bottom-4 z-50 flex flex-col gap-2 pointer-events-none" aria-live="polite">
		{#each app.toasts as t (t.id)}
			<div
				class="pointer-events-auto px-3.5 py-2.5 rounded-md text-[13px] font-medium shadow-lg"
				style="background: var(--text); color: var(--bg);"
			>
				{t.text}
			</div>
		{/each}
	</div>
{/if}
