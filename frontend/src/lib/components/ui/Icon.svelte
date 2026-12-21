<script lang="ts">
	/**
	 * Единый реестр SVG-иконок интерфейса (замена разрозненных инлайн-<svg>).
	 * Все иконки используют viewBox 0 0 24 24, stroke="currentColor" (кроме github с fill).
	 */
	export type IconName =
		| 'menu'
		| 'sun'
		| 'moon'
		| 'settings'
		| 'logout'
		| 'github'
		| 'chevron-left'
		| 'chevron-right'
		| 'chevron-down'
		| 'home'
		| 'shield'
		| 'network'
		| 'hub'
		| 'terminal'
		| 'edit'
		| 'trash'
		| 'refresh'
		| 'more'
		| 'copy'
		| 'check'
		| 'qr'
		| 'eye'
		| 'eye-off'
		| 'plus'
		| 'close'
		| 'external'
		| 'key'
		| 'upload'
		| 'download'
		| 'router'
		| 'tree'
		| 'office'
		| 'garage'
		| 'camera'
		| 'storage'
		| 'grid'
		| 'plug'
		| 'user';

	let {
		name,
		size = 16,
		strokeWidth = 2,
		class: className = ''
	}: {
		name: IconName;
		size?: number;
		strokeWidth?: number;
		class?: string;
	} = $props();
</script>

