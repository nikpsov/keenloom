<script lang="ts">
	import { untrack } from 'svelte';
	import {
		api,
		type RoutingConfig,
		type RoutingDevice,
		type RoutingGeoTagInfo,
		type RoutingGeoTagRef,
		type RoutingInterfaceTarget,
		type RoutingPolicy,
		type RoutingPreset,
		type RoutingRule,
		type RoutingSegment
	} from '$lib/api';
	import { app } from '$lib/app.svelte';
	import FormField from '$lib/components/patterns/FormField.svelte';
	import Modal from '$lib/components/ui/Modal.svelte';
	import { getErrorMessage } from '$lib/utils/errors';
	import { SCOPE_HINT, targetLabel } from './helpers';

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
	let geoTags = $state<RoutingGeoTagRef[]>([]);
	let geoKindInput = $state<'geosite' | 'geoip'>('geosite');
	let geoTagInput = $state('');
	let geoIndex = $state<{ geosite: RoutingGeoTagInfo[]; geoip: RoutingGeoTagInfo[] }>({
		geosite: [],
		geoip: []
	});
	let remoteListURL = $state('');
	let target = $state('');
	let saving = $state(false);
	let errMsg = $state('');

	let expanded = $state(false);
	const chosen = $derived(selectedPresets.map((id) => presets.find((p) => p.id === id)?.name ?? id));
	const subject = $derived(matchKind === 'all' ? 'Весь трафик' : chosen.length ? chosen.join(', ') : 'Выбранные адреса');
	const destination = $derived(targetLabel(target, config, interfaces));
	const suggested = $derived(subject + ' → ' + destination);
	function initForm(r: RoutingRule | null) {
		errMsg = '';
		saving = false;
		expanded = false;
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
			geoTags = [...(r.match?.geoTags ?? [])];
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
			geoTags = [];
			remoteListURL = '';
			target = '';
		}
		geoTagInput = '';
	}

	$effect(() => {
		if (open) {
			untrack(() => {
				initForm(rule);
				void api
					.routingGeoTags()
					.then((res) => {
						geoIndex = {
							geosite: res.geosite ?? [],
							geoip: res.geoip ?? []
						};
					})
					.catch(() => {});
			});
		}
	});

	function addGeoTag() {
		const clean = geoTagInput.trim().toLowerCase();
		if (!clean) return;
		if (geoTags.some((g) => g.kind === geoKindInput && g.tag === clean)) {
			geoTagInput = '';
			return;
		}
		geoTags = [...geoTags, { kind: geoKindInput, tag: clean }];
		geoTagInput = '';
	}

	function removeGeoTag(kind: 'geosite' | 'geoip', tag: string) {
		geoTags = geoTags.filter((g) => !(g.kind === kind && g.tag === tag));
	}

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
		remoteLists.push(...(rule?.match.remoteLists?.slice(1) ?? []));

		if (
			matchKind === 'list' &&
			selectedPresets.length === 0 &&
			entries.length === 0 &&
			geoTags.length === 0 &&
			remoteLists.length === 0
		) {
			errMsg = 'Выберите хотя бы один сервис, тег Geo, сайты/IP или переключитесь на «Весь трафик».';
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

		if (!target) {
			errMsg = 'Выберите, куда направлять трафик.';
			return;
		}
		if (scopeKind === 'segments' && !segmentIds.length) {
			errMsg = 'Выберите хотя бы одну сеть.';
			return;
		}
		const autoName = name.trim() || suggested;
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
				geoTags: matchKind === 'list' && geoTags.length > 0 ? geoTags : undefined,
				remoteLists: matchKind === 'list' ? remoteLists : undefined
			},
			target
		};

		saving = true;
		try {
			if (rule) {
				await api.routingUpdateRule(rule.id, payload);
				app.notifySuccess('Правило обновлено');
			} else {
				await api.routingAddRule(payload);
				app.notifySuccess('Правило добавлено');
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

<Modal bind:open title={isEdit ? 'Изменить правило' : 'Новое правило'}>
	<form class="kl-dialog-form" onsubmit={handleSubmit}>
		<div class="kl-dialog-body flex flex-col gap-4">
			{#if errMsg}
				<div class="kl-alert kl-alert-err" role="alert">{errMsg}</div>
			{/if}

				<FormField
					for="ruleTarget"
					label="Куда направлять"
					hint="Выберите VPN или туннель. «Напрямую» оставит обычное подключение, а «Заблокировать доступ» запретит соединение."
				>
					<select id="ruleTarget" class="kl-select" bind:value={target}>
					<option value="" disabled>Выберите подключение или действие</option>
						{#if config.groups.length > 0}
							<optgroup label="Группы и цепочки (Multi-hop)">
								{#each config.groups as grp (grp.id)}
									<option value={`group:${grp.id}`}>{grp.name}</option>
								{/each}
							</optgroup>
						{/if}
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
				<FormField for="ruleScopeKind" label="Для кого" hint={SCOPE_HINT}>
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
				<FormField
					for="ruleMatchKind"
					label="Что направлять"
					hint="Выберите сервисы или добавьте свои адреса. Остальные подключения проверяются по следующим правилам. Весь трафик — все сайты и подключения выбранных устройств пойдут по этому правилу."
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
							{#each presets.filter((p, i) => expanded || i < 4 || selectedPresets.includes(p.id)) as p (p.id)}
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

						{#if presets.length > 4}
							<button type="button" class="kl-btn kl-btn-sm" aria-expanded={expanded} onclick={() => (expanded = !expanded)}>{expanded ? 'Свернуть' : 'Ещё'}</button>
						{/if}
						</div>
					</div>

					<details open={!!rule?.match.entries?.length}>
						<summary class="cursor-pointer text-sm font-medium">Свои сайты и IP-адреса</summary>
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

					</details>
					<details open={!!rule?.match.geoTags?.length || !!rule?.match.remoteLists?.length}>
						<summary class="cursor-pointer text-sm font-medium">Категории и внешние списки</summary>
						<div class="flex flex-col gap-3 mt-3">
					<FormField
						for="ruleGeoTag"
						label="Категории сайтов и IP-адресов"
						hint="Например, geosite:youtube или geoip:ru. Сами базы можно обновить или загрузить на вкладке «Настройки» — на роутере сохраняются только выбранные теги."
					>
						<div class="flex items-center gap-2 flex-wrap">
							<select class="kl-select" aria-label="Тип базы Geo" bind:value={geoKindInput}>
								<option value="geosite">geosite (домены)</option>
								<option value="geoip">geoip (IP-подсети)</option>
							</select>
							<input
								id="ruleGeoTag"
								class="kl-input flex-1"
								type="text"
								list="kl-geotag-list"
								placeholder={geoKindInput === 'geosite' ? 'youtube, category-ru, openai…' : 'ru, telegram, cloudflare…'}
								bind:value={geoTagInput}
								onkeydown={(e) => {
									if (e.key === 'Enter') {
										e.preventDefault();
										addGeoTag();
									}
								}}
							/>
							<datalist id="kl-geotag-list">
								{#each (geoKindInput === 'geosite' ? geoIndex.geosite : geoIndex.geoip).slice(0, 200) as item (item.tag)}
									<option value={item.tag}>{item.tag} ({item.count})</option>
								{/each}
							</datalist>
							<button type="button" class="kl-btn kl-btn-sm" onclick={addGeoTag}>Добавить</button>
						</div>
						{#if geoTags.length > 0}
							<div class="flex flex-wrap gap-1.5 mt-2">
								{#each geoTags as gt (`${gt.kind}:${gt.tag}`)}
									<button
										type="button"
										class="kl-btn kl-btn-sm"
										title="Убрать тег"
										onclick={() => removeGeoTag(gt.kind, gt.tag)}
									>
										{gt.kind}:{gt.tag} ×
									</button>
								{/each}
							</div>
						{/if}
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

						</div>
					</details>
				{/if}
				{#if isEdit}
					<label class="flex items-center gap-2 text-[13px] text-secondary cursor-pointer">
						<input type="checkbox" switch bind:checked={enabled} />
						<span>Включено</span>
					</label>

				{/if}
				<FormField for="ruleFormName" label="Название правила" hint="Необязательно — если оставить пустым, подставится автоматически по выбранным сервисам.">
					<input
						id="ruleFormName"
						class="kl-input"
						type="text"
						placeholder={target ? suggested : "Заполнится автоматически"}
						bind:value={name}
					/>
				</FormField>

				{#if target}
					<p class="text-sm text-muted m-0 break-words" aria-live="polite">
						{subject} · {scopeKind === 'all' ? 'Все устройства' : scopeKind === 'devices' ? 'Устройств выбрано ' + deviceMacs.length : scopeKind === 'segments' ? 'Сетей выбрано ' + segmentIds.length : 'Политик выбрано ' + policyIds.length} → {destination}
					</p>
				{/if}
		</div>

		<div class="kl-dialog-footer">
			<button type="button" class="kl-btn" onclick={() => (open = false)}>Отмена</button>
			<button type="submit" class="kl-btn kl-btn-primary" disabled={saving}>
				{saving ? 'Применяю…' : isEdit ? 'Сохранить' : 'Создать правило'}
			</button>
		</div>
	</form>
</Modal>
