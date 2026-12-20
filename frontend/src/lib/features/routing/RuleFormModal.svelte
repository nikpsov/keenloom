<script lang="ts">
	import { untrack } from 'svelte';
	import {
		api,
		type RoutingConfig,
		type RoutingDevice,
		type RoutingInterfaceTarget,
		type RoutingPolicy,
		type RoutingPreset,
		type RoutingRule,
		type RoutingSegment
	} from '$lib/api';
	import { app } from '$lib/app.svelte';
	import FormField from '$lib/components/patterns/FormField.svelte';
	import FormSection from '$lib/components/patterns/FormSection.svelte';
	import Modal from '$lib/components/ui/Modal.svelte';
	import { getErrorMessage } from '$lib/utils/errors';
	import { SCOPE_HINT } from './helpers';

	let {
		open = $bindable(false),
		rule = null,
		config,
		presets = [],
		devices = [],
		policies = [],
		segments = [],
		interfaces = [],
		onSaved
	}: {
		open: boolean;
		rule: RoutingRule | null;
		config: RoutingConfig;
		presets: RoutingPreset[];
		devices: RoutingDevice[];
		policies: RoutingPolicy[];
		segments: RoutingSegment[];
		interfaces: RoutingInterfaceTarget[];
		onSaved: () => Promise<void> | void;
	} = $props();

	const isEdit = $derived(rule !== null);

	let name = $state('');
	let enabled = $state(true);
	let scopeKind = $state<'all' | 'devices' | 'policies' | 'segments'>('all');
	let deviceMacs = $state<string[]>([]);
	let policyIds = $state<string[]>([]);
	let segmentIds = $state<string[]>([]);
	let matchKind = $state<'all' | 'list'>('list');
	let selectedPresets = $state<string[]>([]);
	let entriesText = $state('');
	let remoteListURL = $state('');
	let target = $state('direct');
	let saving = $state(false);
	let errMsg = $state('');

	function defaultTarget(): string {
		if (config.subscriptions.length > 0) return `sub:${config.subscriptions[0].id}`;
		if (config.connections.length > 0) return `conn:${config.connections[0].id}`;
		if (interfaces.length > 0) return interfaces[0].id;
		return 'direct';
	}

	function initForm(r: RoutingRule | null) {
		errMsg = '';
		saving = false;
		if (r) {
			name = r.name;
			enabled = r.enabled;
			scopeKind = r.scope?.kind ?? 'all';
			deviceMacs = [...(r.scope?.deviceMacs ?? [])];
			policyIds = [...(r.scope?.policyIds ?? [])];
			segmentIds = [...(r.scope?.segments ?? [])];
			matchKind = r.match?.kind ?? 'list';
			selectedPresets = [...(r.match?.presets ?? [])];
			entriesText = (r.match?.entries ?? []).join('\n');
			remoteListURL = r.match?.remoteLists?.[0]?.url ?? '';
			target = r.target || 'direct';
		} else {
			name = '';
			enabled = true;
			scopeKind = 'all';
			deviceMacs = [];
			policyIds = [];
			segmentIds = [];
			matchKind = 'list';
			selectedPresets = [];
			entriesText = '';
			remoteListURL = '';
			target = defaultTarget();
		}
	}

	$effect(() => {
		if (open) {
			untrack(() => initForm(rule));
		}
	});

	function toggleInList(list: string[], val: string): string[] {
		return list.includes(val) ? list.filter((x) => x !== val) : [...list, val];
	}

	async function handleSubmit(e: SubmitEvent) {
		e.preventDefault();
		if (saving) return;
		errMsg = '';

		const entries = entriesText
			.split(/\r?\n/)
			.map((s) => s.trim())
			.filter(Boolean);
		const remoteLists = remoteListURL.trim() ? [{ url: remoteListURL.trim() }] : [];

		if (matchKind === 'list' && selectedPresets.length === 0 && entries.length === 0 && remoteLists.length === 0) {
			errMsg = 'Выберите хотя бы один сервис, добавьте сайты/IP или переключитесь на «Весь трафик».';
			return;
		}
		if (scopeKind === 'devices' && deviceMacs.length === 0) {
			errMsg = 'Выберите хотя бы одно устройство.';
			return;
		}
		if (scopeKind === 'policies' && policyIds.length === 0) {
			errMsg = 'Выберите хотя бы одну политику Keenetic.';
			return;
		}

		const autoName =
			name.trim() ||
			(matchKind === 'all'
				? 'Весь трафик'
				: selectedPresets.length > 0
					? selectedPresets
							.slice(0, 2)
							.map((id) => presets.find((p) => p.id === id)?.name || id)
							.join(', ')
					: 'Своё правило');

		const payload: Omit<RoutingRule, 'id'> = {
			name: autoName,
			enabled,
			scope: {
				kind: scopeKind,
				deviceMacs: scopeKind === 'devices' ? deviceMacs : undefined,
				policyIds: scopeKind === 'policies' ? policyIds : undefined,
				segments: scopeKind === 'segments' ? segmentIds : undefined
			},
			match: {
				kind: matchKind,
				presets: matchKind === 'list' ? selectedPresets : undefined,
				entries: matchKind === 'list' ? entries : undefined,
				remoteLists: matchKind === 'list' ? remoteLists : undefined
			},
			target
		};

		saving = true;
		try {
			if (rule) {
				await api.routingUpdateRule(rule.id, payload);
				app.notifySuccess('Правило обновлено и применено');
			} else {
				await api.routingAddRule(payload);
				app.notifySuccess('Правило добавлено и применено');
			}
			open = false;
			await onSaved();
		} catch (err) {
			errMsg = getErrorMessage(err, 'Не удалось сохранить правило');
		} finally {
			saving = false;
		}
	}