{#if name === 'github'}
	<svg
		width={size}
		height={size}
		viewBox="0 0 24 24"
		fill="currentColor"
		aria-hidden="true"
		class={className}
	>
		<path
			d="M12 2C6.48 2 2 6.58 2 12.26c0 4.53 2.87 8.37 6.84 9.73.5.09.68-.22.68-.49 0-.24-.01-.88-.01-1.72-2.78.62-3.37-1.37-3.37-1.37-.45-1.18-1.11-1.5-1.11-1.5-.91-.64.07-.63.07-.63 1 .07 1.53 1.06 1.53 1.06.89 1.57 2.34 1.12 2.91.85.09-.66.35-1.12.63-1.38-2.22-.26-4.56-1.14-4.56-5.07 0-1.12.39-2.04 1.03-2.76-.1-.26-.45-1.31.1-2.73 0 0 .84-.28 2.75 1.05A9.36 9.36 0 0 1 12 6.84c.85 0 1.71.12 2.51.35 1.91-1.33 2.75-1.05 2.75-1.05.55 1.42.2 2.47.1 2.73.64.72 1.03 1.64 1.03 2.76 0 3.94-2.34 4.81-4.57 5.06.36.32.68.94.68 1.9 0 1.37-.01 2.48-.01 2.82 0 .27.18.59.69.49A10.27 10.27 0 0 0 22 12.26C22 6.58 17.52 2 12 2z"
		/>
	</svg>
{:else}
	<svg
		width={size}
		height={size}
		viewBox="0 0 24 24"
		fill="none"
		stroke="currentColor"
		stroke-width={strokeWidth}
		stroke-linecap="round"
		stroke-linejoin="round"
		aria-hidden="true"
		class={className}
	>
		{#if name === 'menu'}
			<line x1="3" y1="6" x2="21" y2="6" />
			<line x1="3" y1="12" x2="21" y2="12" />
			<line x1="3" y1="18" x2="21" y2="18" />
		{:else if name === 'sun'}
			<circle cx="12" cy="12" r="4" />
			<path d="M12 2v2M12 20v2M4.93 4.93l1.41 1.41M17.66 17.66l1.41 1.41M2 12h2M20 12h2M6.34 17.66l-1.41 1.41M19.07 4.93l-1.41 1.41" />
		{:else if name === 'moon'}
			<path d="M21 12.79A9 9 0 1 1 11.21 3 7 7 0 0 0 21 12.79z" />
		{:else if name === 'settings'}
			<circle cx="12" cy="12" r="3" />
			<path d="M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 1 1-2.83 2.83l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 0 1-4 0v-.09A1.65 1.65 0 0 0 9 19.4a1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 1 1-2.83-2.83l.06-.06a1.65 1.65 0 0 0 .33-1.82 1.65 1.65 0 0 0-1.51-1H3a2 2 0 0 1 0-4h.09A1.65 1.65 0 0 0 4.6 9a1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 1 1 2.83-2.83l.06.06a1.65 1.65 0 0 0 1.82.33H9a1.65 1.65 0 0 0 1-1.51V3a2 2 0 0 1 4 0v.09a1.65 1.65 0 0 0 1 1.51 1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 1 1 2.83 2.83l-.06.06a1.65 1.65 0 0 0-.33 1.82V9a1.65 1.65 0 0 0 1.51 1H21a2 2 0 0 1 0 4h-.09a1.65 1.65 0 0 0-1.51 1z" />
		{:else if name === 'logout'}
			<path d="M9 21H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h4" />
			<polyline points="16 17 21 12 16 7" />
			<line x1="21" y1="12" x2="9" y2="12" />
		{:else if name === 'chevron-left'}
			<polyline points="15 18 9 12 15 6" />
		{:else if name === 'chevron-right'}
			<polyline points="9 18 15 12 9 6" />
		{:else if name === 'chevron-down'}
			<polyline points="6 9 12 15 18 9" />
		{:else if name === 'home'}
			<path d="M3 9l9-7 9 7v11a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z" />
			<polyline points="9 22 9 12 15 12 15 22" />
		{:else if name === 'shield'}
			<path d="M12 22s8-4 8-10V5l-8-3-8 3v7c0 6 8 10 8 10z" />
		{:else if name === 'network'}
			<circle cx="12" cy="5" r="3" />
			<circle cx="5" cy="19" r="3" />
			<circle cx="19" cy="19" r="3" />
			<line x1="10.5" y1="7.5" x2="6.5" y2="16.5" />
			<line x1="13.5" y1="7.5" x2="17.5" y2="16.5" />
		{:else if name === 'hub'}
			<circle cx="12" cy="12" r="3" />
			<circle cx="5" cy="6" r="2" />
			<circle cx="19" cy="6" r="2" />
			<circle cx="5" cy="18" r="2" />
			<circle cx="19" cy="18" r="2" />
			<line x1="6.7" y1="7.3" x2="9.7" y2="10" />
			<line x1="17.3" y1="7.3" x2="14.3" y2="10" />
			<line x1="6.7" y1="16.7" x2="9.7" y2="14" />
			<line x1="17.3" y1="16.7" x2="14.3" y2="14" />
		{:else if name === 'terminal'}
			<polyline points="4 17 10 11 4 5" />
			<line x1="12" y1="19" x2="20" y2="19" />
		{:else if name === 'edit'}
			<path d="M11 4H4a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h14a2 2 0 0 0 2-2v-7" />
			<path d="M18.5 2.5a2.121 2.121 0 0 1 3 3L12 15l-4 1 1-4 9.5-9.5z" />
		{:else if name === 'trash'}
			<polyline points="3 6 5 6 21 6" />
			<path d="M19 6l-1 14a2 2 0 0 1-2 2H8a2 2 0 0 1-2-2L5 6" />
			<path d="M10 11v6M14 11v6" />
			<path d="M9 6V4a1 1 0 0 1 1-1h4a1 1 0 0 1 1 1v2" />
		{:else if name === 'refresh'}
			<polyline points="23 4 23 10 17 10" />
			<path d="M20.49 15a9 9 0 1 1-2.12-9.36L23 10" />
		{:else if name === 'more'}
			<circle cx="12" cy="12" r="1.3" fill="currentColor" stroke="none" />
			<circle cx="19" cy="12" r="1.3" fill="currentColor" stroke="none" />
			<circle cx="5" cy="12" r="1.3" fill="currentColor" stroke="none" />
		{:else if name === 'copy'}
			<rect x="9" y="9" width="13" height="13" rx="2" ry="2" />
			<path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1" />
		{:else if name === 'check'}
			<polyline points="20 6 9 17 4 12" />
		{:else if name === 'qr'}
			<rect x="3" y="3" width="7" height="7" rx="1" />
			<rect x="14" y="3" width="7" height="7" rx="1" />
			<rect x="3" y="14" width="7" height="7" rx="1" />
			<path d="M14 14h3v3h-3zM18 18h3v3h-3zM14 20h1M20 14h1" />
		{:else if name === 'eye'}
			<path d="M1 12s4-8 11-8 11 8 11 8-4 8-11 8-11-8-11-8z" />
			<circle cx="12" cy="12" r="3" />
		{:else if name === 'eye-off'}
			<path d="M17.94 17.94A10.07 10.07 0 0 1 12 20c-7 0-11-8-11-8a18.45 18.45 0 0 1 5.06-5.94M9.9 4.24A9.12 9.12 0 0 1 12 4c7 0 11 8 11 8a18.5 18.5 0 0 1-2.16 3.19m-6.72-1.07a3 3 0 1 1-4.24-4.24" />
			<line x1="1" y1="1" x2="23" y2="23" />
		{:else if name === 'plus'}
			<line x1="12" y1="5" x2="12" y2="19" />
			<line x1="5" y1="12" x2="19" y2="12" />
		{:else if name === 'close'}
			<line x1="18" y1="6" x2="6" y2="18" />
			<line x1="6" y1="6" x2="18" y2="18" />
		{:else if name === 'external'}
			<path d="M18 13v6a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V8a2 2 0 0 1 2-2h6" />
			<polyline points="15 3 21 3 21 9" />
			<line x1="10" y1="14" x2="21" y2="3" />
		{:else if name === 'key'}
			<path d="M21 2l-2 2m-7.61 7.61a5.5 5.5 0 1 1-7.778 7.778 5.5 5.5 0 0 1 7.777-7.777zm0 0L15.5 7.5m0 0l3 3L22 7l-3-3m-3.5 3.5L19 4" />
		{:else if name === 'upload'}
			<path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4" />
			<polyline points="17 8 12 3 7 8" />
			<line x1="12" y1="3" x2="12" y2="15" />
		{:else if name === 'download'}
			<path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4" />
			<polyline points="7 10 12 15 17 10" />
			<line x1="12" y1="15" x2="12" y2="3" />
		{:else if name === 'router'}
			<path d="M3 14h18v6H3z M6 17h1m3 0h1m6-3V9M9 10a5 5 0 0 1 6 0M6 7a9 9 0 0 1 12 0" />
		{:else if name === 'tree'}
			<path d="M12 3 3 14h5l-3 4h14l-3-4h5zM12 18v4" />
		{:else if name === 'office'}
			<path d="M5 21V3h14v18zM9 7h1m4 0h1M9 11h1m4 0h1m-6 4h1m4 0h1M11 21v-3h2v3" />
		{:else if name === 'garage'}
			<path d="M3 21V8l9-5 9 5v13M6 21V10h12v11M6 14h12M6 18h12" />
		{:else if name === 'camera'}
			<path d="M3 6h12v12H3zM15 10l6-3v10l-6-3z" />
		{:else if name === 'storage'}
			<path d="M3 4h18v7H3zM3 14h18v6H3zM6 7h1m-1 10h1" />
		{:else if name === 'grid'}
			<path d="M3 3h7v7H3zM14 3h7v7h-7zM3 14h7v7H3zM14 14h7v7h-7z" />
		{:else if name === 'plug'}
			<path d="M12 22v-5" />
			<path d="M9 8V2M15 8V2" />
			<path d="M18 8v5a4 4 0 0 1-4 4h-4a4 4 0 0 1-4-4V8Z" />
		{:else if name === 'user'}
			<path d="M20 21v-2a4 4 0 0 0-4-4H8a4 4 0 0 0-4 4v2" />
			<circle cx="12" cy="7" r="4" />
		{/if}
	</svg>
{/if}
