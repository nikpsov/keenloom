<script lang="ts">
	import Modal from '$lib/components/ui/Modal.svelte';

	let { open = $bindable(false) }: { open: boolean } = $props();
	let rows = $state<string[]>([]);
	let paused = $state(false);
	let reconnecting = $state(false);
	let hidden = $state(false);

	$effect(() => {
		if (!open) {
			rows = [];
			paused = false;
			return;
		}
		if (paused || hidden) return;
		const stream = new EventSource('/api/modules/routing/requests');
		stream.onopen = () => (reconnecting = false);
		stream.onerror = () => (reconnecting = true);
		stream.onmessage = (event) => {
			const message: unknown = JSON.parse(event.data);
			if (typeof message !== 'string') return;
			rows.unshift(new Date().toLocaleTimeString() + '  ' + message);
			if (rows.length > 100) rows.pop();
		};
		return () => stream.close();
	});
</script>

<svelte:document onvisibilitychange={() => (hidden = document.hidden)} />
<Modal bind:open title="Журнал запросов">
	<div class="kl-dialog-body flex flex-col gap-3">
		<p class="text-sm text-muted">Последние 100 событий DNS и подключений через ядро. При высокой нагрузке часть событий пропускается. При закрытии окна список очищается.</p>
		<div class="flex gap-2">
			<button class="kl-btn kl-btn-sm" type="button" onclick={() => (paused = !paused)}>{paused ? 'Продолжить' : 'Пауза'}</button>
			<button class="kl-btn kl-btn-sm" type="button" onclick={() => (rows = [])}>Очистить список</button>
		</div>
		{#if reconnecting && !paused}<p role="status">Нет связи с ядром. Проверьте, включена ли маршрутизация.</p>{/if}
		<div class="font-mono text-xs break-all divide-y divide-border">
			{#each rows as row}<div class="py-2">{row}</div>
			{:else}<p class="text-muted">Пока нет запросов.</p>{/each}
		</div>
	</div>
</Modal>
