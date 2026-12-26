import type { HubNodeProfile, HubWGASC } from '$lib/api';

/** Человекочитаемые названия режимов доступа узла Хаба. */
export const PROFILE_LABELS: Record<HubNodeProfile, string> = {
	admin_only: 'Только управление',
	hub_to_spoke: 'Только к узлу',
	bidirectional: 'Обмен сетями'
};

export function profileLabel(profile: string): string {
	return PROFILE_LABELS[profile as HubNodeProfile] ?? profile;
}

export const PROFILE_TIP =
	'• Только управление — доступ к keenloom, Keenetic, SSH и Telnet, домашние сети изолированы.\n• Только к узлу — доступ к домашней сети узла со стороны хаба.\n• Обмен сетями — двусторонний доступ между домашними сетями.';

export const ROUTE_MODE_TIP =
	'• Напрямую — подключение к внешнему адресу хаба.\n• Через туннель — подключение поверх активного туннеля (VK TURN или другого туннеля Keenetic), если оператор блокирует WireGuard.';

export const VIA_TARGET_TIP =
	'• На роутер-хаб — выберите, если сервер туннеля работает на том же роутере, что и хаб.\n• На другой сервер / VPS — если туннель ведёт на сторонний VPS, а хаб находится дома.\n• Другой IP — если сервер туннеля работает на отдельном устройстве в сети хаба.';

export interface AscFieldDef {
	key: keyof HubWGASC;
	label: string;
	min: number;
	max: number;
}

/**
 * Поля параметров обфускации AmneziaWG 1.0 (ASC), сгруппированные по 3 логическим строкам:
 * 1) Jc, Jmin, Jmax (3 в ряд)
 * 2) S1, S2 (2 в ряд)
 * 3) H1..H4 (4 в ряд на десктопе, сетка 2×2 на мобильных)
 */
export const ASC_FIELD_ROWS: ReadonlyArray<{ gridClass: string; fields: ReadonlyArray<AscFieldDef> }> = [
	{
		gridClass: 'grid-cols-3',
		fields: [
			{ key: 'jc', label: 'Jc', min: 1, max: 128 },
			{ key: 'jmin', label: 'Jmin', min: 1, max: 1280 },
			{ key: 'jmax', label: 'Jmax', min: 1, max: 1280 }
		]
	},
	{
		gridClass: 'grid-cols-2',
		fields: [
			{ key: 's1', label: 'S1', min: 0, max: 1132 },
			{ key: 's2', label: 'S2', min: 0, max: 1188 }
		]
	},
	{
		gridClass: 'grid-cols-2 sm:grid-cols-4',
		fields: [
			{ key: 'h1', label: 'H1', min: 5, max: 2147483647 },
			{ key: 'h2', label: 'H2', min: 5, max: 2147483647 },
			{ key: 'h3', label: 'H3', min: 5, max: 2147483647 },
			{ key: 'h4', label: 'H4', min: 5, max: 2147483647 }
		]
	}
];

/** Проверяет, задан ли непустой набор параметров обфускации AmneziaWG (ASC). */
export function isAscActive(asc?: HubWGASC | null): boolean {
	return Boolean(asc && (asc.jc || asc.s1 || asc.h1));
}

function randIntRange(min: number, max: number): number {
	const span = max - min + 1;
	const buf = new Uint32Array(1);
	crypto.getRandomValues(buf);
	return min + (buf[0] % span);
}

/**
 * Генерирует криптографически случайный валидный набор параметров AmneziaWG 1.0 (ASC)
 * с соблюдением инвариантов протокола (`S1 + 56 !== S2`, уникальные `H1..H4`).
 */
export function generateClientASC(): HubWGASC {
	const jc = randIntRange(3, 6);
	const jmin = randIntRange(40, 55);
	const jmax = randIntRange(70, 110);
	const s1 = randIntRange(15, 120);
	let s2 = randIntRange(15, 120);
	while (s1 + 56 === s2) {
		s2 = randIntRange(15, 120);
	}
	const used = new Set<number>();
	const nextH = () => {
		let h = randIntRange(5, 2147483647);
		while (used.has(h)) h = randIntRange(5, 2147483647);
		used.add(h);
		return h;
	};
	return { jc, jmin, jmax, s1, s2, h1: nextH(), h2: nextH(), h3: nextH(), h4: nextH() };
}

/**
 * Валидирует параметры AmneziaWG 1.0 (ASC) перед отправкой на роутер.
 * Возвращает текст ошибки или `null`, если параметры корректны.
 */
export function validateASC(a: HubWGASC): string | null {
	const jc = a.jc ?? -1;
	const jmin = a.jmin ?? -1;
	const jmax = a.jmax ?? -1;
	const s1 = a.s1 ?? -1;
	const s2 = a.s2 ?? -1;
	const hs = [a.h1 ?? -1, a.h2 ?? -1, a.h3 ?? -1, a.h4 ?? -1];
	if (!Number.isInteger(jc) || jc < 1 || jc > 128) return 'ASC: Jc должен быть от 1 до 128';
	if (!Number.isInteger(jmin) || jmin < 1 || !Number.isInteger(jmax) || jmax < jmin || jmax > 1280) {
		return 'ASC: Jmin должен быть ≥ 1, Jmax ≥ Jmin (до 1280)';
	}
	if (!Number.isInteger(s1) || s1 < 0 || !Number.isInteger(s2) || s2 < 0 || s1 + 56 === s2) {
		return 'ASC: S1 и S2 должны быть ≥ 0 и S1 + 56 ≠ S2';
	}
	if (hs.some((h) => !Number.isInteger(h) || h < 5 || h > 2147483647)) {
		return 'ASC: H1..H4 должны быть целыми числами от 5 до 2147483647';
	}
	if (new Set(hs).size !== 4) {
		return 'ASC: H1, H2, H3 и H4 должны быть уникальными';
	}
	return null;
}

export function toggleSubnet(list: string[], cidr: string): string[] {
	return list.includes(cidr) ? list.filter((c) => c !== cidr) : [...list, cidr];
}
