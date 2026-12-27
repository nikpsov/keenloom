<script lang="ts">
	import { onMount } from 'svelte';
	import { page } from '$app/state';
	import { app } from '$lib/app.svelte';
	import AccessTab from '$lib/features/settings/AccessTab.svelte';
	import BackupsTab from '$lib/features/settings/BackupsTab.svelte';
	import ComponentsTab from '$lib/features/settings/ComponentsTab.svelte';
	import GeneralTab from '$lib/features/settings/GeneralTab.svelte';
	import NetworkTab from '$lib/features/settings/NetworkTab.svelte';
	import SystemTab from '$lib/features/settings/SystemTab.svelte';
	import UpdatesTab from '$lib/features/settings/UpdatesTab.svelte';

	type SettingsTab = 'general' | 'network' | 'components' | 'updates' | 'backups' | 'access' | 'system';

	const tabs: { id: SettingsTab; label: string }[] = [
		{ id: 'general', label: 'Общие' },
		{ id: 'network', label: 'Сеть' },
		{ id: 'components', label: 'Компоненты' },
		{ id: 'updates', label: 'Обновления' },
		{ id: 'backups', label: 'Бэкапы' },
		{ id: 'access', label: 'Доступ' },
		{ id: 'system', label: 'Система' }
	];

	function isSettingsTab(raw: string | null): raw is SettingsTab {
		return raw !== null && tabs.some((t) => t.id === raw);
	}

	let activeTab = $state<SettingsTab>('general');
	let tabButtons = $state<(HTMLButtonElement | null)[]>([]);

	const hasNativeFocusgroup = $derived(
		typeof HTMLElement !== 'undefined' && Object.hasOwn(HTMLElement.prototype, 'focusGroup')
	);

	function selectTab(id: SettingsTab, shouldFocus = false) {
		activeTab = id;
		const idx = tabs.findIndex((t) => t.id === id);
		const btn = tabButtons[idx];
		if (btn) {
			if (shouldFocus) btn.focus();
			try {
				btn.scrollIntoView({ block: 'nearest', inline: 'nearest' });
			} catch {
				// ignore
			}
		}
	}

	function onTabKeydown(e: KeyboardEvent, idx: number) {
		if (hasNativeFocusgroup) return;
		let next: number | null = null;
		if (e.key === 'ArrowRight') next = (idx + 1) % tabs.length;
		else if (e.key === 'ArrowLeft') next = (idx - 1 + tabs.length) % tabs.length;
		else if (e.key === 'Home') next = 0;
		else if (e.key === 'End') next = tabs.length - 1;
		if (next !== null) {
			e.preventDefault();
			selectTab(tabs[next].id, true);
		}
	}

	onMount(() => {
		const urlTab = page.url.searchParams.get('tab');
		if (isSettingsTab(urlTab)) {
			activeTab = urlTab;
		}
		void app.refreshComponents();
	});
</script>

<div>
	<div
		class="kl-tablist"
		role="tablist"
		focusgroup="tablist nomemory"
		aria-label="Разделы настроек"
	>
		{#each tabs as t, i (t.id)}
			{@const selected = activeTab === t.id}
			<button
				bind:this={tabButtons[i]}
				type="button"
				role="tab"
				id="set-tab-{t.id}"
				aria-controls="set-panel-{t.id}"
				class="kl-tab"
				aria-selected={selected}
				focusgroupstart={selected ? '' : undefined}
				tabindex={hasNativeFocusgroup ? undefined : selected ? 0 : -1}
				onclick={() => selectTab(t.id)}
				onfocus={() => {
					if (activeTab !== t.id) selectTab(t.id);
				}}
				onkeydown={(e) => onTabKeydown(e, i)}
			>
				<span>{t.label}</span>
				{#if t.id === 'components' && app.activeComponents.length > 0}
					<span class="kl-tab-count tabular">{app.activeComponents.length}</span>
				{/if}
				{#if t.id === 'components' && app.coreUpdatesCount > 0}
					<span
						class="inline-block w-2 h-2 rounded-full bg-warn"
						title="Доступны обновления ядер ({app.coreUpdatesCount})"
					></span>
				{/if}
				{#if t.id === 'updates' && app.updateInfo?.updateAvailable}
					<span class="kl-tab-count">1</span>
				{/if}
			</button>
		{/each}
	</div>

	<div class="kl-tabpanels">
		<div
			role="tabpanel"
			id="set-panel-{activeTab}"
			aria-labelledby="set-tab-{activeTab}"
			class="kl-tabpanel-body"
		>
			<NetworkTab active={activeTab === 'network'} />
			{#if activeTab === 'general'}
				<GeneralTab onOpenUpdates={() => selectTab('updates')} />
			{:else if activeTab === 'components'}
				<ComponentsTab />
			{:else if activeTab === 'updates'}
				<UpdatesTab onOpenBackups={() => selectTab('backups')} onOpenNetwork={() => selectTab('network')} />
			{:else if activeTab === 'backups'}
				<BackupsTab />
			{:else if activeTab === 'access'}
				<AccessTab />
			{:else if activeTab === 'system'}
				<SystemTab />
			{/if}
		</div>
	</div>
</div>
