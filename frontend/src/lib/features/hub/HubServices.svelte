<script lang="ts">
	import type { HubNodeView, HubPublicView } from '$lib/api';
	import { app } from '$lib/app.svelte';
	import Icon from '$lib/components/ui/Icon.svelte';
	import HubServiceAction from './HubServiceAction.svelte';
	import { serviceLink } from './services';

	let { hub, edit, connections }: {
		hub: HubPublicView;
		edit: (node: HubNodeView, index: number) => void;
		connections: () => void;
	} = $props();

	let query = $state('');
	let site = $state('');
	let filter = $state('all');
	let stars = $state<string[]>([]);
	let storageKey = $derived(JSON.stringify(['hub-stars', app.auth.login, hub.wgPublicKey || hub.name]));
	$effect(() => {
		try {
			const stored: unknown = JSON.parse(localStorage.getItem(storageKey) || '[]');
			stars = Array.isArray(stored) ? stored.filter(v => typeof v === 'string') : [];
		} catch { stars = []; }
	});

	function toggle(key: string) {
		const next = stars.includes(key) ? stars.filter(id => id !== key) : [...stars, key];
		try {
			localStorage.setItem(storageKey, JSON.stringify(next));
			stars = next;
		} catch { app.notifyError('Браузер не разрешил сохранить избранное'); }
	}

	let services = $derived(hub.nodes.flatMap(node => (node.services ?? []).map((service, index) => ({
		node, service, index, key: JSON.stringify([node.id, service.id ?? index]),
		error: serviceLink(node, service).error
	}))));
	let words = $derived(query.trim().toLowerCase().split(/\s+/));
	let matches = $derived(services.filter(({ node, service, key, error }) => {
		if (site && node.id !== site) return false;
		if (filter === 'stars' && !stars.includes(key)) return false;
		if (filter === 'errors' && !error) return false;
		const text = (node.name + ' ' + service.name).toLowerCase();
		return words.every(word => text.includes(word));
	}));
</script>

<div class="flex flex-wrap gap-2">
	<input class="kl-input grow basis-48 min-w-0" type="search" aria-label="Поиск сервисов" placeholder="Название сервиса или узла" bind:value={query} />
	<div class="min-w-0 grow">
		<select class="kl-select" aria-label="Узел" bind:value={site}>
			<option value="">Все узлы</option>
			{#each hub.nodes as node (node.id)}<option value={node.id}>{node.name}</option>{/each}
		</select>
	</div>
	<div class="grow">
		<select class="kl-select" aria-label="Показать сервисы" bind:value={filter}>
			<option value="all">Все сервисы</option>
			<option value="stars">Избранное</option>
			<option value="errors">Нужна настройка</option>
		</select>
	</div>
</div>
<div class="grid gap-3 md:grid-cols-2">
	{#each matches as item (item.key)}
		{@const { node, service, index, key } = item}
		<article class="kl-card p-4 flex flex-col gap-3 min-w-0">
			<div class="flex items-center justify-between gap-2">
				<div class="min-w-0">
					<strong class="block break-all">{service.name}</strong>
					<span class="kl-hint break-all">{node.name}</span>
				</div>
				<button type="button" class="kl-btn" aria-pressed={stars.includes(key)}
					aria-label="Избранное · {service.name} · {node.name}" onclick={() => toggle(key)}>
					<span class="text-lg text-accent">{stars.includes(key) ? '★' : '☆'}</span>
				</button>
			</div>
			<div class="flex flex-wrap gap-2 items-center">
				<HubServiceAction {node} {service} edit={() => edit(node,index)} />
				<button type="button" class="kl-btn kl-btn-sm" onclick={() => edit(node,index)}>
					<Icon name="edit" size={14} /> Изменить
				</button>
			</div>
		</article>
	{/each}
</div>
{#if !matches.length}
	<div class="kl-card p-5 text-center">
		{#if !services.length}
			<p class="kl-hint">Добавьте сервис в настройках узла на вкладке «Ссылки».</p>
			<button type="button" class="kl-btn mt-2" onclick={connections}>К подключениям</button>
		{:else}
			<p class="kl-hint">{filter === 'stars' && !stars.length ? 'Отметьте нужные сервисы звёздочкой в списке «Все сервисы».' : 'Ничего не найдено. Измените запрос или фильтр.'}</p>
		{/if}
	</div>
{/if}
