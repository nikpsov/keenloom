<script lang="ts">
	import { choices, choiceHint } from './choices';
	import RoleInstall from './RoleInstall.svelte';
	import { onDestroy, untrack } from 'svelte';
	import {
		api,
		type AccountMeta,
		type ActivationMode,
		type AuthMode,
		type DecodedLink,
		type InstanceView,
		type PolicyInfo,
		type WANInfo
	} from '$lib/api';
	import { app } from '$lib/app.svelte';
	import InfoTip from '$lib/components/InfoTip.svelte';
	import FormField from '$lib/components/patterns/FormField.svelte';
	import FormSection from '$lib/components/patterns/FormSection.svelte';
	import Icon from '$lib/components/ui/Icon.svelte';
	import Modal from '$lib/components/ui/Modal.svelte';
	import { debounce } from '$lib/utils/async';
	import { getErrorMessage } from '$lib/utils/errors';
	import { archDefaultWorkers, isCoreInstalled, WORKER_PRESETS } from './helpers';

	/**
	 * Единая модалка подключения (Create, 2 шага) и редактирования (Edit, 3 вкладки) клиента VK TURN.
	 *
	 * Особенности доменной логики:
	 * - При декодировании ссылки на шаге 1 используется debounce (300ms) + `decodeSeq` против гонок.
	 * - Для `qwdtt` в режиме `wg`, если в ссылке не было явного `&raw=` (`!sc.rawPortExplicit`),
	 *   поле RAW-порта предзаполняется каноническим `dtlsPort + 3`, но флаг `rawPortExplicit`
	 *   остаётся `false` для предупреждения при переключении в RAW.
	 */
	let {
		open = $bindable(false),
		client = null,
		existingClients = [],
		accounts = [],
		policies = [],
		wans = [],
		onSaved
	}: {
		open: boolean;
		/** `null` = 2-шаговый мастер подключения, объект `InstanceView` = редактирование. */
		client: InstanceView | null;
		existingClients: InstanceView[];
		accounts: AccountMeta[];
		policies: PolicyInfo[];
		wans?: WANInfo[];
		onSaved: () => Promise<void> | void;
	} = $props();

	type FormTab = 'main' | 'server' | 'tuning';

	const isEdit = $derived(client !== null);

	let step = $state<1 | 2>(1);
	let tab = $state<FormTab>('main');

	// Шаг 1 (создание) и подмена ссылки (редактирование)
	let rawLink = $state('');
	let decoded = $state<DecodedLink | null>(null);
	let decodeErr = $state('');
	let decoding = $state(false);
	let decodeSeq = 0;

	let replaceLink = $state('');
	let replacingLink = $state(false);
	let replacedSA = $state<Record<string, unknown> | null>(null);

	// Общие поля формы
	let engine = $state('qwdtt');
	let name = $state('');
	let host = $state('');
	let port = $state(56000);
	let pass = $state('');
	let showPass = $state(false);
	let bindPort = $state(56002);
	let workers = $state(27);
	let transport = $state<'udp' | 'tcp'>('udp');
	let obfs = $state<'audio' | 'video' | 'unified'>('unified');
	let qwdttMode = $state<'raw' | 'wg'>('raw');
	let noTls = $state(true);
	let dtlsPort = $state(0);
	let directPort = $state(0);
	const maskOptions = $derived(engine === 'qwdtt' ? choices.mask : choices.mask.slice(1));
	let nativeSrtp = $state('');
	let goDns = $state('yandex');
	let rawPortExplicit = $state(true);
	let deviceId = $state('');
	let authMode = $state<AuthMode>('vk_teams');
	let hasSA = $state(false);
	let accId = $state('');
	let exposeInNdms = $state(true);
	let selectedPolicies = $state<string[]>([]);
	let bindWan = $state('');
	const clientCore = $derived(app.getComponent('vk-turn')?.cores?.find(c => c.engine === engine));
	const canBind = $derived(clientCore?.wanBinding?.supported === true);
	const incompatible = $derived(!canBind && Boolean(bindWan));
	let activationMode = $state<ActivationMode>('always');
	let healthCheck = $state(false);

	let saving = $state(false);
	let testingTeams = $state(false);
	let teamsTestMsg = $state('');
	let teamsTestOk = $state<boolean | null>(null);

	function initForm(target: InstanceView | null) {
		tab = 'main';
		rawLink = '';
		decoded = null;
		decodeErr = '';
		decoding = false;
		replaceLink = '';
		replacingLink = false;
		replacedSA = null;
		showPass = false;
		saving = false;
		teamsTestMsg = '';
		teamsTestOk = null;

		if (target) {
			step = 2;
			const cfg = target.config ?? {};
			const sa = cfg.sa as Record<string, unknown> | undefined;
			engine = target.engine;
			name = target.name;
			host = String(cfg.host ?? '');
			port = Number(cfg.peerPort ?? (target.engine === 'qwdtt' ? 56003 : 56000));
			pass = String(cfg.password ?? '');
			bindPort = Number(sa?.bindPort ?? 56002);
			qwdttMode = cfg.mode === 'wg' ? 'wg' : 'raw';
			noTls = Boolean(cfg.noTls);
			dtlsPort = Number(cfg.dtlsPort ?? 0);
			directPort = Number(cfg.directPort ?? 0);
			workers = Number(cfg.workers ?? archDefaultWorkers());
			transport = cfg.turnTransport === 'tcp' ? 'tcp' : 'udp';
			obfs =
				target.engine === 'qwdtt' && cfg.obfs === 'unified'
					? 'unified'
					: cfg.obfs === 'video'
						? 'video'
						: 'audio';
			nativeSrtp = String(cfg.nativeSrtp ?? '');
			goDns = String(cfg.goDns ?? 'yandex');
			rawPortExplicit = target.engine !== 'qwdtt' || cfg.rawPortExplicit !== false;
			deviceId = String(cfg.deviceId ?? '');
			authMode = target.authMode;
			hasSA = Boolean(sa);
			accId = target.accountIds?.[0] ?? accounts[0]?.id ?? '';
			exposeInNdms = target.exposeInNdms !== false;
			selectedPolicies = [...(target.policies ?? [])];
			bindWan = target.bindWan ?? '';
			activationMode = target.activationMode === 'auto' ? 'auto' : 'always';
			healthCheck = Boolean(target.healthCheck);
		} else {
			step = 1;
			engine = 'qwdtt';
			name = '';
			host = '';
			port = 56000;
			pass = '';
			bindPort = 56002;
			workers = archDefaultWorkers();
			transport = 'udp';
			obfs = 'unified';
			qwdttMode = 'raw';
			noTls = true;
			dtlsPort = 0;
			directPort = 0;
			nativeSrtp = '';
			goDns = 'yandex';
			rawPortExplicit = true;
			deviceId = '';
			authMode = 'vk_teams';
			hasSA = false;
			accId = accounts[0]?.id ?? '';
			exposeInNdms = true;
			selectedPolicies = [];
			bindWan = '';
			activationMode = 'always';
			healthCheck = false;
		}
	}

	let wasOpen = false;
	$effect(() => {
		const isOpen = open;
		if (isOpen && !wasOpen) {
			untrack(() => initForm(client));
		} else if (!isOpen && wasOpen) {
			debouncedDecode.cancel();
			decodeSeq++;
		}
		wasOpen = isOpen;
	});

	async function runDecode(autoAdvance = true) {
		decoded = null;
		decodeErr = '';
		const val = rawLink.trim();
		if (!val) return;
		const seq = ++decodeSeq;
		decoding = true;
		try {
			const res = await api.decodeLink(val);
			if (seq !== decodeSeq || !open) return;
			decoded = res;
			engine = res.engine;
			const sc = res.suggestedClientConf ?? {};
			if (res.name) {
				name = res.name;
			} else {
				const prefix = `client-${res.engine}`;
				const existing = new Set(existingClients.map((c) => c.name.toLowerCase()));
				let n = 1;
				while (existing.has(`${prefix}-${n}`)) n++;
				name = `${prefix}-${n}`;
			}
			host = String(sc.host ?? res.host ?? '');
			port = Number(sc.peerPort ?? res.peerPort ?? 56000);
			pass = String(sc.password ?? '');
			showPass = false;
			const saObj = sc.sa as Record<string, unknown> | undefined;
			hasSA = res.hasServerBinding || Boolean(saObj);
			bindPort = Number(saObj?.bindPort ?? 56002);
			const suggestedW = Number(sc.workers ?? 0);
			workers = suggestedW > 0 ? suggestedW : archDefaultWorkers();
			transport = sc.turnTransport === 'tcp' ? 'tcp' : 'udp';
			if (res.engine === 'qwdtt') {
				obfs = sc.obfs === 'audio' || sc.obfs === 'video' ? sc.obfs : 'unified';
				qwdttMode = sc.mode === 'wg' ? 'wg' : 'raw';
				noTls = Boolean(sc.noTls);
				dtlsPort = Number(sc.dtlsPort ?? 0);
				directPort = Number(sc.directPort ?? 0);
				if (qwdttMode === 'wg' && !sc.rawPortExplicit) {
					port = Number(sc.dtlsPort || 56000) + 3;
				}
			} else {
				obfs = sc.obfs === 'video' ? 'video' : 'audio';
				qwdttMode = 'raw';
				noTls = false;
				dtlsPort = 0;
				directPort = 0;
			}
			nativeSrtp = String(sc.nativeSrtp ?? '');
			goDns = String(sc.goDns ?? 'yandex');
			rawPortExplicit = res.engine !== 'qwdtt' || Boolean(sc.rawPortExplicit);
			if (res.hasServerBinding) {
				authMode = 'server_binding';
			} else if (accounts.length === 0) {
				authMode = 'vk_teams';
			} else {
				authMode = res.suggestedAuthMode;
			}
			if (autoAdvance) {
				tab = 'main';
				step = 2;
			}
		} catch (e) {
			if (seq !== decodeSeq || !open) return;
			decodeErr = getErrorMessage(e, 'Не удалось разобрать ссылку');
		} finally {
			if (seq === decodeSeq) decoding = false;
		}
	}

	const debouncedDecode = debounce(() => {
		void runDecode(true);
	}, 300);

	async function applyReplacementLink() {
		const raw = replaceLink.trim();
		if (!raw) {
			app.notifyError('Вставьте новую ссылку подключения');
			return;
		}
		replacingLink = true;
		try {
			const res = await api.decodeLink(raw);
			if (res.engine !== engine) {
				app.notifyError(`Ссылка относится к движку ${res.engine.toUpperCase()}, а этот клиент — ${engine.toUpperCase()}`);
				return;
			}
			const sc = res.suggestedClientConf ?? {};
			host = String(sc.host ?? res.host ?? host);
			port = Number(sc.peerPort ?? res.peerPort ?? port);
			pass = String(sc.password ?? pass);
			if (engine === 'qwdtt') {
				qwdttMode = sc.mode === 'wg' ? 'wg' : 'raw';
				noTls = Boolean(sc.noTls);
				dtlsPort = Number(sc.dtlsPort ?? dtlsPort);
				directPort = Number(sc.directPort ?? directPort);
				rawPortExplicit = Boolean(sc.rawPortExplicit);
			}
			if (engine === 'mrtt' && sc.sa && typeof sc.sa === 'object') {
				const saObj = sc.sa as Record<string, unknown>;
				replacedSA = saObj;
				hasSA = true;
				bindPort = Number(saObj.bindPort ?? bindPort);
			}
			replaceLink = '';
			app.notifySuccess('Параметры из ссылки подставлены — нажмите «Сохранить»');
		} catch (e) {
			app.notifyError(getErrorMessage(e, 'Не удалось разобрать ссылку'));
		} finally {
			replacingLink = false;
		}
	}

	async function runVKTeamsTest() {
		testingTeams = true;
		teamsTestMsg = '';
		teamsTestOk = null;
		try {
			const res = await api.testVKTeams();
			teamsTestOk = res.ok;
			teamsTestMsg = res.ok ? 'VK Teams доступен' : res.error || 'VK Teams недоступен';
		} catch (e) {
			teamsTestOk = false;
			teamsTestMsg = getErrorMessage(e, 'Ошибка проверки VK Teams');
		} finally {
			testingTeams = false;
		}
	}

	function togglePolicy(id: string) {
		selectedPolicies = selectedPolicies.includes(id)
			? selectedPolicies.filter((p) => p !== id)
			: [...selectedPolicies, id];
	}

	async function handleSubmit(e: SubmitEvent) {
		e.preventDefault();
		if (saving || incompatible) return;
		if (!isEdit && !decoded) return;
		saving = true;
		try {
			const cfg: Record<string, unknown> = {
				...(isEdit ? {} : (decoded?.suggestedClientConf ?? {})),
				host: host.trim(),
				peerPort: Number(port),
				password: pass,
				workers: Number(workers),
				turnTransport: transport,
				obfs
			};
			if (isEdit) {
				cfg.deviceId = deviceId.trim();
			}
			if (engine === 'qwdtt') {
				cfg.mode = qwdttMode;
				cfg.noTls = qwdttMode === 'wg' ? noTls : false;
				cfg.goDns = goDns;
				cfg.rawPortExplicit = rawPortExplicit;
				if (dtlsPort > 0) cfg.dtlsPort = Number(dtlsPort);
				if (directPort > 0) cfg.directPort = Number(directPort);
			}
			if (engine === 'mrtt') {
				cfg.nativeSrtp = nativeSrtp;
				if (isEdit && hasSA) {
					cfg.sa = replacedSA ? { ...replacedSA, bindPort: Number(bindPort) } : { bindPort: Number(bindPort) };
				} else if (!isEdit && decoded?.hasServerBinding && cfg.sa && typeof cfg.sa === 'object') {
					cfg.sa = { ...(cfg.sa as Record<string, unknown>), bindPort: Number(bindPort) };
				}
			}

			const effectiveBindWan = bindWan.trim();
			const effectiveActivation: ActivationMode =
				effectiveBindWan && activationMode === 'auto' ? 'auto' : 'always';

			if (client) {
				await api.updateInstance(client.id, {
					name: name.trim(),
					exposeInNdms,
					bindWan: effectiveBindWan,
					activationMode: effectiveActivation,
					healthCheck,
					policies: exposeInNdms ? selectedPolicies : [],
					authMode,
					accountIds: authMode === 'local_account' && accId ? [accId] : [],
					config: cfg
				});
				app.notifySuccess('Настройки клиента обновлены');
			} else if (decoded) {
				const coreReady = isCoreInstalled(decoded.engine, 'client');
				await api.createInstance({
					name: name.trim() || decoded.name || 'client',
					role: 'client',
					engine: decoded.engine,
					enabled: coreReady,
					ifaceMode: 'rawtun',
					exposeInNdms,
					bindWan: effectiveBindWan,
					activationMode: effectiveActivation,
					healthCheck,
					policies: exposeInNdms ? selectedPolicies : [],
					authMode,
					accountIds: authMode === 'local_account' && accId ? [accId] : [],
					config: cfg
				});
				if (coreReady) {
					app.notifySuccess('Клиент создан');
				} else {
					app.notify(
						`Клиент создан (отключён — установите ядро ${decoded.engine.toUpperCase()} в «Настройки → Компоненты»)`,
						'warn'
					);
				}
			}

			open = false;
			await onSaved();
		} catch (err) {
			app.notifyError(getErrorMessage(err, isEdit ? 'Ошибка сохранения клиента' : 'Ошибка создания клиента'));
		} finally {
			saving = false;
		}
	}

	onDestroy(() => {
		debouncedDecode.cancel();
	});
