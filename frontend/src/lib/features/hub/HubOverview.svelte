<script lang="ts">
	import { tick } from 'svelte';
	import type { HubNodeView, HubPublicView } from '$lib/api';
	import Icon from '$lib/components/ui/Icon.svelte';
	import { formatUptime } from '$lib/utils/format';
	import HubAvailability from './HubAvailability.svelte';
	import HubNodeDetails from './HubNodeDetails.svelte';
	import HubServiceAction from './HubServiceAction.svelte';
	import { siteIcon } from './icons';
	import { isAscActive } from './asc';

	let { hub, edit, add, connections }: {
		hub: HubPublicView;
		edit: (node: HubNodeView, index?: number) => void;
		add: () => void;
		connections: () => void;
	} = $props();

	let width = $state(0);
	let mobile = $derived(width < 740);
	let query = $state('');
	let selected = $state<string | undefined>();
	let nodes = $derived(hub.nodes.filter(n => n.name.toLowerCase().includes(query.trim().toLowerCase())));
	let current = $derived(selected === '' ? undefined : nodes.find(n => n.id === selected) ?? (mobile ? undefined : nodes[0]));
	let offline = $derived(hub.nodes.filter(n => n.enabled && !n.online));
	let online = $derived(hub.nodes.filter(n => n.online).length);
	let minute = $derived(Math.floor((hub.routerUptimeSec || 0) / 60));

	async function showOffline() {
		query = '';
		selected = offline[0].id;
		await tick();
		document.getElementById('branch-' + selected)?.focus();
	}
</script>