</script>

<Modal bind:open title={isEdit ? 'Изменить правило' : 'Новое правило маршрутизации'}>
	<form class="kl-dialog-form" onsubmit={handleSubmit}>
		<div class="kl-dialog-body flex flex-col gap-4">
			{#if errMsg}
				<div class="kl-alert kl-alert-err" role="alert">{errMsg}</div>
			{/if}

			<FormSection title="Основное">
				{#snippet action()}
					<label class="flex items-center gap-2 text-[13px] text-secondary cursor-pointer">
						<input type="checkbox" switch bind:checked={enabled} />
						<span>Включено</span>
					</label>
				{/snippet}
				<FormField for="ruleFormName" label="Название правила" hint="Необязательно — если оставить пустым, подставится автоматически по выбранным сервисам.">
					<input
						id="ruleFormName"
						class="kl-input"
						type="text"
						placeholder="Например: YouTube и AI для дома"
						bind:value={name}
					/>
				</FormField>
			</FormSection>

			<FormSection title="1. Для кого действует правило">
				<FormField for="ruleScopeKind" label="Охват устройств" hint={SCOPE_HINT}>
					<select id="ruleScopeKind" class="kl-select" bind:value={scopeKind}>
						<option value="all">Все устройства в сети</option>
						<option value="devices">Конкретные устройства</option>
						<option value="policies">Политики Keenetic</option>
						<option value="segments">Сегменты сети</option>
					</select>
				</FormField>

				{#if scopeKind === 'devices'}
					<div class="flex flex-col gap-1.5 max-h-44 overflow-y-auto pr-1">
						{#if devices.length === 0}
							<p class="text-[13px] text-muted">Список устройств из Keenetic пуст.</p>
						{:else}
							{#each devices as dev (dev.mac)}
								<label class="flex items-center justify-between gap-2 text-[13px] py-1 cursor-pointer">
									<span class="flex items-center gap-2 min-w-0">
										<input
											type="checkbox"
											checked={deviceMacs.includes(dev.mac)}
											onchange={() => (deviceMacs = toggleInList(deviceMacs, dev.mac))}
										/>
										<span class="truncate">{dev.name}</span>
									</span>
									<span class="text-[12px] text-muted tabular shrink-0">
										{dev.ip || dev.mac}
									</span>
								</label>
							{/each}
						{/if}
					</div>
				{:else if scopeKind === 'policies'}
					<div class="flex flex-col gap-1.5">
						{#if policies.length === 0}
							<p class="text-[13px] text-muted">В Keenetic пока не настроены дополнительные политики подключений.</p>
						{:else}
							{#each policies as pol (pol.id)}
								<label class="flex items-center justify-between gap-2 text-[13px] py-1 cursor-pointer">
									<span class="flex items-center gap-2">
										<input
											type="checkbox"
											checked={policyIds.includes(pol.id)}
											onchange={() => (policyIds = toggleInList(policyIds, pol.id))}
										/>
										<span>{pol.description || pol.id}</span>
									</span>
									<span class="text-[12px] text-muted">{pol.id}</span>
								</label>
							{/each}
						{/if}
					</div>
				{:else if scopeKind === 'segments'}
					<div class="flex flex-col gap-1.5">
						{#each segments as seg (seg.id)}
							<label class="flex items-center justify-between gap-2 text-[13px] py-1 cursor-pointer">
								<span class="flex items-center gap-2">
									<input
										type="checkbox"
										checked={segmentIds.includes(seg.id)}
										onchange={() => (segmentIds = toggleInList(segmentIds, seg.id))}
									/>
									<span>{seg.description}</span>
								</span>
								<span class="text-[12px] text-muted tabular">{seg.cidr || seg.id}</span>
							</label>
						{/each}
					</div>
				{/if}
			</FormSection>

			<FormSection title="2. Что направлять">
				<FormField
					for="ruleMatchKind"
					label="Тип трафика"
					hint="Выбранные сервисы и адреса — прямой трафик идёт в обход VPN на полной скорости роутера. Весь трафик — все сайты и подключения выбранных устройств пойдут по этому правилу."
				>
					<select id="ruleMatchKind" class="kl-select" bind:value={matchKind}>
						<option value="list">Выбранные сервисы, сайты и IP</option>
						<option value="all">Весь трафик</option>
					</select>
				</FormField>

				{#if matchKind === 'list'}
					<div class="flex flex-col gap-2">
						<span class="text-[13px] font-medium text-secondary">Готовые сервисы</span>
						<div class="flex flex-wrap gap-2">
							{#each presets as p (p.id)}
								{@const active = selectedPresets.includes(p.id)}
								<button
									type="button"
									class={active ? 'kl-btn kl-btn-primary kl-btn-sm' : 'kl-btn kl-btn-sm'}
									title={p.description}
									aria-pressed={active}
									onclick={() => (selectedPresets = toggleInList(selectedPresets, p.id))}
								>
									{p.name}
								</button>
							{/each}
						</div>
					</div>

					<FormField
						for="ruleEntries"
						label="Свои сайты и IP-адреса"
						hint="По одному на строку. Можно смешивать домены (youtube.com, *.example.com) и IP/подсети (1.1.1.1, 149.154.160.0/20) — роутер сам разделит их правильно."
					>
						<textarea
							id="ruleEntries"
							class="kl-input font-mono text-[13px]"
							rows="4"
							placeholder="example.com&#10;*.openai.com&#10;149.154.160.0/20"
							bind:value={entriesText}
						></textarea>
					</FormField>

					<FormField
						for="ruleRemoteURL"
						label="Внешний список по ссылке (.srs)"
						hint="Необязательно: прямая ссылка на бинарный список правил .srs."
					>
						<input
							id="ruleRemoteURL"
							class="kl-input"
							type="url"
							placeholder="https://.../list.srs"
							bind:value={remoteListURL}
						/>
					</FormField>
				{/if}
			</FormSection>

			<FormSection title="3. Куда направлять">
				<FormField
					for="ruleTarget"
					label="Выход для трафика"
					hint="Выберите VPN-подписку, подключение, выход Keenloom или «Напрямую», чтобы исключить выбранные сайты/устройства из правил ниже."
				>
					<select id="ruleTarget" class="kl-select" bind:value={target}>
						{#if config.subscriptions.length > 0}
							<optgroup label="Подписки VPN">
								{#each config.subscriptions as sub (sub.id)}
									<option value={`sub:${sub.id}`}>{sub.name} ({sub.servers.length} серв.)</option>
								{/each}
							</optgroup>
						{/if}
						{#if config.connections.length > 0}
							<optgroup label="Подключения VPN">
								{#each config.connections as conn (conn.id)}
									<option value={`conn:${conn.id}`}>{conn.name}</option>
								{/each}
							</optgroup>
						{/if}
						{#if interfaces.length > 0}
							<optgroup label="Выходы Keenloom и интерфейсы роутера">
								{#each interfaces as it (it.id)}
									<option value={it.id}>{it.name}{it.available ? '' : ' (неактивен)'}</option>
								{/each}
							</optgroup>
						{/if}
						<optgroup label="Особые действия">
							<option value="direct">Напрямую (исключить из VPN)</option>
							<option value="block">Заблокировать доступ</option>
						</optgroup>
					</select>
				</FormField>
			</FormSection>
		</div>

		<div class="kl-dialog-footer">
			<button type="button" class="kl-btn" onclick={() => (open = false)}>Отмена</button>
			<button type="submit" class="kl-btn kl-btn-primary" disabled={saving}>
				{saving ? 'Применяю…' : 'Сохранить'}
			</button>
		</div>
	</form>
</Modal>
