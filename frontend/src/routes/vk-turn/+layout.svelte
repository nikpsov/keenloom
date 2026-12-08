<script lang="ts">
	import { page } from '$app/state';
	import { app } from '$lib/app.svelte';
	import ComponentGuard from '$lib/components/ComponentGuard.svelte';

	let { children } = $props();

	const comp = $derived(app.getComponent('vk-turn'));
	const counts = $derived(comp?.summary?.counts);

	const tabs = $derived([
		{ href: '/vk-turn/clients', label: 'Клиенты', count: counts?.clients ?? null },
		{ href: '/vk-turn/servers', label: 'Серверы', count: counts?.servers ?? null },
		{ href: '/vk-turn/accounts', label: 'Аккаунты', count: counts?.accounts ?? null },
		{
			href: '/vk-turn/cores',
			label: 'Ядра',
			count: counts?.coreUpdates && counts.coreUpdates > 0 ? `${counts.coreUpdates} обн.` : null
		}
	]);
</script>

<ComponentGuard id="vk-turn" name="VK TURN">
	<div class="mb-4">
		<div class="flex items-center gap-2.5 flex-wrap">
			<h1 class="text-[22px] font-bold tracking-tight m-0 leading-tight">VK TURN</h1>
			<span class="kl-badge kl-badge-blue">MRTT + qWDTT</span>
		</div>
		<p class="text-[13px] m-0 mt-1" style="color: var(--text-muted);">
			Управление TURN-туннелями через VK Calls, VK Teams и MAX: клиенты, серверы раздачи, аккаунты и независимые ядра.
		</p>
	</div>

	<nav class="kl-tablist kl-tablist-vk" aria-label="Разделы VK TURN">
		{#each tabs as tab}
			{@const active = page.url.pathname === tab.href}
			<a href={tab.href} class="kl-tab" aria-current={active ? 'page' : undefined}>
				<span>{tab.label}</span>
				{#if tab.count !== null && tab.count !== undefined}
					<span class="kl-tab-count tabular">{tab.count}</span>
				{/if}
			</a>
		{/each}
	</nav>

	{@render children()}
</ComponentGuard>
