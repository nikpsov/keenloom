<script lang="ts">
	import { untrack } from 'svelte';
	import { api, type RoutingSubscription } from '$lib/api';
	import { app } from '$lib/app.svelte';
	import FormField from '$lib/components/patterns/FormField.svelte';
	import FormSection from '$lib/components/patterns/FormSection.svelte';
	import Modal from '$lib/components/ui/Modal.svelte';
	import { getErrorMessage } from '$lib/utils/errors';
	import { SUB_MODE_HINT } from './helpers';

	let {
		open = $bindable(false),
		subscription = null,
		onSaved
	}: {
		open: boolean;
		subscription: RoutingSubscription | null;
		onSaved: () => Promise<void> | void;
	} = $props();

	const isEdit = $derived(subscription !== null);

	let name = $state('');
	let url = $state('');
	let mode = $state<'manual' | 'urltest' | 'failover'>('manual');
	let filterInclude = $state('');
	let filterExclude = $state('');
	let hwidEnabled = $state(false);
	let hwid = $state('');
	let fallbackDirect = $state(false);
	let saving = $state(false);
	let errMsg = $state('');

	function initForm(s: RoutingSubscription | null) {
		errMsg = '';
		saving = false;
		if (s) {
			name = s.name;
			url = s.url || '';
			mode = s.mode || 'manual';
			filterInclude = s.filterInclude || '';
			filterExclude = s.filterExclude || '';
			hwidEnabled = Boolean(s.hwidEnabled);
			hwid = s.hwid || '';
			fallbackDirect = Boolean(s.fallbackDirect);
		} else {
			name = '';
			url = '';
			mode = 'manual';
			filterInclude = '';
			filterExclude = '';
			hwidEnabled = false;
			hwid = '';
			fallbackDirect = false;
		}
	}

	$effect(() => {
		if (open) {
			untrack(() => initForm(subscription));
		}
	});

	async function handleSubmit(e: SubmitEvent) {
		e.preventDefault();
		if (saving) return;
		errMsg = '';
		if (!url.trim()) {
			errMsg = 'Укажите URL-ссылку подписки.';
			return;
		}
		saving = true;
		try {
			if (subscription) {
				await api.routingUpdateSubscription(subscription.id, {
					name: name.trim() || subscription.name,
					url: url.trim(),
					mode,
					filterInclude: filterInclude.trim(),
					filterExclude: filterExclude.trim(),
					hwidEnabled,
					hwid: hwid.trim(),
					fallbackDirect
				});
				app.notifySuccess('Настройки подписки сохранены');
			} else {
				const res = await api.routingAddSubscription({
					name: name.trim() || 'Подписка VPN',
					url: url.trim(),
					mode,
					filterInclude: filterInclude.trim(),
					filterExclude: filterExclude.trim(),
					hwidEnabled,
					hwid: hwid.trim(),
					fallbackDirect
				});
				app.notifySuccess(`Подписка добавлена (серверов: ${res.subscription.servers.length})`);
			}
			open = false;
			await onSaved();
		} catch (err) {
			errMsg = getErrorMessage(err, 'Не удалось загрузить подписку');
		} finally {
			saving = false;
		}
	}
</script>

<Modal bind:open title={isEdit ? 'Настройки подписки VPN' : 'Добавить подписку VPN'}>
	<form class="kl-dialog-form" onsubmit={handleSubmit}>
		<div class="kl-dialog-body flex flex-col gap-4">
			{#if errMsg}
				<div class="kl-alert kl-alert-err" role="alert">{errMsg}</div>
			{/if}

			<FormSection title="Ссылка и режим работы">
				<FormField for="subName" label="Название">
					<input
						id="subName"
						class="kl-input"
						type="text"
						placeholder="Например: Моя VPN-подписка"
						bind:value={name}
					/>
				</FormField>

				<FormField
					for="subURL"
					label="Ссылка подписки (URL)"
					hint="Поддерживаются форматы v2ray/base64, Clash YAML и sing-box JSON."
				>
					<input
						id="subURL"
						class="kl-input"
						type="url"
						placeholder="https://..."
						bind:value={url}
						required
					/>
				</FormField>

				<FormField for="subMode" label="Выбор сервера" hint={SUB_MODE_HINT}>
					<select id="subMode" class="kl-select" bind:value={mode}>
						<option value="manual">Вручную (мгновенное переключение)</option>
						<option value="urltest">Автовыбор самого быстрого</option>
						<option value="failover">Резервный по порядку</option>
					</select>
				</FormField>
			</FormSection>

			<FormSection title="Фильтры и отказоустойчивость">
				<FormField for="subInc" label="Оставить серверы с текстом в имени">
					<input
						id="subInc"
						class="kl-input"
						type="text"
						placeholder="Например: NL|DE|FI"
						bind:value={filterInclude}
					/>
				</FormField>

				<FormField for="subExc" label="Исключить серверы с текстом в имени">
					<input
						id="subExc"
						class="kl-input"
						type="text"
						placeholder="Например: РФ|expire|info"
						bind:value={filterExclude}
					/>
				</FormField>

				<label class="flex items-center gap-2 text-[13px] text-secondary cursor-pointer">
					<input type="checkbox" switch bind:checked={hwidEnabled} />
					<span>Передавать HWID (для панелей Remnawave)</span>
				</label>

				{#if hwidEnabled}
					<FormField for="subHWID" label="Идентификатор HWID">
						<input id="subHWID" class="kl-input" type="text" placeholder="Ваш HWID" bind:value={hwid} />
					</FormField>
				{/if}

				<label class="flex items-center gap-2 text-[13px] text-secondary cursor-pointer">
					<input type="checkbox" switch bind:checked={fallbackDirect} />
					<span>Если все серверы недоступны — пускать напрямую (иначе доступ блокируется)</span>
				</label>
			</FormSection>
		</div>

		<div class="kl-dialog-footer">
			<button type="button" class="kl-btn" onclick={() => (open = false)}>Отмена</button>
			<button type="submit" class="kl-btn kl-btn-primary" disabled={saving}>
				{saving ? 'Загружаю…' : 'Сохранить'}
			</button>
		</div>
	</form>
</Modal>