{#snippet details(node: HubNodeView)}
	<HubNodeDetails {node} {minute} {edit} {connections} />
{/snippet}

{#snippet rootDetails()}
	<aside class="kl-card p-4 flex flex-col gap-3 min-w-0">
		<strong class="break-all">{hub.name}</strong>
		<span>На связи {online} из {hub.nodes.length}</span>
		<span>Без перезагрузки · {hub.routerUptimeSec ? formatUptime(hub.routerUptimeSec) : '—'}</span>
		<span>{isAscActive(hub.wgAsc) ? 'AmneziaWG' : 'WireGuard'} · {hub.hubSubnet}</span>
		<button class="kl-btn kl-btn-sm" type="button" onclick={connections}>Управление подключениями</button>
	</aside>
{/snippet}

<div class="flex flex-wrap gap-x-4 gap-y-2 items-center">
	<span class="inline-flex items-center gap-2 font-semibold"><span class="kl-status-dot" class:up={online > 0}></span>На связи {online} из {hub.nodes.length}</span>
	{#if offline.length}
		<button class="text-err inline-flex items-center gap-1 min-w-0" type="button"
			onclick={showOffline}>
			<span class="truncate">{offline[0].name} · нет связи{offline.length > 1 ? ' (ещё ' + (offline.length - 1) + ')' : ''}</span><Icon name="chevron-right" size={14} />
		</button>
	{/if}
	<span class="kl-hint ml-auto">Сервисов · {hub.nodes.reduce((sum,n) => sum + (n.services?.length ?? 0), 0)}</span>
	<button type="button" class="kl-btn kl-btn-sm" onclick={add}><Icon name="plus" /> Добавить узел</button>
</div>
{#if hub.pendingTransport}
	<button class="kl-btn" type="button" onclick={connections}>Проверить переход на новые настройки туннеля</button>
{/if}
<div class="overview grid items-start gap-4 min-w-0" class:wide={!mobile} bind:clientWidth={width}>
	<section class="kl-card tree flex flex-col min-w-0" aria-label="Дерево сети">
		{#if hub.nodes.length > 5 || query}
			<input type="search" class="kl-input mb-3" placeholder="Найти узел" aria-label="Найти узел" bind:value={query} />
		{/if}
		<button type="button" class="kl-btn root w-full" aria-pressed={!current && (!mobile || selected === '')}
			onclick={() => selected = selected === '' ? undefined : ''}>
			<span class="kl-card-icon"><Icon name="router" size={22} /></span>
			<span class="flex flex-col text-left min-w-0">
				<strong class="truncate">{hub.name}</strong>
				<span class="kl-hint">Главный хаб</span>
			</span>
			{#if hub.routerUptimeSec}<span class="kl-hint ml-auto">{formatUptime(hub.routerUptimeSec)}</span>{/if}
		</button>
		{#if mobile && selected === ''}{@render rootDetails()}{/if}
		{#if !nodes.length}
			<p class="kl-hint text-center">{hub.nodes.length ? 'Нет узлов с таким названием.' : 'Добавьте первый узел, чтобы увидеть его на схеме.'}</p>
		{/if}
		<div>
			{#each nodes as node (node.id)}
				{@const active = current?.id === node.id}
				<div class="limb" class:offline={!node.online}>
					<button type="button" id="branch-{node.id}" class="kl-btn row w-full" aria-expanded={active}
						onclick={() => selected = active ? (mobile ? undefined : '') : node.id}>
						<span class="kl-card-icon"><Icon name={siteIcon(node.name)} size={20} /></span>
						<span class="min-w-0 flex flex-col text-left">
							<strong class="truncate" title={node.name}>{node.name}</strong>
							<span class="kl-hint">
								<span class="kl-status-dot inline-block" class:err={node.enabled && !node.online} class:up={node.online}></span>
								{!node.enabled ? 'Выключен' : node.online ? 'На связи' : 'Нет связи'}
							</span>
						</span>
						<span class="ml-auto" aria-hidden="true"></span>
						<HubAvailability strip={node.availability} />
						<span class="kl-hint inline-flex gap-1 items-center shrink-0">
							{#if mobile}<span class="sr-only">Сервисов</span>{:else}Сервисов · {/if}
							{node.services?.length ?? 0}
							{#if mobile}<Icon name="external" size={12} />{/if}
						</span>
						<span class="text-accent"><Icon name={active ? 'chevron-down' : 'chevron-right'} size={16} /></span>
					</button>
					{#if active && node.services?.length}
						<div class="leaves">
							{#each node.services as service, index}
								<div class="leaf">
									<HubServiceAction {node} {service} branch edit={() => edit(node,index)} />
								</div>
							{/each}
						</div>
					{/if}
				</div>
				{#if mobile && active}
					<div class="mt-2">{@render details(node)}</div>
				{/if}
			{/each}
		</div>
	</section>
	{#if !mobile}
		<div class="sticky top-16 min-w-0">
			{#if current}{@render details(current)}{:else}{@render rootDetails()}{/if}
		</div>
	{/if}
</div>

{#if nodes.length}
	<div class="legend kl-hint flex flex-wrap gap-x-4 gap-y-2">
		<span><i></i>На связи</span><span><i class="bg-warn"></i>Перебои</span>
		<span><i class="bg-err"></i>Нет связи</span><span><i class="bg-border-strong"></i>Нет данных</span>
		<span>1 деление ≈ 1 час</span>
	</div>
{/if}

<style>
	/* Align connectors to the centres of rows and leaves regardless of label length. */
	@media (prefers-reduced-motion: no-preference) {
		.leaves { animation: reveal .16s ease-out; }
		@keyframes reveal { from { opacity:0; transform:translateY(-.25rem); } }
	}
	.overview, .legend { --hub-good:color-mix(in srgb, var(--teal) 35%, var(--color-emerald-400, var(--ok))); }
	.legend span { display:inline-flex; align-items:center; gap:.4rem; }
	.legend i { width:.7rem; height:.7rem; border-radius:3px; background:var(--hub-good); }
	.legend .bg-warn { background:var(--warn); }
	.legend .bg-err { background:var(--err); }
	.legend .bg-border-strong { background:var(--border-strong); }
	.wide { grid-template-columns: minmax(0, 1fr) clamp(19rem, 29%, 24rem); }
	.tree { padding:1.25rem; border-radius:1rem; }
	.root, .row { justify-content:flex-start; min-height:4.75rem; gap:.85rem; border-radius:.85rem; border-color:var(--border); }
	.root { background:var(--bg); }
	.root .kl-hint, .row .kl-hint { font-weight:400; }
	.root .kl-card-icon { background:var(--surface); }
	.kl-card-icon { width:2.9rem; height:2.9rem; border-radius:.85rem; }
	.row { background:var(--surface); scroll-margin-top:5rem; }
	.row:hover, .root:hover { border-color:var(--accent-border); }
	.row[aria-expanded=true], .root[aria-pressed=true] { border-color:var(--accent); background:var(--accent-soft); box-shadow:0 0 0 3px var(--accent-soft); }
	.limb { position:relative; padding:.75rem 0 0 2.5rem; }
	.limb::before, .limb::after { content:''; position:absolute; left:1.25rem; }
	.limb::before { top:0; bottom:0; border-left:1px solid var(--accent); }
	.limb:last-child::before { bottom:auto; height:3.125rem; }
	.limb::after { top:3.125rem; width:1.25rem; border-top:1px solid var(--accent); }
	.offline::after { border-top:1px dashed var(--text-muted); }
	.leaves { display:grid; grid-template-columns:repeat(auto-fit,minmax(min(100%,7rem),1fr)); margin-left:.75rem; }
	.leaf { position:relative; min-width:0; padding: 1rem 0 0 .5rem; display:flex; }
	.leaf::before { content:''; position:absolute; top:.5rem; left:0; width:100%; border-top:1px solid var(--accent-border); }
	.leaf:first-child::before { left:50%; width:50%; }
	.leaf:last-child::before { width:50%; }
	.leaf:only-child::before { width:0; }
	.leaf::after { content:''; position:absolute; top:0; left:50%; height:1rem; border-left:1px solid var(--accent); }
	.leaf :global(.kl-btn) { font-weight:400; width:100%; min-height:3.5rem; background:var(--bg); border:1px solid var(--border); border-radius:.75rem; white-space:normal; overflow-wrap:anywhere; }
	.leaf :global(.kl-btn:hover) { border-color:var(--accent); }
	@container panel (width < 940px) {
		.tree { padding:.75rem; }
		.limb { padding-left:1.25rem; }
		.limb::before, .limb::after { left:.625rem; }
		.limb::after { width:.625rem; }
		.row, .root { gap:.5rem; padding-inline:.625rem; }
		.kl-card-icon { width:2.25rem; height:2.25rem; }
		.leaves { margin-left:0; }
	}
	@container panel (width < 380px) {
		.row .kl-card-icon { display:none; }
		.tree { padding:.5rem; }
	}
</style>
