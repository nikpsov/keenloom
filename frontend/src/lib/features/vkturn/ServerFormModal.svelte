<script lang="ts">
	import { externalAddressHint } from '../connectionHints';
	import { choices, choiceHint } from './choices';
	import FormField from '$lib/components/patterns/FormField.svelte';
	import FormSection from '$lib/components/patterns/FormSection.svelte';
	import RoleInstall from './RoleInstall.svelte';
	import { untrack } from 'svelte';
	import {
		api,
		type AccountMeta,
		type ExternalHostInfo,
		type InstanceView,
		type PolicyInfo,
		type RouterDNSInfo
	} from '$lib/api';
	import { app } from '$lib/app.svelte';
	import InfoTip from '$lib/components/InfoTip.svelte';
	import Modal from '$lib/components/ui/Modal.svelte';
	import { getErrorMessage } from '$lib/utils/errors';
	import {
		normalizeDNSMode,
		normalizeQwdttMode,
		qwdttModeLabel,
		type QwdttServerMode,
		type ServerDNSMode
	} from './helpers';

	/**
	 * Единая 2-табовая модалка создания и редактирования сервера VK TURN (qWDTT / MRTT).
	 * Устраняет дублирование состояния и разметки между Create и Edit.
	 *
	 * Каноническая схема портов qWDTT при создании:
	 * - DTLS = `udpPort` (основной)
	 * - WG (loopback) = `udpPort + 1`
	 * - Direct (`-notls`) = `udpPort + 2` (значение `0` в UI кодируется в `-1` для отключения Direct)
	 * - RAW = `udpPort + 3`
	 */
	let {
		open = $bindable(false),
		server = null,
		accounts = [],
		policies = [],
		onSaved
	}: {
		open: boolean;
		/** `null` = режим создания, объект `InstanceView` = режим редактирования. */
		server: InstanceView | null;
		accounts: AccountMeta[];
		policies: PolicyInfo[];
		onSaved: () => Promise<void> | void;
	} = $props();

	const isEdit = $derived(server !== null);

	let tab = $state<'main' | 'net'>('main');
	let name = $state('server-qwdtt');
	let engine = $state('qwdtt');
	let mode = $state<QwdttServerMode>('dual');
	let host = $state('');
	let udpPort = $state(56000);
	let wgPort = $state(56001);
	let directPort = $state(56002);
	let rawPort = $state(56003);
	let wgPortCustomized = $state(false);
	let directPortCustomized = $state(false);
	let rawPortCustomized = $state(false);
	let bindPort = $state(56000);
	let subnet = $state('10.77.66.1/24');
	let dnsMode = $state<ServerDNSMode>('auto');
	let dns = $state('');
	let dnsIntercept = $state(true);
	let accessMode = $state<'full' | 'internet'>('full');
	let routingPolicy = $state('');
	let defaultVkHash = $state('');
	let accIds = $state<string[]>([]);

	let saving = $state(false);
	let detectingHost = $state(false);
	let hostInfo = $state<ExternalHostInfo | null>(null);
	let dnsInfo = $state<RouterDNSInfo | null>(null);
	let suggestSeq = 0;

	const dnsQuickChips = $derived.by(() => {
		const out: { label: string; value: string }[] = [];
		const seen = new Set<string>();
		const push = (label: string, value: string) => {
			if (!value || seen.has(value)) return;
			seen.add(value);
			out.push({ label, value });
		};
		if (dnsInfo?.bridgeIp) {
			push(
				dnsInfo.opkgDnsOverride ? `Роутер / Entware (${dnsInfo.bridgeIp})` : `Роутер (${dnsInfo.bridgeIp})`,
				dnsInfo.bridgeIp
			);
		}
		for (const l of dnsInfo?.localListeners ?? []) {
			if (l.endsWith(':53') && dnsInfo?.bridgeIp && l === `${dnsInfo.bridgeIp}:53`) continue;
			push(`Локальный (${l})`, l);
		}
		for (const ns of dnsInfo?.nameServers ?? []) {
			push(`DNS роутера (${ns})`, ns);
		}
		push('Cloudflare (1.1.1.1)', '1.1.1.1');
		push('Google (8.8.8.8)', '8.8.8.8');
		return out;
	});

	async function ensureDnsInfo() {
		if (dnsInfo) return;
		try {
			dnsInfo = await api.dnsInfo();
		} catch {
			// non-fatal
		}
	}

	async function applySuggestion(targetEngine: string, preserveHost: boolean) {
		const seq = ++suggestSeq;
		try {
			const s = await api.suggestServer(targetEngine);
			if (seq !== suggestSeq || !open || isEdit) return;
			name = s.name;
			udpPort = s.udpPort;
			wgPort = s.wgPort || s.udpPort + 1;
			directPort = s.directPort || s.udpPort + 2;
			rawPort = s.rawPort || s.udpPort + 3;
			wgPortCustomized = false;
			directPortCustomized = false;
			rawPortCustomized = false;
			if (targetEngine === 'mrtt' && s.bindPort) {
				bindPort = s.bindPort;
			}
			subnet = s.subnet;
			if (!preserveHost && s.externalHost && !host.trim()) {
				host = s.externalHost;
			}
		} catch {
			// keep current defaults
		}
	}

	async function detectExternalHost(silentIfEmpty = false) {
		detectingHost = true;
		try {
			const info = await api.detectExternalHost();
			hostInfo = info;
			if (info.recommended) {
				if (!silentIfEmpty || !host.trim()) {
					host = info.recommended;
				}
				if (!silentIfEmpty) {
					app.notify(`Определён хост: ${info.recommended}`);
				}
			} else if (!silentIfEmpty) {
				app.notify('Не удалось определить внешний IP — укажите хост вручную');
			}
		} catch (e) {
			if (!silentIfEmpty) {
				app.notifyError(getErrorMessage(e, 'Ошибка определения внешнего IP'));
			}
		} finally {
			detectingHost = false;
		}
	}

	function toggleAcc(id: string) {
		accIds = accIds.includes(id) ? accIds.filter((x) => x !== id) : [...accIds, id];
	}

	function initForm(target: InstanceView | null) {
		tab = 'main';
		hostInfo = null;
		saving = false;

		if (target) {
			engine = target.engine;
			mode = normalizeQwdttMode(target.config?.mode);
			name = target.name;
			host = String(target.config?.externalHost ?? '');
			udpPort = Number(target.config?.udpPort ?? 56000);
			wgPort = Number(target.config?.wgPort || udpPort + 1);
			directPort =
				typeof target.config?.directPort === 'number' && target.config.directPort < 0
					? 0
					: Number(target.config?.directPort || udpPort + 2);
			rawPort = Number(target.config?.rawPort || udpPort + 3);
			wgPortCustomized = true;
			directPortCustomized = true;
			rawPortCustomized = true;
			bindPort = Number(target.config?.bindPort ?? udpPort);
			subnet = String(target.config?.subnet ?? '10.77.66.1/24');
			dnsMode = normalizeDNSMode(target.config);
			dns = dnsMode === 'auto' ? '' : String(target.config?.dns ?? '');
			dnsIntercept =
				dnsMode === 'passthrough'
					? false
					: typeof target.config?.dnsIntercept === 'boolean'
						? target.config.dnsIntercept
						: true;
			accessMode = target.config?.accessMode === 'internet' ? 'internet' : 'full';
			routingPolicy = String(target.config?.routingPolicy ?? '');
			defaultVkHash = String(target.config?.defaultVkHash ?? '');
			accIds = [...(target.accountIds ?? [])];
		} else {
			engine = 'qwdtt';
			mode = 'dual';
			name = 'server-qwdtt';
			host = '';
			udpPort = 56000;
			wgPort = 56001;
			directPort = 56002;
			rawPort = 56003;
			wgPortCustomized = false;
			directPortCustomized = false;
			rawPortCustomized = false;
			bindPort = 56000;
			subnet = '10.77.66.1/24';
			dnsMode = 'auto';
			dns = '';
			dnsIntercept = true;
			accessMode = 'full';
			routingPolicy = '';
			defaultVkHash = '';
			accIds = [];
		}
	}

	let wasOpen = false;
	$effect(() => {
		const isOpen = open;
		if (isOpen && !wasOpen) {
			untrack(() => {
				initForm(server);
				void ensureDnsInfo();
				if (!server) {
					void applySuggestion('qwdtt', false).then(() => {
						if (open && !host.trim()) {
							void detectExternalHost(true);
						}
					});
				}
			});
		}
		wasOpen = isOpen;
	});

	async function handleSubmit(e: SubmitEvent) {
		e.preventDefault();
		if (saving) return;
		saving = true;
		try {
			const cfg: Record<string, unknown> = {
				externalHost: host.trim(),
				udpPort: Number(udpPort),
				subnet: subnet.trim(),
				dnsMode,
				dns: dnsMode === 'auto' ? '' : dns.trim(),
				dnsIntercept: dnsMode === 'passthrough' ? false : dnsIntercept,
				accessMode,
				routingPolicy
			};
			if (engine === 'mrtt') {
				cfg.bindPort = Number(bindPort);
			} else {
				cfg.mode = mode;
				if (mode === 'wg' || mode === 'dual') {
					cfg.wgPort = Number(wgPort);
					cfg.directPort = Number(directPort) > 0 ? Number(directPort) : -1;
				}
				if (mode === 'raw' || mode === 'dual') {
					cfg.rawPort = Number(rawPort);
				}
				cfg.defaultVkHash = defaultVkHash.trim();
			}

			if (server) {
				await api.updateInstance(server.id, {
					name: name.trim(),
					accountIds: engine === 'mrtt' ? accIds : [],
					config: cfg
				});
				app.notifySuccess('Настройки сервера обновлены');
			} else {
				await api.createInstance({
					name: name.trim(),
					role: 'server',
					engine,
					enabled: false,
					ifaceMode: 'rawtun',
					authMode: 'server_binding',
					accountIds: engine === 'mrtt' ? accIds : [],
					provider: 'vk',
					config: cfg
				});
				app.notifySuccess('Сервер создан');
			}
			open = false;
			await onSaved();
		} catch (err) {
			app.notifyError(getErrorMessage(err, isEdit ? 'Ошибка сохранения сервера' : 'Ошибка создания сервера'));
		} finally {
			saving = false;
		}
	}
