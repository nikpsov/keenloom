<script lang="ts">
	let { text }: { text: string } = $props();

	let btnEl: HTMLButtonElement | undefined;
	let popEl: HTMLDivElement | undefined;
	let open = $state(false);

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

	function hide() {
		open = false;
		if (!popEl) return;
		try {
			if (typeof popEl.hidePopover === 'function' && popEl.matches(':popover-open')) {
				popEl.hidePopover();
			}
		} catch {
			// ignore
		}
	}

	function toggle(e: MouseEvent) {
		e.preventDefault();
		e.stopPropagation();
		if (open) hide();
		else show();
	}
</script>

<button
	bind:this={btnEl}
	type="button"
	class="kl-info-tip"
	aria-label={text}
	onmouseenter={show}
	onmouseleave={hide}
	onfocus={show}
	onblur={hide}
	onclick={toggle}
>i</button>

<div bind:this={popEl} popover="manual" role="tooltip" class="kl-float-tip" class:is-open={open}>
	{text}
</div>
