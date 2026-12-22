<script lang="ts">
	let { values, detailed = false }: { values?: (number | null)[]; detailed?: boolean } = $props();
	let bins = $derived(values ?? Array<null>(24).fill(null));
	let known = $derived(bins.filter((v): v is number => v !== null));
	let down = $derived(known.reduce((sum, v) => sum + 60 - v, 0));
	let percent = $derived(
		known.length ? (100 - (down * 100) / (known.length * 60)).toLocaleString('ru-RU', { maximumFractionDigits: 1 }) + '%' : '—'
	);
	let selected = $state(23);
	let value = $derived(bins[selected]);
	const startHour = $derived((new Date().getHours() + 1) % 24);
	function hour(i: number) {
		return String((startHour + i) % 24).padStart(2, '0') + ':00';
	}
	let detail = $derived(
		(startHour + selected < 24 ? 'Вчера' : 'Сегодня') +
			' · ' +
			hour(selected) +
			'–' +
			hour(selected + 1) +
			' · ' +
			(value === null ? 'Нет данных' : value === 60 ? 'Без перебоев' : 60 - value + ' мин без связи')
	);
	let summary = $derived(
		!known.length
			? 'Нет данных'
			: down + ' мин без связи' + (known.length < 24 ? ' · Нет данных за ' + (24 - known.length) + ' ч' : '')
	);
</script>

<div class:detailed class="uptime" title={detailed ? undefined : 'Доступность за 24 ч · ' + summary}>
	{#if detailed}<strong>Связь за сутки</strong>{/if}
	<div class="bars">
		{#each bins as v, i}
			<i class:missing={v === null} class:partial={v !== null && v > 0 && v < 60} class:lost={v === 0} class:active={detailed && selected === i}></i>
		{/each}
		{#if detailed}
			<input
				type="range"
				min="0"
				max="23"
				aria-label="Час проверки"
				aria-valuetext={detail}
				bind:value={selected}
				onpointermove={(e) => {
					if (e.pointerType === 'mouse' && !e.buttons)
						selected = Math.min(23, Math.max(0, Math.floor((e.offsetX * 24) / e.currentTarget.clientWidth)));
				}}
			/>
		{/if}
	</div>
	<b aria-label={'Доступность за 24 ч · ' + percent}>{percent}</b>
	{#if detailed}<span>{detail}</span><span>{summary}</span>{/if}
</div>

<style>
	.uptime {
		display: flex;
		align-items: center;
		gap: 8px;
		font-size: 12px;
		font-variant-numeric: tabular-nums;
	}
	.bars {
		position: relative;
		display: flex;
		width: 71px;
		gap: 1px;
		height: 13px;
	}
	i {
		flex: 1;
		background: var(--ok);
		border-radius: 2px;
	}
	.missing {
		background: var(--text-muted);
		opacity: 0.28;
	}
	.partial {
		background: var(--warn);
	}
	.lost {
		background: var(--err);
	}
	.detailed {
		margin: 0;
		padding: 16px 0;
		border-bottom: 1px solid var(--border);
		display: grid;
		grid-template-columns: 1fr auto;
		font-size: var(--fs-sub);
	}
	.detailed .bars {
		grid-row: 2;
		grid-column: 1 / -1;
		width: 100%;
		height: 28px;
		gap: 3px;
		margin: 6px 0;
	}
	.detailed i {
		border-radius: 4px;
	}
	input {
		position: absolute;
		inset: -6px 0;
		margin: 0;
		width: 100%;
		height: 40px;
		opacity: 0;
		cursor: crosshair;
	}
	.active {
		outline: none;
	}
	.detailed:hover .active,
	.bars:focus-within .active {
		outline: 1px solid var(--text);
	}
	.bars:focus-within {
		outline: 2px solid var(--accent);
		outline-offset: 5px;
	}
	span {
		grid-column: 1 / -1;
		font-size: 12px;
	}
	span:last-child {
		color: var(--text-muted);
	}
	.uptime:not(.detailed) {
		padding: 0;
		gap: 8px;
		color: var(--text-muted);
		font-size: 11px;
	}
	.uptime:not(.detailed) .bars {
		width: 120px;
		flex: none;
		height: 3px;
		gap: 2px;
	}
	.uptime:not(.detailed) i {
		background: color-mix(in srgb, var(--text-muted) 65%, var(--ok));
		opacity: 0.45;
		border-radius: 1px;
	}
	.uptime:not(.detailed) .missing {
		background: var(--text-muted);
		opacity: 0.18;
	}
	.uptime:not(.detailed) .partial {
		background: var(--warn);
		opacity: 0.75;
	}
	.uptime:not(.detailed) .lost {
		background: var(--err);
		opacity: 0.75;
	}
	.uptime b,
	.uptime strong {
		font-weight: 500;
	}
</style>