</script>

{#snippet accessField()}
	<FormField for="srvAccessMode" label="Доступ для клиентов" hint={"Куда попадут подключённые клиенты:\n• Полный доступ — интернет + ваша домашняя сеть\n• Только интернет — без доступа к домашним устройствам и настройкам роутера"}>
		<select id="srvAccessMode" class="kl-select" bind:value={accessMode}>
			<option value="full">Полный доступ</option>
			<option value="internet">Только интернет</option>
		</select>
	</FormField>
{/snippet}

{#snippet policyField()}
	<FormField for="srvRoutingPolicy" label="Интернет через политику" hint="Направляет трафик подключённых клиентов через выбранную политику роутера (например, через sing-box или другой туннель).">
		<select id="srvRoutingPolicy" class="kl-select" bind:value={routingPolicy}>
			<option value="">По умолчанию</option>
			{#each policies as p (p.id)}
				<option value={p.id}>{p.description ? `${p.description} (${p.id})` : p.id}</option>
			{/each}
		</select>
	</FormField>
{/snippet}

{#snippet subnetField()}
	<FormField for="srvSubnet" label="Подсеть (CIDR)" hint="Внутренняя подсеть туннеля для клиентов сервера.">
		<input id="srvSubnet" class="kl-input mono" type="text" bind:value={subnet} required />
	</FormField>
{/snippet}

<Modal
	bind:open
	title={isEdit ? 'Редактировать сервер' : 'Создать сервер'}
	top={true}
>
	{#snippet headerExtra()}
		{#if isEdit}
			<span class="kl-badge {engine === 'qwdtt' ? 'kl-badge-teal' : 'kl-badge-blue'} uppercase">{engine}</span>
		{/if}
	{/snippet}

	{#snippet subheader()}
		<div class="kl-tablist px-5 !mb-0" role="tablist" aria-label="Разделы настройки сервера">
			<button
				type="button"
				role="tab"
				class="kl-tab"
				aria-selected={tab === 'main'}
				aria-controls="srv-panel-main"
				onclick={() => (tab = 'main')}
			>
				Основные
			</button>
			<button
				type="button"
				role="tab"
				class="kl-tab"
				aria-selected={tab === 'net'}
				aria-controls="srv-panel-net"
				onclick={() => (tab = 'net')}
			>
				Сеть и порты
			</button>
		</div>
	{/snippet}

	<form onsubmit={handleSubmit} class="kl-dialog-form">
		<div class="kl-dialog-body">
			{#if tab === 'main'}
				<div id="srv-panel-main" role="tabpanel" class="flex flex-col gap-3.5">
					<RoleInstall {engine} role="server" />
					<FormSection title="Общее и доступ">

						{#if !isEdit}
							<div class="grid grid-cols-1 sm:grid-cols-2 gap-3">
								<FormField for="srvName" label="Имя сервера">
									<input id="srvName" class="kl-input" type="text" bind:value={name} required />
								</FormField>
								<FormField for="srvEng" label="Протокол" hint={"Выберите протокол сервера:\n• qWDTT / WDTT — быстрый, без привязки аккаунта на сервере\n• MRTT — с привязкой аккаунта VK на стороне сервера"}>
									<select
										id="srvEng"
										class="kl-select"
										bind:value={engine}
										onchange={() => void applySuggestion(engine, true)}
									>
										<option value="qwdtt">qWDTT / WDTT</option>
										<option value="mrtt">MRTT</option>
									</select>
								</FormField>
							</div>
							<div class="grid grid-cols-1 sm:grid-cols-2 gap-3">
								{@render accessField()}
								{@render policyField()}
							</div>
						{:else}
							<div class="grid grid-cols-1 sm:grid-cols-2 gap-3">
								<FormField for="srvName" label="Имя сервера">
									<input id="srvName" class="kl-input" type="text" bind:value={name} required />
								</FormField>
								{@render accessField()}
							</div>
							{@render policyField()}
						{/if}
					</FormSection>

					<FormSection title="Адрес и {engine === 'mrtt' ? 'аккаунты' : 'VK-звонок'}">
						<FormField for="srvHost" label="Внешний адрес роутера" hint={externalAddressHint}>
							<div class="flex gap-2">
								<input
									id="srvHost"
									class="kl-input mono flex-1 min-w-0"
									type="text"
									placeholder="109.106.138.237 или home.keenetic.pro"
									bind:value={host}
									required
								/>
								<button
									type="button"
									class="kl-btn kl-btn-sm whitespace-nowrap"
									disabled={detectingHost}
									onclick={() => void detectExternalHost(false)}
								>
									{detectingHost ? 'Поиск…' : 'Определить IP'}
								</button>
							</div>
							{#if hostInfo && hostInfo.candidates?.length > 0}
								<div class="flex flex-wrap gap-1.5 mt-0.5">
									{#each hostInfo.candidates as cand (cand.value)}
										<button
											type="button"
											class="kl-btn kl-btn-sm mono"
											class:is-chip-active={host === cand.value}
											onclick={() => (host = cand.value)}
										>
											{cand.label}: {cand.value}
										</button>
									{/each}
								</div>
							{/if}
							{#if hostInfo?.behindNat}
								<div class="kl-callout-warn flex items-start gap-2 mt-1">
									<span class="kl-badge kl-badge-warn shrink-0">Серый IP</span>
									<span>На WAN-интерфейсе серый IP (<code class="mono">{hostInfo.wanIp}</code>) — возможен CGNAT или двойной NAT.</span>
								</div>
							{/if}
						</FormField>

						{#if engine === 'mrtt' && accounts.length > 0}
							<div class="flex flex-col gap-1.5">
								<div class="kl-label-row">
									<span class="kl-label">Пул аккаунтов VK / MAX</span>
									<InfoTip text="Аккаунты, через которые сервер выдаёт доступ к звонкам клиентам без их собственного аккаунта." />
								</div>
								<div class="flex flex-wrap gap-2">
									{#each accounts as a (a.id)}
										<label
											class="text-[13px] flex items-center gap-1.5 px-2.5 py-1.5 rounded-md border border-border-strong bg-input cursor-pointer"
											title={a.id}
										>
											<input type="checkbox" checked={accIds.includes(a.id)} onchange={() => toggleAcc(a.id)} />
											{a.label}
										</label>
									{/each}
								</div>
							</div>
						{:else if engine === 'qwdtt'}
							<FormField for="srvVkHash" label="Ссылка на звонок VK (необязательно)" hint="Постоянная ссылка звонка VK для добавления в клиентские ссылки подключения.">
								<input id="srvVkHash" class="kl-input mono" type="text" placeholder="vk.ru/call/join/..." bind:value={defaultVkHash} />
							</FormField>
						{/if}
					</FormSection>
				</div>
			{:else}
				<div id="srv-panel-net" role="tabpanel" class="flex flex-col gap-3.5">
					<FormSection title="Порты и подсеть">
						{#snippet action()}
							<span class="kl-mini-pill kl-mini-pill-ok">
								{engine === 'mrtt' ? 'UDP + TCP' : `${qwdttModeLabel(mode)} активен`}
							</span>
						{/snippet}

						{#if engine === 'qwdtt'}
							<FormField for="srvQwdttMode" label="Режим работы" hint={choiceHint(choices.serverMode)}>
								<select id="srvQwdttMode" class="kl-select" bind:value={mode}>
									{#each choices.serverMode as [value, label] (value)}
										<option {value}>{label}</option>
									{/each}
								</select>
							</FormField>

							<div class="grid grid-cols-2 sm:grid-cols-4 gap-2.5">
								<div class="flex flex-col gap-1.5">
									<div class="kl-label-row whitespace-nowrap">
										<span class="kl-active-dot"></span>
										<label for="srvUdp" class="kl-label">DTLS</label>
										<InfoTip text="Основной UDP-порт сервера (WG-over-DTLS, ping/diag)." />
									</div>
									<input
										id="srvUdp"
										class="kl-input mono kl-port-active mt-auto"
										type="number"
										min="1"
										max="65532"
										bind:value={udpPort}
										oninput={() => {
											if (!wgPortCustomized) wgPort = Math.min(65535, Number(udpPort) + 1);
											if (!directPortCustomized) directPort = Math.min(65535, Number(udpPort) + 2);
											if (!rawPortCustomized) rawPort = Math.min(65535, Number(udpPort) + 3);
										}}
										required
									/>
								</div>
								<div class="flex flex-col gap-1.5" class:kl-field-dim={mode === 'raw'}>
									<div class="kl-label-row whitespace-nowrap">
										{#if mode !== 'raw'}<span class="kl-active-dot"></span>{/if}
										<label for="srvWgPort" class="kl-label">WG</label>
										<InfoTip text="Внутренний loopback-порт WireGuard (127.0.0.1, закрыт снаружи и в LAN). В режиме RAW не используется и не открывается." />
									</div>
									<input
										id="srvWgPort"
										class="kl-input mono mt-auto"
										class:kl-port-active={mode !== 'raw'}
										type="number"
										min="1"
										max="65535"
										bind:value={wgPort}
										oninput={() => (wgPortCustomized = true)}
										disabled={mode === 'raw'}
										required={mode !== 'raw'}
									/>
								</div>
								<div class="flex flex-col gap-1.5" class:kl-field-dim={mode === 'raw'}>
									<div class="kl-label-row whitespace-nowrap">
										{#if mode !== 'raw' && Number(directPort) > 0}<span class="kl-active-dot"></span>{/if}
										<label for="srvDirectPort" class="kl-label">Direct</label>
										<InfoTip text="Прямой UDP-порт WireGuard без DTLS (-notls; ниже задержка и CPU). Укажите 0, чтобы отключить Direct." />
									</div>
									<input
										id="srvDirectPort"
										class="kl-input mono mt-auto"
										class:kl-port-active={mode !== 'raw' && Number(directPort) > 0}
										type="number"
										min="0"
										max="65535"
										bind:value={directPort}
										oninput={() => (directPortCustomized = true)}
										disabled={mode === 'raw'}
									/>
								</div>
								<div class="flex flex-col gap-1.5" class:kl-field-dim={mode === 'wg'}>
									<div class="kl-label-row whitespace-nowrap">
										{#if mode !== 'wg'}<span class="kl-active-dot"></span>{/if}
										<label for="srvRawPort" class="kl-label">RAW</label>
										<InfoTip text="UDP-порт RAW-IP туннеля без WireGuard (обычно DTLS + 3). В режиме WG не используется." />
									</div>
									<input
										id="srvRawPort"
										class="kl-input mono mt-auto"
										class:kl-port-active={mode !== 'wg'}
										type="number"
										min="1"
										max="65535"
										bind:value={rawPort}
										oninput={() => (rawPortCustomized = true)}
										disabled={mode === 'wg'}
										required={mode !== 'wg'}
									/>
								</div>
							</div>
							{@render subnetField()}
						{:else}
							<div class="grid grid-cols-1 sm:grid-cols-3 gap-2.5">
								<div class="flex flex-col gap-1.5">
									<div class="kl-label-row">
										<span class="kl-active-dot"></span>
										<label for="srvUdp" class="kl-label">Порт UDP</label>
										<InfoTip text="Основной UDP-порт сервера MRTT для туннельного трафика." />
									</div>
									<input id="srvUdp" class="kl-input mono kl-port-active" type="number" min="1" max="65535" bind:value={udpPort} required />
								</div>
								<FormField for="srvBind" label="Порт TCP" hint="TCP-порт для выдачи ключей клиентам. Может совпадать с UDP-портом.">
									<input id="srvBind" class="kl-input mono" type="number" min="0" max="65535" bind:value={bindPort} />
								</FormField>
								{@render subnetField()}
							</div>
						{/if}
					</FormSection>

					<FormSection title="DNS для клиентов">
						{#snippet action()}
							{#if dnsInfo?.opkgDnsOverride}
								<span class="kl-mini-pill kl-mini-pill-ok">opkg dns-override</span>
							{/if}
						{/snippet}
						<FormField for="srvDnsMode" label="Режим DNS" hint={choiceHint(choices.serverDNS)}>
							<select id="srvDnsMode" class="kl-select" bind:value={dnsMode}>
								{#each choices.serverDNS as [value, label] (value)}
									<option {value}>{label}</option>
								{/each}
							</select>
						</FormField>
						{#if dnsMode === 'auto'}
							<span class="kl-hint">
								Запросы порта 53 направляются на {dnsInfo?.bridgeIp ? `${dnsInfo.bridgeIp}:53 (Bridge0)` : 'шлюз роутера'}{dnsInfo?.opkgDnsOverride ? ' — совместимо со SmartDNS / AdGuard Home в Entware' : ''}.
							</span>
						{:else if dnsMode === 'custom'}
							<FormField for="srvDnsAddr" label="Адрес DNS (IPv4 или IPv4:порт)">
								<input id="srvDnsAddr" class="kl-input mono" type="text" placeholder="192.168.1.1:5353 или 1.1.1.1" bind:value={dns} required />
								<div class="flex flex-wrap gap-1.5 mt-0.5">
									{#each dnsQuickChips as chip (chip.value)}
										<button
											type="button"
											class="kl-btn kl-btn-sm mono"
											class:is-chip-active={dns.trim() === chip.value}
											onclick={() => (dns = chip.value)}
										>
											{chip.label}
										</button>
									{/each}
								</div>
							</FormField>
							<label class="flex items-center gap-2 text-[13px] cursor-pointer">
								<input type="checkbox" bind:checked={dnsIntercept} />
								<span>Перехватывать DNS клиентов (порт 53 → выбранный DNS)</span>
							</label>
						{:else}
							<FormField for="srvDnsPass" label="DNS в профиле клиента (опц.)">
								<input id="srvDnsPass" class="kl-input mono" type="text" placeholder="1.1.1.1" bind:value={dns} />
								<span class="kl-hint">Перехват порта 53 на роутере отключён — клиент использует свой или указанный DNS напрямую.</span>
							</FormField>
						{/if}
					</FormSection>
				</div>
			{/if}
		</div>

		<div class="kl-dialog-footer">
			<button type="button" class="kl-btn" onclick={() => (open = false)}>Отмена</button>
			<button type="submit" class="kl-btn kl-btn-primary" disabled={saving}>
				{#if saving}
					{isEdit ? 'Сохранение…' : 'Создание…'}
				{:else}
					{isEdit ? 'Сохранить' : 'Создать сервер'}
				{/if}
			</button>
		</div>
	</form>
</Modal>

<style>
	.is-chip-active {
		background: var(--accent-soft);
		color: var(--accent);
		border-color: var(--accent);
	}
</style>
