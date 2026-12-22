export const SERVICE_ICONS = [
	'Ссылка',
	'Камера',
	'Диск',
	'Дом',
	'Сервер',
	'Принтер',
	'Облако',
	'Терминал'
] as const;

export type ServiceIconName = (typeof SERVICE_ICONS)[number];

export function resolveServiceIcon(icon?: string): ServiceIconName {
	return icon && (SERVICE_ICONS as readonly string[]).includes(icon)
		? (icon as ServiceIconName)
		: 'Ссылка';
}
