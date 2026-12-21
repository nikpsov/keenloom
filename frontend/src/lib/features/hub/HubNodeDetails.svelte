<script lang="ts">
	import type { HubNodeView } from '$lib/api';
	import { formatUptime, formatBytes } from '$lib/utils/format';
	import RemoteAdminLinks from './RemoteAdminLinks.svelte';
	import HubAvailability from './HubAvailability.svelte';
	import { serviceBlock } from './services';

	let { node, minute, edit, connections }: {
		node: HubNodeView;
		minute: number;
		edit: (node: HubNodeView, index?: number) => void;
		connections: () => void;
	} = $props();
	let meta = $derived(node.meta);
	let last = $derived(Date.parse(meta?.lastCheckin ?? ''));
	import Icon from '$lib/components/ui/Icon.svelte';
	import HubServiceAction from './HubServiceAction.svelte';
	import { siteIcon } from './icons';
</script>

<aside class="kl-card p-5 flex flex-col gap-4 min-w-0 break-words" aria-label="Сведения об узле">
	<div class="flex items-center gap-3">
		<span class="kl-card-icon"><Icon name={siteIcon(node.name)} size={24} /></span>
		<div class="min-w-0">
			<h3 class="font-semibold m-0 text-xl break-all">{node.name}</h3>
			<span class="kl-hint inline-flex gap-2 items-center">
				<span class="kl-status-dot" class:up={node.online} class:err={node.enabled && !node.online}></span>
				{!node.enabled ? 'Выключен' : node.online ? 'На связи' : 'Нет связи'}
			</span>
		</div>
	</div>
	<div class="py-4 border-y border-border flex flex-col gap-2">
		<div class="flex flex-wrap justify-between gap-1"><span class="text-muted">Адрес узла</span>{node.tunnelIp}</div>
		<div class="flex flex-wrap justify-between gap-1"><span class="text-muted">Без перезагрузки</span><strong>{meta?.routerUptimeSec ? formatUptime(meta.routerUptimeSec) : '—'}</strong></div>
	</div>
	{#key node.id}
		<HubAvailability id={node.id} strip={node.availability} {minute} />
	{/key}
	{#if node.pendingSubnets?.length}
		<button class="kl-btn kl-btn-sm" type="button" onclick={connections}>Проверить сети в подключениях</button>
	{/if}
	{#if !serviceBlock(node) && node.services?.length}
		<div class="link-list">
			<strong>Сервисы · {node.services.length}</strong>
			{#each node.services as service, index}
				<HubServiceAction {node} {service} branch list edit={() => edit(node,index)} />
			{/each}
		</div>
	{/if}
	<details class="border-t border-border pt-3">
		<summary class="cursor-pointer text-accent">Сведения и управление</summary>
		<div class="flex flex-col gap-2 mt-3">
			{#if meta?.model}<strong>{meta.model}</strong>{/if}
			<span class="kl-hint">Последние данные · {last > 0 ? new Date(last).toLocaleString('ru-RU') : '—'}</span>
			<span class="kl-hint">KeeneticOS {meta?.osVersion || '—'} · Keenloom {meta?.keenloomVer || '—'}</span>
			<span class="kl-hint">Принято {node.rxBytes == null ? '—' : formatBytes(node.rxBytes)} · Отправлено {node.txBytes == null ? '—' : formatBytes(node.txBytes)}</span>
			{#if serviceBlock(node)}
				<span class="kl-hint">{serviceBlock(node)}</span>
			{:else}
				<div class="flex flex-wrap gap-2">
					<RemoteAdminLinks stretch ip={node.tunnelIp} keenloomPort={meta?.keenloomPort} ndmsPort={meta?.ndmsHttpPort} targetName={node.name} />
				</div>
			{/if}
			<div class="flex flex-wrap gap-2">
				<button type="button" class="kl-btn kl-btn-sm grow" onclick={() => edit(node)}>Настройки узла</button>
				<button type="button" class="kl-btn kl-btn-sm grow" onclick={() => edit(node, node.services?.length ?? 0)}>Ссылки</button>
			</div>
		</div>
	</details>
</aside>

<style>
	aside { border-radius:1rem; }
	.kl-card-icon { width:3rem; height:3rem; border-radius:.85rem; }
	.link-list :global(.kl-btn) { width:100%; min-height: 3rem; justify-content:flex-start; padding-inline:0; background:transparent; border:0; border-radius:0; border-bottom:1px solid var(--border); }
	.link-list :global(.kl-btn:hover) { color:var(--accent); }
	.link-list :global(.kl-btn:last-child) { border-bottom:0; }
	@container panel (width < 740px) {
		aside { padding:1rem; }
		.link-list { display:none; }
		aside :global(.kl-btn) { min-height: 44px; }
	}
</style>
