import type { IconName } from '$lib/components/ui/Icon.svelte';

// Decorative hints only. Names never affect the action or network settings.
export function siteIcon(name: string): IconName {
	if (/дач|сад|коттедж/i.test(name)) return 'tree';
	if (/офис|филиал|работ|магазин/i.test(name)) return 'office';
	if (/гараж|склад|мастерск|цех/i.test(name)) return 'garage';
	if (/дом|родител|квартир/i.test(name)) return 'home';
	return 'router';
}

export function linkIcon(name: string): IconName {
	if (/камер|домофон|camera|видео/i.test(name)) return 'camera';
	if (/архив|хранилищ|сервер|nas|файл/i.test(name)) return 'storage';
	if (/роутер|router/i.test(name)) return 'router';
	return 'grid';
}
