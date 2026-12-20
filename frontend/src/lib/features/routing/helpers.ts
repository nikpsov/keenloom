import type {
	RoutingConfig,
	RoutingDevice,
	RoutingInterfaceTarget,
	RoutingPolicy,
	RoutingPreset,
	RoutingRule,
	RoutingSegment,
	RoutingSubInfo
} from '$lib/api';
import { formatBytes } from '$lib/utils/format';

export const SCOPE_HINT =
	'Все устройства — правило работает для всей домашней сети. Конкретные устройства — только для выбранных телефонов, ТВ или ПК. Политики Keenetic — для устройств из выбранного профиля подключений роутера. Сегменты сети — для выбранной сети (например, Гостевой Wi-Fi).';

export const SUB_MODE_HINT =
	'Вручную — вы сами выбираете активный сервер из списка. Автовыбор быстрого — роутер автоматически выбирает сервер с наименьшей задержкой. Резервный по порядку — использует первый доступный сервер и переключается на следующий при сбое.';

export const DNS_MODE_HINT =
	'Системный DNS роутера — обычные сайты работают через настройки DNS самого Keenetic (включая DoT/DoH и локальные имена). Свой DNS-сервер — отправлять обычные запросы на указанный DoH, DoT или IP-адрес.';

export const GROUP_MODE_HINT =
	'Цепочка (Multi-hop) — трафик идёт последовательно через все узлы списка (например, туннель VK TURN → зарубежный VPN). Автовыбор быстрого — роутер выбирает узел с минимальной задержкой. Резервный по порядку — использует первый доступный выход и переключается на запасной при сбое. Выбор вручную — ручное переключение выхода.';

export function targetLabel(
	target: string,
	cfg: RoutingConfig,
	interfaces: RoutingInterfaceTarget[]
): string {
	if (target === 'direct') return 'Напрямую (исключение)';
	if (target === 'block') return 'Заблокировать';
	if (target.startsWith('sub:')) {
		const id = target.slice(4);
		const s = cfg.subscriptions.find((x) => x.id === id);
		return s ? `Подписка: ${s.name}` : 'Удалённая подписка';
	}
	if (target.startsWith('conn:')) {
		const id = target.slice(5);
		const c = cfg.connections.find((x) => x.id === id);
		return c ? c.name : 'Удалённое подключение';
	}
	if (target.startsWith('group:')) {
		const id = target.slice(6);
		const g = cfg.groups.find((x) => x.id === id);
		return g ? `Группа: ${g.name}` : 'Удалённая группа';
	}
	const it = interfaces.find((x) => x.id === target);
	if (it) return it.name;
	return target;
}

export function deviceLabel(dev: RoutingDevice, devices: RoutingDevice[]): string {
	return devices.some((other) => other.mac !== dev.mac && other.name === dev.name)
		? dev.name + ' · ' + (dev.ip || dev.mac.slice(-8))
		: dev.name;
}

export function scopeLabel(
	rule: RoutingRule,
	devices: RoutingDevice[],
	policies: RoutingPolicy[],
	segments: RoutingSegment[]
): string {
	const sc = rule.scope;
	if (!sc || sc.kind === 'all') return 'Все устройства';
	if (sc.kind === 'devices') {
		const macs = sc.deviceMacs ?? [];
		if (macs.length === 0) return 'Устройства не выбраны';
		const names = macs.map((m) => {
			const dev = devices.find((d) => d.mac === m);
			return dev ? deviceLabel(dev, devices) : m;
		});
		return names.length <= 2 ? names.join(', ') : `${names.slice(0, 2).join(', ')} и ещё ${names.length - 2}`;
	}
	if (sc.kind === 'policies') {
		const ids = sc.policyIds ?? [];
		if (ids.length === 0) return 'Политики не выбраны';
		const names = ids.map((id) => policies.find((p) => p.id === id)?.description || id);
		return `Политика: ${names.join(', ')}`;
	}
	if (sc.kind === 'segments') {
		const ids = sc.segments ?? [];
		if (ids.length === 0) return 'Сегменты не выбраны';
		const names = ids.map((id) => segments.find((s) => s.id === id)?.description || id);
		return `Сегмент: ${names.join(', ')}`;
	}
	return 'Все устройства';
}

export function matchLabel(rule: RoutingRule, presets: RoutingPreset[]): string {
	if (rule.match.kind === 'all') return 'Весь трафик';
	const parts: string[] = [];
	const presetNames = (rule.match.presets ?? []).map(
		(id) => presets.find((p) => p.id === id)?.name || id
	);
	if (presetNames.length > 0) {
		parts.push(
			presetNames.length <= 3
				? presetNames.join(', ')
				: `${presetNames.slice(0, 3).join(', ')} +${presetNames.length - 3}`
		);
	}
	const entriesCount = (rule.match.entries ?? []).length;
	if (entriesCount > 0) {
		parts.push(`свои адреса (${entriesCount})`);
	}
	const geoTags = rule.match.geoTags ?? [];
	if (geoTags.length > 0) {
		const preview = geoTags.slice(0, 3).map((g) => `${g.kind}:${g.tag}`).join(', ');
		parts.push(geoTags.length <= 3 ? `Geo (${preview})` : `Geo (${preview} +${geoTags.length - 3})`);
	}
	const listsCount = (rule.match.remoteLists ?? []).length;
	if (listsCount > 0) {
		parts.push(`списки по URL (${listsCount})`);
	}
	return parts.length > 0 ? parts.join(' · ') : 'Список пуст';
}

export function ruleAppliesToDevice(rule: RoutingRule, dev: RoutingDevice): boolean {
	const sc = rule.scope;
	if (!sc || sc.kind === 'all') return true;
	if (sc.kind === 'devices') return (sc.deviceMacs ?? []).includes(dev.mac);
	if (sc.kind === 'policies') return Boolean(dev.policyId && (sc.policyIds ?? []).includes(dev.policyId));
	if (sc.kind === 'segments') return Boolean(dev.interface && (sc.segments ?? []).includes(dev.interface));
	return false;
}

export function formatSubQuota(info?: RoutingSubInfo): string {
	if (!info) return '';
	const used = (info.upload || 0) + (info.download || 0);
	const parts: string[] = [];
	if (info.total > 0) {
		parts.push(`${formatBytes(used)} / ${formatBytes(info.total)}`);
	} else if (used > 0) {
		parts.push(`использовано ${formatBytes(used)}`);
	}
	if (info.expire > 0) {
		const dt = new Date(info.expire * 1000);
		if (!Number.isNaN(dt.getTime())) {
			parts.push(`до ${dt.toLocaleDateString('ru-RU')}`);
		}
	}
	return parts.join(' · ');
}
