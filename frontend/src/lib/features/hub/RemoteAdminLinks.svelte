<script lang="ts">
	import { copyText } from '$lib/clipboard';
	import { app } from '$lib/app.svelte';
	import type { HubNodeView } from '$lib/api';
	import MoreMenu from '$lib/components/ui/MoreMenu.svelte';
	import { serviceLink } from './services';
	/**
	 * Кнопки быстрого перехода в веб-интерфейсы удалённого роутера (`keenloom ↗` и `Keenetic ↗`).
	 */
	let {
		node,
		ip,
		keenloomPort = 7780,
		ndmsPort = 80,
		targetName = '',
		stretch = false
	}: {
		node?: HubNodeView;
		ip: string;
		keenloomPort?: number;
		ndmsPort?: number;
		targetName?: string;
		stretch?: boolean;
	} = $props();
	async function copy(value: string) {
		if (await copyText(value)) app.notifySuccess('Скопировано');
		else app.notifyError('Скопируйте текст вручную в настройках узла');
	}
</script>

<a
	class="kl-btn kl-btn-sm no-underline {stretch || node ? 'flex-1 min-w-0' : ''}"
	href="http://{ip}:{keenloomPort || 7780}"
	target="_blank"
	rel="noopener noreferrer"
	title={targetName ? `Открыть keenloom на ${targetName}` : 'Открыть keenloom'}
>
	<span class="truncate">{node ? "KL " + (node.meta?.keenloomVer || "—") : "keenloom"} ↗</span>
</a>
<a
	class="kl-btn kl-btn-sm no-underline {stretch || node ? 'flex-1 min-w-0' : ''}"
	href="http://{ip}:{ndmsPort || 80}"
	target="_blank"
	rel="noopener noreferrer"
	title={targetName ? `Открыть Keenetic на ${targetName}` : 'Открыть веб-интерфейс Keenetic'}
>
	<span class="truncate">{node ? "OS: " + (node.meta?.osVersion || "—") : "Keenetic"} ↗</span>
</a>
{#if node?.services?.length}
	<MoreMenu icon="chevron-down" label="Дополнительные сервисы узла {targetName}" buttonClass="kl-btn kl-btn-sm kl-btn-icon-only">
		{#snippet children(close)}
			{#each node.services as service}
				{@const link = serviceLink(node, service)}
				{#if link.href}
					<a class="kl-more-menu-item no-underline" role="menuitem" href={link.href} target="_blank" rel="noopener noreferrer" onclick={close} title={link.href}>
						<span class="truncate">{service.name}</span> ↗
					</a>
				{/if}
				{#if link.copy}
					<button type="button" class="kl-more-menu-item" role="menuitem" title={service.target}
						onclick={() => { close(); void copy(service.target ?? ''); }}>
						<span class="truncate">Копировать · {service.name}</span>
					</button>
				{:else if !link.href}
					<button type="button" class="kl-more-menu-item" role="menuitem" disabled>
						<span class="whitespace-normal break-words">{service.name} — {link.error}</span>
					</button>
				{/if}
			{/each}
		{/snippet}
	</MoreMenu>
{/if}
