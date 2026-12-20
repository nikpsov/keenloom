<script lang="ts">
	import { onDestroy } from 'svelte';
	import { api, type RoutingDevice, type RoutingLiveConnection } from '$lib/api';
	import Icon from '$lib/components/ui/Icon.svelte';
	import Modal from '$lib/components/ui/Modal.svelte';
	import StatusBadge from '$lib/components/ui/StatusBadge.svelte';
	import { getErrorMessage } from '$lib/utils/errors';
	import { formatBytes } from '$lib/utils/format';

	let {
		open = $bindable(false),
		devices = []
	}: {
		open: boolean;
		devices: RoutingDevice[];
	} = $props();

	let items = $state<RoutingLiveConnection[]>([]);
	let loading = $state(false);
	let errMsg = $state('');
	let query = $state('');
	let autoRefresh = $state(true);
	let timer: ReturnType<typeof setInterval> | null = null;

	const filtered = $derived.by(() => {
		const q = query.trim().toLowerCase();
		if (!q) return items;
		return items.filter(
			(c) =>
				(c.host ?? '').toLowerCase().includes(q) ||
				(c.destIp ?? '').toLowerCase().includes(q) ||
				c.sourceIp.toLowerCase().includes(q) ||
				deviceName(c.sourceIp).toLowerCase().includes(q) ||
				(c.chains ?? []).join(' ').toLowerCase().includes(q)
		);
	});

	function deviceName(ip: string): string {
		if (!ip) return '—';
		const found = devices.find((d) => d.ip === ip);
		return found ? `${found.name} (${ip})` : ip;
	}

	async function load() {
		loading = true;
		errMsg = '';
		try {
			const res = await api.routingLiveConnections();
			items = res.connections ?? [];
		} catch (err) {
			errMsg = getErrorMessage(err, 'Не удалось получить список соединений');
		} finally {
			loading = false;
		}
	}

	function stopTimer() {
		if (timer !== null) {
			clearInterval(timer);
			timer = null;
		}
	}

	$effect(() => {
		stopTimer();
		if (!open) return;
		void load();
		if (autoRefresh) {
			timer = setInterval(() => {
				if (open && !document.hidden && !loading) void load();
			}, 2500);
		}
		return () => stopTimer();
	});

	onDestroy(stopTimer);
</script>

<Modal bind:open title="Активные соединения">
	<div class="kl-dialog-body flex flex-col gap-3">
		<div class="flex items-center justify-between gap-2 flex-wrap">
			<input
				class="kl-input flex-1 text-[13px]"
				type="search"
				placeholder="Фильтр по сайту, IP, устройству или выходу…"
				bind:value={query}
			/>
			<label class="flex items-center gap-1.5 text-[13px] text-secondary cursor-pointer">
				<input type="checkbox" switch bind:checked={autoRefresh} />
				<span>Авто</span>
			</label>
			<button type="button" class="kl-btn kl-btn-sm" disabled={loading} onclick={() => void load()}>
				<Icon name="refresh" size={14} />
				<span>Обновить</span>
			</button>
		</div>

		<p class="text-[12px] text-muted m-0">
			Показаны только соединения, проходящие через ядро маршрутизации (прямой трафик HWNAT здесь не отображается). Пока окно закрыто, опрос не ведётся.
		</p>

		{#if errMsg}
			<div class="kl-alert kl-alert-err" role="alert">{errMsg}</div>
		{:else if filtered.length === 0}
			<div class="kl-card p-4 text-[13px] text-muted">
				{loading ? 'Загрузка…' : 'Активных соединений через маршрутизацию сейчас нет.'}
			</div>
		{:else}
			<div class="kl-table-wrap max-h-96 overflow-y-auto">
				<table class="w-full text-left text-[13px]">
					<thead>
						<tr>
							<th class="py-2 px-2.5">Устройство</th>
							<th class="py-2 px-2.5">Сайт / Адрес</th>
							<th class="py-2 px-2.5">Выход</th>
							<th class="py-2 px-2.5 text-right">Трафик</th>
						</tr>
					</thead>
					<tbody>
						{#each filtered.slice(0, 100) as c (c.id)}
							<tr>
								<td class="py-2 px-2.5 text-[12px]">{deviceName(c.sourceIp)}</td>
								<td class="py-2 px-2.5 font-mono text-[12px]">
									{c.host || c.destIp}{c.destPort ? `:${c.destPort}` : ''}
									<span class="text-muted ml-1 uppercase">{c.network}</span>
								</td>
								<td class="py-2 px-2.5">
									<StatusBadge text={c.chains?.[0] || 'direct'} variant="blue" />
								</td>
								<td class="py-2 px-2.5 text-right text-[12px] text-muted tabular">
									↑{formatBytes(c.upload)} / ↓{formatBytes(c.download)}
								</td>
							</tr>
						{/each}
					</tbody>
				</table>
			</div>
		{/if}
	</div>
	<div class="kl-dialog-footer">
		<button type="button" class="kl-btn" onclick={() => (open = false)}>Закрыть</button>
	</div>
</Modal>
