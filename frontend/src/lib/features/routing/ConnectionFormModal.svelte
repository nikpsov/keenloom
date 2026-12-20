<script lang="ts">
	import { untrack } from 'svelte';
	import {
		api,
		type RoutingConnection,
		type RoutingConnectionPreview,
		type RoutingInterfaceTarget
	} from '$lib/api';
	import { app } from '$lib/app.svelte';
	import FormField from '$lib/components/patterns/FormField.svelte';
	import FormSection from '$lib/components/patterns/FormSection.svelte';
	import Modal from '$lib/components/ui/Modal.svelte';
	import { debounce } from '$lib/utils/async';
	import { getErrorMessage } from '$lib/utils/errors';

	let {
		open = $bindable(false),
		connection = null,
		interfaces = [],
		onSaved
	}: {
		open: boolean;
		connection: RoutingConnection | null;
		interfaces: RoutingInterfaceTarget[];
		onSaved: () => Promise<void> | void;
	} = $props();

	const isEdit = $derived(connection !== null);

	let name = $state('');
	let source = $state('');
	let detour = $state('');
	let previews = $state<RoutingConnectionPreview[]>([]);
	let parseErr = $state('');
	let saving = $state(false);
	let errMsg = $state('');

	function initForm(c: RoutingConnection | null) {
		errMsg = '';
		parseErr = '';
		previews = [];
		saving = false;
		if (c) {
			name = c.name;
			source = c.rawSource || '';
			detour = c.detour || '';
		} else {
			name = '';
			source = '';
			detour = '';
		}
	}

	$effect(() => {
		if (open) {
			untrack(() => initForm(connection));
		}
	});

	const runPreview = debounce(async (raw: string) => {
		if (!raw.trim()) {
			previews = [];
			parseErr = '';
			return;
		}
		try {
			const res = await api.routingParseConnection(raw);
			previews = res.items;
			parseErr = '';
			if (!name.trim() && res.items.length === 1) {
				name = res.items[0].name;
			}
		} catch (err) {
			previews = [];
			parseErr = getErrorMessage(err, 'Не удалось распознать конфиг');
		}
	}, 350);

	function onSourceInput() {
		runPreview(source);
	}

	async function handleSubmit(e: SubmitEvent) {
		e.preventDefault();
		if (saving) return;
		errMsg = '';
		if (!isEdit && !source.trim()) {
			errMsg = 'Вставьте ссылку VPN, конфиг WireGuard/AmneziaWG или JSON.';
			return;
		}
		saving = true;
		try {
			if (connection) {
				await api.routingUpdateConnection(connection.id, {
					name: name.trim(),
					source: source.trim() || undefined,
					detour
				});
				app.notifySuccess('Подключение обновлено');
			} else {
				const res = await api.routingAddConnection({
					name: name.trim() || undefined,
					source: source.trim(),
					detour
				});
				app.notifySuccess(
					res.created.length > 1
						? `Добавлено подключений: ${res.created.length}`
						: 'Подключение добавлено'
				);
			}
			open = false;
			await onSaved();
		} catch (err) {
			errMsg = getErrorMessage(err, 'Не удалось сохранить подключение');
		} finally {
			saving = false;
		}
	}
</script>

<Modal bind:open title={isEdit ? 'Изменить подключение VPN' : 'Добавить подключение VPN'}>
	<form class="kl-dialog-form" onsubmit={handleSubmit}>
		<div class="kl-dialog-body flex flex-col gap-4">
			{#if errMsg}
				<div class="kl-alert kl-alert-err" role="alert">{errMsg}</div>
			{/if}

			<FormSection title="Параметры подключения">
				<FormField
					for="connSource"
					label="Ссылка или конфиг"
					hint="Поддерживаются ссылки vless://, hy2://, trojan://, ss://, vmess://, tuic://, anytls://, tt://, socks5://, Amnezia vpn://, конфиг .conf (WireGuard / AmneziaWG 2.0) или JSON sing-box."
				>
					<textarea
						id="connSource"
						class="kl-input font-mono text-[13px]"
						rows="5"
						placeholder="vless://... или [Interface]..."
						bind:value={source}
						oninput={onSourceInput}
					></textarea>
				</FormField>

				{#if parseErr}
					<p class="text-[12px] text-err">{parseErr}</p>
				{:else if previews.length > 0}
					<div class="text-[12px] text-muted">
						Распознано: {previews.map((p) => `${p.protocol.toUpperCase()} (${p.server}:${p.serverPort})`).join(', ')}
					</div>
				{/if}

				<FormField for="connName" label="Название">
					<input
						id="connName"
						class="kl-input"
						type="text"
						placeholder="Например: Германия VLESS"
						bind:value={name}
					/>
				</FormField>

				{#if interfaces.length > 0}
					<FormField
						for="connDetour"
						label="Пускать поверх туннеля (цепочка)"
						hint="Необязательно: позволяет направить это VPN-подключение поверх туннеля VK TURN или другого интерфейса роутера."
					>
						<select id="connDetour" class="kl-select" bind:value={detour}>
							<option value="">Напрямую через интернет провайдера</option>
							{#each interfaces as it (it.id)}
								<option value={it.id}>{it.name}</option>
							{/each}
						</select>
					</FormField>
				{/if}
			</FormSection>
		</div>

		<div class="kl-dialog-footer">
			<button type="button" class="kl-btn" onclick={() => (open = false)}>Отмена</button>
			<button type="submit" class="kl-btn kl-btn-primary" disabled={saving}>
				{saving ? 'Сохраняю…' : 'Сохранить'}
			</button>
		</div>
	</form>
</Modal>
