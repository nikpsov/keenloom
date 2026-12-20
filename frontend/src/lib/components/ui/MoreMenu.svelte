<script lang="ts">
	import type { Snippet } from 'svelte';
	import { onMount } from 'svelte';
	import Icon from './Icon.svelte';

	/**
	 * Единое выпадающее меню «Ещё» на базе `<details class="kl-more-menu">`.
	 * Автоматически закрывается по клику вне меню, по `Escape` и при клике по любому пункту внутри.
	 */
	let {
		label = 'Ещё действия',
		buttonClass = '',
		icon = 'more',
		text = '',
		children
	}: {
		label?: string;
		buttonClass?: string;
		text?: string;
		icon?: 'more' | 'chevron-down';
		children: Snippet<[close: () => void]>;
	} = $props();

	let detailsEl: HTMLDetailsElement | undefined = $state(undefined);

	function close() {
		if (detailsEl) detailsEl.open = false;
	}

	onMount(() => {
		const onDocClick = (e: MouseEvent) => {
			if (!detailsEl?.open) return;
			const target = e.target as Node | null;
			if (target && !detailsEl.contains(target)) {
				detailsEl.open = false;
			}
		};
		const onKeyDown = (e: KeyboardEvent) => {
			if (e.key === 'Escape' && detailsEl?.open) {
				if (detailsEl.contains(document.activeElement)) detailsEl.querySelector('summary')?.focus();
				e.preventDefault();
				detailsEl.open = false;
			}
		};
		document.addEventListener('click', onDocClick);
		document.addEventListener('keydown', onKeyDown);
		return () => {
			document.removeEventListener('click', onDocClick);
			document.removeEventListener('keydown', onKeyDown);
		};
	});
</script>

<details bind:this={detailsEl} class="kl-more-menu" class:has-text={!!text} class:is-links={icon === 'chevron-down'}>
	<summary aria-label={label} title={label} class={buttonClass}>
		{#if text}<span>{text}</span>{/if}
		<Icon name={icon} size={16} />
	</summary>
	<div class="kl-more-menu-pop" role="menu">
		{@render children(close)}
	</div>
</details>
