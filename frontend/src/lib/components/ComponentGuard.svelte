<script lang="ts">
	import type { Snippet } from 'svelte';
	import { app } from '$lib/app.svelte';

	let {
		id,
		name,
		children
	}: {
		id: string;
		name: string;
		children: Snippet;
	} = $props();

	const active = $derived(app.isComponentActive(id));
</script>

{#if !app.componentsLoaded}
	<div class="kl-card p-6 text-[13px]" style="color: var(--text-muted);">Загрузка компонента…</div>
{:else if !active}
	<div class="kl-card p-6 flex flex-col items-start gap-3">
		<span class="kl-badge kl-badge-warn">Компонент не активен</span>
		<h2 class="text-[17px] font-semibold m-0">Компонент «{name}» не установлен или отключён</h2>
		<p class="text-[13px] m-0 max-w-[60ch]" style="color: var(--text-muted);">
			Установите или включите этот компонент в разделе «Настройки → Компоненты», чтобы получить доступ к его функциям.
		</p>
		<div class="flex items-center gap-2 mt-1">
			<a href="/settings?tab=components" class="kl-btn kl-btn-primary no-underline">Открыть Компоненты</a>
			<a href="/" class="kl-btn no-underline">На обзор системы</a>
		</div>
	</div>
{:else}
	{@render children()}
{/if}
