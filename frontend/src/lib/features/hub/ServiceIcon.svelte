<script lang="ts">
	import { resolveServiceIcon } from './icons';

	let { icon, size = 18 }: { icon?: string; size?: number } = $props();
	let kind = $derived(resolveServiceIcon(icon));
</script>

<svg
	width={size}
	height={size}
	viewBox="0 0 24 24"
	fill="none"
	stroke="currentColor"
	stroke-width="1.8"
	stroke-linecap="round"
	stroke-linejoin="round"
	aria-hidden="true"
	data-icon={kind}
>
	{#if kind === 'Дом'}
		<path d="M2 11 12 3l10 8M5 9v12h5v-7h4v7h5V9" />
	{:else if kind === 'Принтер'}
		<path d="M6 8V3h12v5M6 17H2V8h20v9h-4M6 14h12v7H6zM17 11h1" />
	{:else if kind === 'Сервер'}
		<rect x="3" y="3" width="18" height="8" rx="2" /><rect x="3" y="13" width="18" height="8" rx="2" /><path d="M7 7h1m-1 10h1" />
	{:else if kind === 'Камера'}
		<rect x="2" y="6" width="14" height="12" rx="2" /><path d="m16 10 6-3v10l-6-3" />
	{:else if kind === 'Диск'}
		<path d="m2 14 3-9h14l3 9" /><rect x="2" y="13" width="20" height="7" rx="2" /><path d="M6 16.5h.1m4 0h.1" />
	{:else if kind === 'Облако'}
		<path d="M6 19a5 5 0 0 1 0-10 7 7 0 0 1 14 2 4 4 0 0 1-1 8Z" />
	{:else if kind === 'Терминал'}
		<path d="M2 4h20v16H2ZM6 9l3 3-3 3m6 0h5" />
	{:else}
		<path d="M10 13a5 5 0 0 0 7.54.54l3-3a5 5 0 0 0-7.07-7.07l-1.72 1.71" />
		<path d="M14 11a5 5 0 0 0-7.54-.54l-3 3a5 5 0 0 0 7.07 7.07l1.71-1.71" />
	{/if}
</svg>
