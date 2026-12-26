<script lang="ts">
	import { onDestroy } from 'svelte';

	/**
	 * Всплывающая подсказка `ⓘ` в Top Layer (`popover="manual"`).
	 * Корректно работает внутри `<dialog>`, на тач-устройствах и с клавиатуры (`Escape`, `aria-describedby`).
	 */
	let { text }: { text: string } = $props();

	const tipId = `kl-tip-${Math.random().toString(36).slice(2, 9)}`;

	let btnEl: HTMLButtonElement | undefined;
	let popEl: HTMLDivElement | undefined;
	let open = $state(false);
	let lastPointerType = '';

	function positionPopover() {
		if (!btnEl || !popEl) return;
		const r = btnEl.getBoundingClientRect();
		const pr = popEl.getBoundingClientRect();
		let top = r.top - pr.height - 8;
		if (top < 8) {
			top = r.bottom + 8;
		}
		let left = r.left + r.width / 2 - pr.width / 2;
		left = Math.max(8, Math.min(window.innerWidth - pr.width - 8, left));
		popEl.style.top = `${Math.round(top)}px`;
		popEl.style.left = `${Math.round(left)}px`;
	}

	function onKeyDown(e: KeyboardEvent) {
		if (!open || e.key !== 'Escape') return;
		// Первый Escape закрывает только справку, сохраняя ввод в <dialog>.
		e.preventDefault();
		e.stopPropagation();
		hide();
	}

	function onDocPointerDown(e: PointerEvent) {
		const target = e.target as Node | null;
		if (target && btnEl && !btnEl.contains(target)) {
			hide();
		}
	}

	function onAnyScroll() {
		hide();
	}

	function attachGlobalListeners() {
		if (typeof document === 'undefined') return;
		document.addEventListener('keydown', onKeyDown, true);
		document.addEventListener('pointerdown', onDocPointerDown);
		window.addEventListener('scroll', onAnyScroll, true);
		window.addEventListener('resize', onAnyScroll);
	}

	function detachGlobalListeners() {
		if (typeof document === 'undefined') return;
		document.removeEventListener('keydown', onKeyDown, true);
		document.removeEventListener('pointerdown', onDocPointerDown);
		window.removeEventListener('scroll', onAnyScroll, true);
		window.removeEventListener('resize', onAnyScroll);
	}

	function show() {
		if (!btnEl || !popEl) return;
		try {
			if (typeof popEl.showPopover === 'function' && !popEl.matches(':popover-open')) {
				popEl.showPopover();
			}
		} catch {
			// fallback if popover API is unavailable
		}
		open = true;
		positionPopover();
		attachGlobalListeners();
	}

	function hide() {
		if (!open) return;
		open = false;
		detachGlobalListeners();
		if (!popEl) return;
		try {
			if (typeof popEl.hidePopover === 'function' && popEl.matches(':popover-open')) {
				popEl.hidePopover();
			}
		} catch {
			// ignore
		}
	}

	function handlePointerDown(e: PointerEvent) {
		lastPointerType = e.pointerType;
	}

	function handleMouseEnter() {
		// На тач-экранах браузер эмулирует mouseenter перед click — пропускаем, чтобы тап не закрывал тултип.
		if (lastPointerType === 'touch') return;
		show();
	}

	function handleFocus() {
		if (lastPointerType === 'touch') return;
		show();
	}

	function handleClick(e: MouseEvent) {
		e.preventDefault();
		e.stopPropagation();
		if (open) hide();
		else show();
	}

	onDestroy(() => {
		detachGlobalListeners();
	});
</script>

<button
	bind:this={btnEl}
	type="button"
	class="kl-info-tip"
	aria-label="Справка"
	aria-describedby={open ? tipId : undefined}
	onpointerdown={handlePointerDown}
	onmouseenter={handleMouseEnter}
	onmouseleave={hide}
	onfocus={handleFocus}
	onblur={hide}
	onclick={handleClick}
>i</button>

<div
	bind:this={popEl}
	id={tipId}
	popover="manual"
	role="tooltip"
	class="kl-float-tip"
	class:is-open={open}
>
	{text}
</div>

<style>
	.kl-info-tip {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		width: 16px;
		height: 16px;
		padding: 0;
		border-radius: 50%;
		border: 1px solid var(--border-strong);
		background: var(--surface-2);
		color: var(--text-faint);
		font-size: 11px;
		font-weight: 700;
		line-height: 1;
		cursor: help;
		flex: none;
		transition: color 140ms, border-color 140ms, background-color 140ms;
	}
	.kl-info-tip:hover,
	.kl-info-tip:focus-visible {
		color: var(--accent);
		border-color: var(--accent);
		background: var(--accent-soft);
		outline: 2px solid var(--accent-soft);
		outline-offset: 1px;
	}
	.kl-float-tip {
		position: fixed;
		inset: auto;
		margin: 0;
		max-width: 300px;
		padding: 7px 10px;
		border-radius: 7px;
		background: var(--tip-bg);
		color: var(--tip-text);
		border: 1px solid var(--border-strong);
		box-shadow: 0 8px 22px rgba(0, 0, 0, 0.52);
		font-size: 12px;
		font-weight: 400;
		line-height: 1.45;
		text-transform: none;
		letter-spacing: normal;
		text-align: left;
		white-space: pre-line;
		pointer-events: none;
		opacity: 0;
		transition: opacity 120ms ease;
	}
	.kl-float-tip:popover-open,
	.kl-float-tip.is-open {
		opacity: 1;
	}
</style>
