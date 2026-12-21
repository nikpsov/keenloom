<script lang="ts">
	import type { HubNodeView, NodeService } from '$lib/api';
	import { app } from '$lib/app.svelte';
	import { copyText } from '$lib/clipboard';
	import Icon from '$lib/components/ui/Icon.svelte';
	import { linkIcon } from './icons';
	import { serviceLink, serviceBlock } from './services';

	let { node, service, edit, branch = false, list = false }: {
		node: HubNodeView;
		service: NodeService;
		edit: () => void;
		branch?: boolean;
		list?: boolean;
	} = $props();

	let link = $derived(serviceLink(node, service));
	let reason = $derived(serviceBlock(node) || link.error);
	async function copy() {
		if (await copyText(service.target ?? '')) app.notifySuccess('Команда скопирована');
		else app.notifyError('Скопируйте команду в настройках узла');
	}
</script>

{#if reason && !branch}
	<span class="kl-hint whitespace-normal break-words">{reason}</span>
{:else if reason}
	<button type="button" class="kl-btn kl-btn-sm flex-col min-w-0 max-w-full" onclick={edit}>
		<span class="truncate max-w-full">{service.name}</span>
		<span class="text-muted whitespace-normal break-words max-w-full">{reason}</span>
	</button>
{:else if link.href}
	<a class="kl-btn kl-btn-sm no-underline min-w-0" href={link.href} target="_blank" rel="noopener noreferrer"
		aria-label="Открыть {service.name} · {node.name}">
		{#if branch}
			<span class="text-accent"><Icon name={linkIcon(service.name)} size={17} /></span>
			<span class="truncate">{service.name}</span>
			{#if list}<span class="ml-auto text-accent"><Icon name="chevron-right" size={15} /></span>{/if}
		{:else}
			Открыть <Icon name="external" size={14} />
		{/if}
	</a>
{:else if link.copy}
	<button type="button" class="kl-btn kl-btn-sm min-w-0" onclick={() => void copy()}
		aria-label="Копировать команду {service.name} · {node.name}">
		<span class="truncate">{branch ? service.name : 'Копировать команду'}</span><Icon name="copy" size={14} />
	</button>
{/if}