</script>

<Modal bind:open title={isEdit ? 'Редактировать клиент' : 'Подключить клиент'} top={true}>
	{#snippet headerExtra()}
		{#if isEdit}
			<span class="kl-badge {engine === 'qwdtt' ? 'kl-badge-teal' : 'kl-badge-blue'} uppercase">{engine}</span>
		{/if}
	{/snippet}

	{#snippet subheader()}
		{#if !isEdit}
			<div class="kl-stepper" aria-label="Шаги подключения">
				<span class="kl-step" class:is-active={step === 1} class:is-done={step === 2}>
					<span class="kl-step-num">1</span>
					<span>Ссылка</span>
				</span>
				<span class="kl-step-line"></span>
				<span class="kl-step" class:is-active={step === 2}>
					<span class="kl-step-num">2</span>
					<span>Параметры</span>
				</span>
			</div>
		{/if}

		{#if step === 2 && (isEdit || decoded)}
			<div class="kl-tablist px-5 !mb-0" role="tablist" aria-label="Разделы настройки клиента">
				<button type="button" role="tab" class="kl-tab" aria-selected={tab === 'main'} aria-controls="cli-panel-main" onclick={() => (tab = 'main')}>
					Основные
				</button>
				<button type="button" role="tab" class="kl-tab" aria-selected={tab === 'server'} aria-controls="cli-panel-server" onclick={() => (tab = 'server')}>
					Сервер и порты
				</button>
				<button type="button" role="tab" class="kl-tab" aria-selected={tab === 'tuning'} aria-controls="cli-panel-tuning" onclick={() => (tab = 'tuning')}>
					Тюнинг
				</button>
			</div>
		{/if}
	{/snippet}

	{#if !isEdit && step === 1}
		<div class="kl-dialog-scroll p-5 flex flex-col gap-3.5">
			<div class="flex flex-col gap-1.5">
				<label for="rawLink" class="kl-label">Ссылка подключения (<span class="mono">mrtt://</span>, <span class="mono">qwdtt://</span> или <span class="mono">wdtt://</span>)</label>
				<textarea
					id="rawLink"
					class="kl-input mono min-h-[86px]"
					placeholder="Вставьте ссылку подключения…"
					bind:value={rawLink}
					oninput={() => debouncedDecode()}
					required
				></textarea>
				<span class="kl-hint">После вставки корректной ссылки мастер автоматически перейдёт к параметрам.</span>
			</div>

			{#if decodeErr}
				<div class="text-[13px] px-3 py-2 rounded-md bg-warn-soft text-warn" role="alert">{decodeErr}</div>
			{/if}

			<div class="flex justify-between items-center pt-2 border-t border-border">
				<button type="button" class="kl-btn" onclick={() => (open = false)}>Отмена</button>
				<button
					type="button"
					class="kl-btn kl-btn-primary"
					disabled={!rawLink.trim() || decoding}
					onclick={() => {
						debouncedDecode.cancel();
						void runDecode(true);
					}}
				>
					{decoding ? 'Проверка…' : 'Далее →'}
				</button>
			</div>
		</div>
	{:else if isEdit || decoded}
		<form onsubmit={handleSubmit} class="kl-dialog-form">
			<div class="kl-dialog-body">
				{#if tab === 'main'}
					<div id="cli-panel-main" role="tabpanel" class="flex flex-col gap-3.5">
					<RoleInstall {engine} role="client" />
						{#if !isEdit && decoded}
							<div class="px-3.5 py-2.5 rounded-lg border border-accent-border bg-accent-soft flex items-center justify-between gap-3">
								<div class="min-w-0">
									<div class="font-semibold text-[14px] mono truncate">{decoded.engine.toUpperCase()} · {host || decoded.host}:{port}</div>
									<div class="text-[12.5px] text-muted">
										{decoded.hasServerBinding ? 'Поддерживает авторизацию ключом сервера' : 'Поддерживает VK Teams (без аккаунта) или ваш аккаунт VK/MAX'}
									</div>
								</div>
								<button type="button" class="kl-btn kl-btn-sm shrink-0" onclick={() => (step = 1)}>Изменить</button>
							</div>
						{/if}

						<FormSection title="Профиль">
							<FormField for="cliName" label="Название туннеля">
								<input id="cliName" class="kl-input" type="text" bind:value={name} required />
							</FormField>

							<FormField for="cliAuthMode" label="Вход в звонок VK" hint={[
								...(hasSA || authMode === 'server_binding' ? ['• Ключ сервера — используется ключ из ссылки. Ваш аккаунт не нужен.'] : []),
								'• Без аккаунта — используется гостевой звонок VK Teams.',
								'• Мой аккаунт VK / MAX — выберите добавленный на роутер аккаунт.'
							].join('\n')}>
								<div class="flex gap-2">
									<select id="cliAuthMode" class="kl-select flex-1 min-w-0" bind:value={authMode}>
										{#if hasSA || authMode === 'server_binding'}
											<option value="server_binding">Ключ сервера</option>
										{/if}
										<option value="vk_teams">Без аккаунта</option>
										<option value="local_account" disabled={accounts.length === 0}>
											Мой аккаунт VK / MAX{accounts.length === 0 ? ' (нет аккаунтов)' : ''}
										</option>
									</select>
									{#if authMode === 'vk_teams'}
										<button type="button" class="kl-btn kl-btn-sm whitespace-nowrap" disabled={testingTeams} onclick={() => void runVKTeamsTest()}>
											{testingTeams ? 'Проверка…' : 'Проверить'}
										</button>
									{/if}
								</div>
								{#if authMode === 'vk_teams'}
									<span
										class="kl-hint"
										class:text-ok={teamsTestOk === true}
										class:text-err={teamsTestOk === false}
									>
										{teamsTestMsg || 'Гостевой звонок VK Teams — вход в аккаунт не требуется.'}
									</span>
								{/if}
							</FormField>

							{#if authMode === 'local_account' && accounts.length > 0}
								<FormField for="cliAcc" label="Мой аккаунт VK / MAX">
									<select id="cliAcc" class="kl-select" bind:value={accId} required>
										{#each accounts as a (a.id)}
											<option value={a.id}>{a.label} ({a.id}, {a.provider.toUpperCase()})</option>
										{/each}
									</select>
								</FormField>
							{/if}
						</FormSection>

						<FormSection title="Для устройств (Keenetic)">
							{#snippet action()}
								<input type="checkbox" switch bind:checked={exposeInNdms} aria-label="Показывать в Keenetic" />
							{/snippet}
							<span class="kl-hint">
								{exposeInNdms
									? 'Туннель виден в «Приоритетах подключений» Keenetic — его можно назначить устройствам.'
									: 'Туннель скрыт из меню Keenetic и используется только для внутренней маршрутизации.'}
							</span>
							{#if exposeInNdms && policies.length > 0}
								<div class="flex flex-wrap gap-2">
									{#each policies as p (p.id)}
										<label title={p.id} class="text-[13px] flex items-center gap-1.5 px-2.5 py-1.5 rounded-md border border-border-strong bg-input cursor-pointer">
											<input type="checkbox" checked={selectedPolicies.includes(p.id)} onchange={() => togglePolicy(p.id)} />
											{p.description || p.id}
										</label>
									{/each}
								</div>
							{/if}
						</FormSection>

						<FormSection title="Резервирование и контроль">
							<div class="grid grid-cols-1 sm:grid-cols-2 gap-3">
								<FormField
									for="cliBindWan"
									label="Выход через подключение"
									hint="Привязывает сам туннель к выбранному подключению (например, модему). Защищает от зацикливания, когда туннель стоит выше модема в приоритетах Keenetic."
								>
									<select
										id="cliBindWan"
										class="kl-select"
										bind:value={bindWan}
										disabled={!canBind && !bindWan}
										onchange={(event) => {
											if (!event.currentTarget.value) activationMode = 'always';
										}}
									>
										<option value="">Авто (системный маршрут)</option>
										{#each wans as w (w.id)}
											<option value={w.id} disabled={!canBind}>
												{w.description ? `${w.description} (${w.id})` : w.id}{w.connected === false ? ' — не в сети' : ''}
											</option>
										{/each}
										{#if bindWan && !wans.some((w) => w.id === bindWan)}
											<option value={bindWan} disabled={!canBind}>{bindWan} (сохранено)</option>
										{/if}
									</select>
								</FormField>

								<FormField
									for="cliActivationMode"
									label="Режим работы"
									hint={canBind && !bindWan
										? 'Сейчас доступен только постоянный режим. Для автоматического запуска выберите конкретное подключение в поле «Выход через подключение». Через него роутер будет проверять доступ в интернет.'
										: choiceHint(choices.activation)}
								>
									<select
										id="cliActivationMode"
										class="kl-select"
										bind:value={activationMode}
										disabled={!canBind || !bindWan}
									>
										{#each choices.activation as [value, label] (value)}
											<option {value}>{label}</option>
										{/each}
									</select>
								</FormField>
							</div>

							{#if !canBind}
								<div class="text-[12px] px-3 py-2 rounded-md bg-accent-soft text-text">
									{#if incompatible}
										Чтобы сохранить изменения, выберите «Авто (системный маршрут)» или обновите ядро.
									{/if}
									Для выбора модема или другого подключения и автоматического резервирования
									установите клиентское ядро {engine.toUpperCase()}
									{#if clientCore?.wanBinding?.minimum}{clientCore.wanBinding.minimum} или новее{/if}.
									{#if clientCore?.version?.startsWith('manual')}
										Поддержку этой функции в загруженном вручную ядре подтвердить не удалось.
									{:else if clientCore?.version && isCoreInstalled(engine, 'client')}
										Сейчас установлена версия {clientCore.version}.
									{/if}
									<a class="underline" href="/settings?tab=components">Открыть компоненты</a>
								</div>
							{:else if bindWan && activationMode === 'auto'}
								<div class="text-[12px] px-3 py-2 rounded-md bg-accent-soft text-text">
									Поставьте интерфейс этого туннеля <strong>выше модема</strong> (и ниже проводного WAN, если он есть) в «Приоритетах подключений» Keenetic. Штатный Ping Check на модеме включать не нужно.
								</div>
							{/if}

							<label class="flex items-center justify-between gap-3 cursor-pointer text-[13px] pt-1">
								<span class="flex items-center gap-1.5">
									<span>Проверять связь через туннель (Watchdog)</span>
									<InfoTip text="Раз в минуту проверяет реальное прохождение трафика через туннель и автоматически перезапускает его при зависании." />
								</span>
								<input type="checkbox" switch bind:checked={healthCheck} />
							</label>
						</FormSection>
					</div>
				{:else if tab === 'server'}
					<div id="cli-panel-server" role="tabpanel" class="flex flex-col gap-3.5">
						<FormSection title="Подключение">
							<div class="grid grid-cols-1 sm:grid-cols-2 gap-3">
								<FormField for="cliHost" label="Адрес сервера">
									<input id="cliHost" class="kl-input mono" type="text" bind:value={host} required />
								</FormField>
								<div class="flex flex-col gap-1.5">
									<label for="cliPass" class="kl-label">Пароль профиля</label>
									<div class="flex gap-1.5">
										<input id="cliPass" class="kl-input mono flex-1 min-w-0" type={showPass ? 'text' : 'password'} bind:value={pass} required />
										<button
											type="button"
											class="kl-btn kl-btn-sm kl-btn-icon-only shrink-0"
											onclick={() => (showPass = !showPass)}
											title={showPass ? 'Скрыть пароль' : 'Показать пароль'}
											aria-label={showPass ? 'Скрыть пароль' : 'Показать пароль'}
										>
											<Icon name={showPass ? 'eye-off' : 'eye'} size={16} />
										</button>
									</div>
								</div>
							</div>

							{#if engine === 'qwdtt'}
								<div class="grid grid-cols-1 sm:grid-cols-2 gap-3">
									<FormField for="cliQwdttMode" label="Режим работы" hint={choiceHint(choices.clientMode)}>
										<select id="cliQwdttMode" class="kl-select" bind:value={qwdttMode}>
											{#each choices.clientMode as [value, label] (value)}
												<option {value}>{label}</option>
											{/each}
										</select>
									</FormField>
									{#if qwdttMode === 'wg'}
										<FormField for="cliWgProto" label="Подключение WireGuard" hint={choiceHint(choices.wgTransport)}>
											<select
												id="cliWgProto"
												class="kl-select"
												value={noTls ? 'direct' : 'dtls'}
												onchange={(e) => (noTls = e.currentTarget.value === 'direct')}
											>
												{#each choices.wgTransport as [value, label] (value)}
													<option {value}>{label}</option>
												{/each}
											</select>
										</FormField>
									{/if}
								</div>
							{/if}
						</FormSection>

						<FormSection title="Порты ({engine === 'mrtt' ? 'UDP / TCP' : 'UDP'})">
							{#snippet action()}
								<span class="kl-mini-pill kl-mini-pill-ok">
									{engine === 'mrtt'
										? 'UDP активен'
										: qwdttMode === 'wg'
											? noTls
												? 'WG · Direct активен'
												: 'WG · DTLS активен'
											: 'RAW активен'}
								</span>
							{/snippet}

							{#if engine === 'qwdtt'}
								<div class="grid grid-cols-1 sm:grid-cols-3 gap-2.5">
									<div class="flex flex-col gap-1.5" class:kl-field-dim={qwdttMode !== 'wg' || noTls}>
										<div class="kl-label-row whitespace-nowrap">
											{#if qwdttMode === 'wg' && !noTls}<span class="kl-active-dot"></span>{/if}
											<label for="cliDtls" class="kl-label">DTLS</label>
											<InfoTip text="Основной UDP-порт сервера для WG-over-DTLS." />
										</div>
										<input
											id="cliDtls"
											class="kl-input mono mt-auto"
											class:kl-port-active={qwdttMode === 'wg' && !noTls}
											type="number"
											min="0"
											max="65535"
											bind:value={dtlsPort}
											required={qwdttMode === 'wg' && !noTls}
										/>
									</div>
									<div class="flex flex-col gap-1.5" class:kl-field-dim={qwdttMode !== 'wg' || !noTls}>
										<div class="kl-label-row whitespace-nowrap">
											{#if qwdttMode === 'wg' && noTls}<span class="kl-active-dot"></span>{/if}
											<label for="cliDirect" class="kl-label">Direct</label>
											<InfoTip text="Прямой UDP-порт WireGuard без DTLS (-notls; обычно DTLS + 2)." />
										</div>
										<input
											id="cliDirect"
											class="kl-input mono mt-auto"
											class:kl-port-active={qwdttMode === 'wg' && noTls}
											type="number"
											min="0"
											max="65535"
											bind:value={directPort}
											required={qwdttMode === 'wg' && noTls}
										/>
									</div>
									<div class="flex flex-col gap-1.5" class:kl-field-dim={qwdttMode !== 'raw'}>
										<div class="kl-label-row whitespace-nowrap">
											{#if qwdttMode === 'raw'}<span class="kl-active-dot"></span>{/if}
											<label for="cliPort" class="kl-label">RAW</label>
											<InfoTip text="Рабочий UDP-порт RAW-туннеля (обычно DTLS + 3)." />
										</div>
										<input
											id="cliPort"
											class="kl-input mono mt-auto"
											class:kl-port-active={qwdttMode === 'raw'}
											type="number"
											min="1"
											max="65535"
											bind:value={port}
											oninput={() => (rawPortExplicit = true)}
											required={qwdttMode === 'raw'}
										/>
									</div>
								</div>
								{#if qwdttMode === 'raw' && !rawPortExplicit}
									<div class="text-[12px] px-3 py-2 rounded-md bg-warn-soft text-warn">
										В ссылке не указан отдельный <span class="mono">&amp;raw=</span> порт — укажите RAW-порт сервера вручную или переключите режим на <strong>WireGuard</strong>.
									</div>
								{/if}
							{:else}
								<div class="grid grid-cols-1 sm:grid-cols-2 gap-3">
									<div class="flex flex-col gap-1.5">
										<div class="kl-label-row">
											<span class="kl-active-dot"></span>
											<label for="cliPort" class="kl-label">Порт сервера (UDP)</label>
											<InfoTip text="Основной UDP-порт сервера MRTT для туннельного трафика." />
										</div>
										<input id="cliPort" class="kl-input mono kl-port-active" type="number" min="1" max="65535" bind:value={port} required />
									</div>
									{#if hasSA}
										<FormField for="cliBindPort" label="Порт привязки (TCP)" hint="TCP-порт для выдачи ключей клиентам. Может совпадать с UDP-портом.">
											<input id="cliBindPort" class="kl-input mono" type="number" min="1" max="65535" bind:value={bindPort} />
										</FormField>
									{/if}
								</div>
							{/if}
						</FormSection>

						{#if isEdit}
							<details class="kl-compact-import">
								<summary>
									<span>↻ Заменить параметры из новой ссылки</span>
									<InfoTip text="Перезапишет адрес, порты, пароль и привязку, сохранив имя, OpkgTun и политики Keenetic." />
								</summary>
								<div class="kl-compact-import-body">
									<input
										id="editNewLink"
										class="kl-input mono flex-1 min-w-0"
										type="text"
										placeholder={engine === 'qwdtt' ? 'qwdtt://... или wdtt://...' : 'mrtt://...'}
										bind:value={replaceLink}
									/>
									<button type="button" class="kl-btn kl-btn-sm whitespace-nowrap" disabled={replacingLink} onclick={() => void applyReplacementLink()}>
										{replacingLink ? '…' : 'Подставить'}
									</button>
								</div>
							</details>
						{/if}
					</div>
				{:else}
					<div id="cli-panel-tuning" role="tabpanel" class="flex flex-col gap-3.5">
						<FormSection title="Транспорт и маскировка">
							<div class="grid grid-cols-1 sm:grid-cols-3 gap-2.5">
								<FormField for="cliWorkers" label="Потоки" hint="Оставьте предложенное значение. Больше потоков сильнее нагружают роутер и иногда снижают скорость. Если связь замедлилась, попробуйте 9 потоков.">
									<input id="cliWorkers" class="kl-input mono" type="number" min="9" max="72" step="9" bind:value={workers} />
								</FormField>
								<FormField for="cliTransport" label="Транспорт" hint={choiceHint(choices.transport)}>
									<select id="cliTransport" class="kl-select" bind:value={transport}>
										{#each choices.transport as [value, label] (value)}
											<option {value}>{label}</option>
										{/each}
									</select>
								</FormField>
								<FormField for="cliObfs" label="Маскировка" hint={choiceHint(maskOptions)}>
									<select id="cliObfs" class="kl-select" bind:value={obfs}>
										{#each maskOptions as [value, label] (value)}
											<option {value}>{label}</option>
										{/each}
									</select>
								</FormField>
							</div>
							<div class="flex gap-1.5 items-center flex-wrap">
								{#each WORKER_PRESETS as n (n)}
									<button
										type="button"
										class="kl-btn kl-btn-sm mono"
										class:is-chip-active={workers === n}
										onclick={() => (workers = n)}
									>
										{n} пот.
									</button>
								{/each}
							</div>
						</FormSection>

						<FormSection title="Дополнительно">
							<div class="grid grid-cols-1 {isEdit ? 'sm:grid-cols-2' : ''} gap-3">
								{#if engine === 'mrtt'}
									<FormField for="cliNativeSrtp" label="Режим SRTP" hint={choiceHint(choices.srtp)}>
										<select id="cliNativeSrtp" class="kl-select" bind:value={nativeSrtp}>
											{#each choices.srtp as [value, label] (value)}
												<option {value}>{label}</option>
											{/each}
										</select>
									</FormField>
								{:else}
									<FormField for="cliGoDns" label="DNS для VK" hint={choiceHint(choices.dnsProvider)}>
										<select id="cliGoDns" class="kl-select mono" bind:value={goDns}>
											{#each choices.dnsProvider as [value, label] (value)}
												<option {value}>{label}</option>
											{/each}
										</select>
									</FormField>
								{/if}

								{#if isEdit}
									<FormField for="cliDevId" label="Идентификатор устройства" hint="Уникальный идентификатор устройства для привязки на сервере.">
										<input id="cliDevId" class="kl-input mono" type="text" bind:value={deviceId} placeholder="Авто" />
									</FormField>
								{/if}
							</div>
						</FormSection>
					</div>
				{/if}
			</div>

			<div class="kl-dialog-footer">
				{#if isEdit}
					<button type="button" class="kl-btn" onclick={() => (open = false)}>Отмена</button>
				{:else}
					<button type="button" class="kl-btn" onclick={() => (step = 1)}>← Назад</button>
				{/if}
				<button type="submit" class="kl-btn kl-btn-primary" disabled={saving || incompatible}>
					{#if saving}
						{isEdit ? 'Сохранение…' : 'Подключение…'}
					{:else}
						{isEdit ? 'Сохранить' : 'Подключить'}
					{/if}
				</button>
			</div>
		</form>
	{/if}
</Modal>

<style>
	.is-chip-active {
		background: var(--accent-soft);
		color: var(--accent);
		border-color: var(--accent);
	}
</style>
