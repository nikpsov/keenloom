<script lang="ts">
	import { untrack } from 'svelte';
	import {
		api,
		type RoutingConfig,
		type RoutingGroup,
		type RoutingInterfaceTarget
	} from '$lib/api';
	import { app } from '$lib/app.svelte';
	import FormField from '$lib/components/patterns/FormField.svelte';
	import FormSection from '$lib/components/patterns/FormSection.svelte';
	import Modal from '$lib/components/ui/Modal.svelte';
	import { getErrorMessage } from '$lib/utils/errors';
	import { GROUP_MODE_HINT, targetLabel } from './helpers';

	let {
		open = $bindable(false),
		group = null,
		config,
		interfaces = [],
		onSaved
	}: {
		open: boolean;
		group: RoutingGroup | null;
		config: RoutingConfig;
		interfaces: RoutingInterfaceTarget[];
		onSaved: () => Promise<void> | void;
	} = $props();

	const isEdit = $derived(group !== null);

	let name = $state('');
	let mode = $state<'selector' | 'urltest' | 'failover' | 'chain'>('chain');
	let members = $state<string[]>([]);
	let nextMember = $state('');
	let fallbackDirect = $state(false);
	let saving = $state(false);
	let errMsg = $state('');

	const availableTargets = $derived.by(() => {
		const out: { id: string; label: string }[] = [];
		for (const it of interfaces) {
			out.push({ id: it.id, label: `${it.name} (${it.kernelIface})` });
		}
		for (const c of config.connections) {
			out.push({ id: `conn:${c.id}`, label: `VPN: ${c.name}` });
		}
		for (const s of config.subscriptions) {
			out.push({ id: `sub:${s.id}`, label: `Подписка: ${s.name}` });
		}
		return out;
	});

	function initForm(g: RoutingGroup | null) {
		errMsg = '';
		saving = false;
		if (g) {
			name = g.name;
			mode = g.mode;
			members = [...g.members];
			fallbackDirect = Boolean(g.fallbackDirect);
		} else {
			name = '';
			mode = 'chain';
			members = [];
			fallbackDirect = false;
		}
		nextMember = availableTargets[0]?.id ?? '';
	}

	$effect(() => {
		if (open) {
			untrack(() => initForm(group));
		}
	});

	function addMember() {
		if (!nextMember || members.includes(nextMember)) return;
		members = [...members, nextMember];
	}

	function removeMember(idx: number) {
		members = members.filter((_, i) => i !== idx);
	}

	function moveMember(idx: number, delta: -1 | 1) {
		const targetIdx = idx + delta;
		if (targetIdx < 0 || targetIdx >= members.length) return;
		const copy = [...members];
		[copy[idx], copy[targetIdx]] = [copy[targetIdx], copy[idx]];
		members = copy;
	}

	async function handleSubmit(e: SubmitEvent) {
		e.preventDefault();
		if (saving) return;
		errMsg = '';
		if (!name.trim()) {
			errMsg = 'Укажите название группы или цепочки.';
			return;
		}
		if (mode === 'chain' && members.length < 2) {
			errMsg = 'Для цепочки (Multi-hop) добавьте минимум 2 выхода по порядку (например, VK TURN → VLESS).';
			return;
		}
		if (members.length === 0) {
			errMsg = 'Добавьте хотя бы один выход в список.';
			return;
		}

		saving = true;
		try {
			const payload: Omit<RoutingGroup, 'id'> = {
				name: name.trim(),
				mode,
				members,
				fallbackDirect: mode === 'chain' ? false : fallbackDirect
			};
			if (group) {
				await api.routingUpdateGroup(group.id, payload);
				app.notifySuccess('Группа обновлена');
			} else {
				await api.routingAddGroup(payload);
				app.notifySuccess('Группа создана');
			}
			open = false;
			await onSaved();
		} catch (err) {
			errMsg = getErrorMessage(err, 'Не удалось сохранить группу');
		} finally {
			saving = false;
		}
	}
</script>

<Modal bind:open title={isEdit ? 'Изменить группу / цепочку' : 'Новая группа или цепочка (Multi-hop)'}>
	<form class="kl-dialog-form" onsubmit={handleSubmit}>
		<div class="kl-dialog-body flex flex-col gap-4">
			{#if errMsg}
				<div class="kl-alert kl-alert-err" role="alert">{errMsg}</div>
			{/if}

			<FormSection title="Параметры группы">
				<FormField for="grpName" label="Название">
					<input
						id="grpName"
						class="kl-input"
						type="text"
						placeholder="Например: VK TURN → Нидерланды"
						bind:value={name}
						required
					/>
				</FormField>

				<FormField for="grpMode" label="Режим работы" hint={GROUP_MODE_HINT}>
					<select id="grpMode" class="kl-select" bind:value={mode}>
						<option value="chain">Цепочка (Multi-hop: узел 1 → узел 2)</option>
						<option value="failover">Резервный по порядку (Failover)</option>
						<option value="urltest">Автовыбор самого быстрого</option>
						<option value="selector">Выбор вручную</option>
					</select>
				</FormField>
			</FormSection>

			<FormSection title={mode === 'chain' ? 'Порядок узлов в цепочке' : 'Участники группы'}>
				{#if availableTargets.length === 0}
					<p class="text-[13px] text-muted">Сначала добавьте VPN-подключения или поднимите выход Keenloom.</p>
				{:else}
					<div class="flex items-center gap-2">
						<select class="kl-select flex-1" aria-label="Добавить выход в группу" bind:value={nextMember}>
							{#each availableTargets as opt (opt.id)}
								<option value={opt.id}>{opt.label}</option>
							{/each}
						</select>
						<button type="button" class="kl-btn kl-btn-sm" onclick={addMember}>Добавить</button>
					</div>
				{/if}

				{#if members.length > 0}
					<div class="flex flex-col gap-1.5 mt-2">
						{#each members as ref, idx (ref)}
							<div class="flex items-center justify-between gap-2 py-1.5 px-2.5 rounded border border-border text-[13px]">
								<span class="truncate">
									<span class="text-muted tabular mr-1.5">{idx + 1}.</span>
									{targetLabel(ref, config, interfaces)}
								</span>
								<div class="flex items-center gap-1 shrink-0">
									<button
										type="button"
										class="kl-icon-btn"
										aria-label="Выше"
										disabled={idx === 0}
										onclick={() => moveMember(idx, -1)}
									>
										↑
									</button>
									<button
										type="button"
										class="kl-icon-btn"
										aria-label="Ниже"
										disabled={idx === members.length - 1}
										onclick={() => moveMember(idx, 1)}
									>
										↓
									</button>
									<button
										type="button"
										class="kl-icon-btn"
										aria-label="Убрать"
										onclick={() => removeMember(idx)}
									>
										×
									</button>
								</div>
							</div>
						{/each}
					</div>
				{/if}

				{#if mode !== 'chain'}
					<label class="flex items-center gap-2 text-[13px] text-secondary cursor-pointer mt-2">
						<input type="checkbox" switch bind:checked={fallbackDirect} />
						<span>Разрешить прямое подключение, если выбранный маршрут недоступен</span>
					</label>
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
