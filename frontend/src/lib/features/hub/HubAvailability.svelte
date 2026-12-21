<script lang="ts">
	import { api, type HubAvailability } from '$lib/api';
	import { formatUptime } from '$lib/utils/format';

	let { strip = '', id, minute = 0 }: { strip?: string; id?: string; minute?: number } = $props();
	let history = $state<HubAvailability>();
	let failed = $state(false);
	let retry = $state(0);
	let selected = $state<number | null>(null);
	let bars = $derived(history?.hours.map(h => !h.observed ? '?' : !h.up ? '-' : h.up < h.observed ? '~' : '+').join('') || strip || '?'.repeat(24));
	let known = $derived(history?.hours.reduce((sum,h) => sum + h.observed, 0) ?? 0);
	let up = $derived(history?.hours.reduce((sum,h) => sum + h.up, 0) ?? 0);
	let outages = $derived(history?.hours.reduce((sum,h) => sum + h.outages, 0) ?? 0);
	let hour = $derived(selected !== null ? history?.hours[selected] : undefined);

	// Follow the existing status refresh. Miniatures never request individual histories.
	$effect(() => {
		if (!id || !strip) { history = undefined; failed = false; return; }
		void minute;
		void retry;
		const controller = new AbortController();
		failed = false;
		api.hubAvailability(id, controller.signal).then(result => {
			if (!controller.signal.aborted) history = result;
		}).catch(() => {
			if (!controller.signal.aborted) { history = undefined; failed = true; }
		});
		return () => controller.abort();
	});

	function clock(seconds: number) {
		return new Date(seconds * 1000).toLocaleTimeString('ru-RU', { hour: '2-digit', minute: '2-digit' });
	}

	function point(event: PointerEvent) {
		const rect = (event.currentTarget as HTMLElement).getBoundingClientRect();
		selected = Math.min(23, Math.max(0, Math.floor((event.clientX - rect.left) * 24 / rect.width)));
	}
</script>

{#snippet segments()}
	{#each bars.split('') as code, i}
		<span class:active={i === selected} data-state={code}></span>
	{/each}
{/snippet}

{#if !id}
	<span class="strip mini" aria-hidden="true">{@render segments()}</span>
{:else}
	<div class="flex flex-col gap-1">
		<div class="flex items-center justify-between gap-2">
			<strong>Связь за сутки</strong>
			{#if known && !failed}
				<strong class="tabular text-lg text-teal">{(100 * up / known).toLocaleString('ru-RU', { maximumFractionDigits: 2 })}%</strong>
			{/if}
		</div>
		<div class="relative">
			<div class="strip" aria-hidden="true">{@render segments()}</div>
			{#if history && !failed}
				<input class="picker" type="range" min="0" max="23" step="1" value={selected ?? 23}
					aria-label="Час наблюдения" aria-describedby="hour-detail"
					onpointermove={point} onpointerdown={point}
					oninput={e => selected = e.currentTarget.valueAsNumber}
					onfocus={() => selected ??= 23} />
			{/if}
		</div>
		<div class="flex justify-between kl-hint"><span>24 ч назад</span><span>12 ч</span><span>Сейчас</span></div>
		{#if failed}
			<button class="kl-btn kl-btn-sm" type="button" onclick={() => retry++}>Повторить загрузку истории</button>
		{:else if !strip || (history && !known)}
			<span class="kl-hint">Пока нет данных о связи.</span>
		{:else if history}
			<div id="hour-detail" class="kl-hint mt-2" aria-live="polite">
				{#if selected !== null && hour}
					{@const start = history.start + selected * 3600}
					{clock(start)}–{clock(Math.min(history.end, start + 3600))} ·
					{hour.observed ? 'На связи ' + formatUptime(hour.up) + ' из ' + formatUptime(hour.observed) : 'Нет данных'}
				{:else if up === known}
					Связь не прерывалась
				{:else}
					Без связи {formatUptime(known - up)} · Обрывов {outages}
				{/if}
			</div>
			{#if known < history.end - history.start}
				<span class="kl-hint">Наблюдение · {formatUptime(known)}</span>
			{/if}
		{:else}
			<span class="kl-hint">Загрузка истории…</span>
		{/if}
	</div>
{/if}

<style>
	/* A single touch target covers all 24 hours, including gaps between bars. */
	.strip { display:flex; gap: 3px; height: 2rem; margin-block: .4rem; }
	.strip span { flex: 1; background: var(--border-strong); border-radius: 5px; }
	.strip [data-state="+"] { background:var(--hub-good, var(--ok)); }
	.strip [data-state="-"] { background:var(--err); }
	.strip [data-state="~"] { background:var(--warn); }
	.strip .active { outline: 2px solid var(--text); outline-offset: 1px; }
	.mini { width: 6rem; gap: 1px; height: .75rem; flex-shrink: 0; margin: 0; }
	@container panel (width < 740px) {
		.mini { width: clamp(4rem, 19cqi, 7rem); height: .75rem; }
	}
	.picker { position:absolute; inset:0; width:100%; height:100%; opacity:0; cursor:pointer; margin:0; }
	.relative:focus-within .strip { outline: 2px solid var(--accent); outline-offset: 3px; }
</style>
