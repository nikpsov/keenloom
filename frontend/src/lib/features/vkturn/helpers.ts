import { app } from '$lib/app.svelte';

/** Стандартные пресеты числа потоков (воркеров) для серверов, пользователей и клиентов VK TURN. */
export const WORKER_PRESETS = [9, 18, 27, 36] as const;

/**
 * Рекомендуемое число потоков по умолчанию (приходит с роутера в summary компонента vk-turn).
 */
export function archDefaultWorkers(): number {
	return app.getComponent('vk-turn')?.summary?.counts?.defaultWorkers ?? 27;
}

export function restartAction(enabled: boolean, coreReady: boolean, engine: string) {
	return {
		disabled: !enabled || !coreReady,
		title: !enabled ? 'Сначала включите переключатель в списке'
			: coreReady ? 'Перезапустить' : 'Установите ядро ' + engine.toUpperCase()
	};
}

/**
 * Проверяет, установлен ли бинарник протокольного ядра (`mrtt` или `qwdtt`) в компоненте `vk-turn`.
 */
export function isCoreInstalled(engine: string, role: 'server' | 'client'): boolean {
	const cores = app.getComponent('vk-turn')?.cores;
	if (!cores || cores.length === 0) return true;
	const found = cores.find((c) => c.engine === engine);
	return found?.roles?.find(r => r.role === role)?.installed ?? found?.installed ?? true;
}

export type QwdttServerMode = 'dual' | 'raw' | 'wg';
export type ServerDNSMode = 'auto' | 'custom' | 'passthrough';

export function normalizeQwdttMode(raw: unknown): QwdttServerMode {
	const m = String(raw ?? '').toLowerCase();
	if (m === 'wg') return 'wg';
	if (m === 'dual') return 'dual';
	return 'raw';
}

export function qwdttModeLabel(mode: QwdttServerMode): string {
	if (mode === 'dual') return 'RAW + WG';
	if (mode === 'wg') return 'WG';
	return 'RAW';
}

/**
 * Нормализует режим DNS сервера из конфига инстанса с поддержкой миграции старых конфигов,
 * где поле `dnsMode` отсутствовало, а кастомный DNS определялся по отличию `dns` от `8.8.8.8`.
 */
export function normalizeDNSMode(cfg: Record<string, unknown> | undefined): ServerDNSMode {
	const m = String(cfg?.dnsMode ?? '').toLowerCase();
	if (m === 'auto' || m === 'custom' || m === 'passthrough') return m;
	const dns = String(cfg?.dns ?? '').trim();
	if (dns && dns !== '8.8.8.8') return 'custom';
	return 'auto';
}

/**
 * Контракт сообщений от браузерного расширения `keenloom-login` через `window.postMessage`.
 * Запросы панели отправляются с `source: 'keenloom-panel'` и одноразовым `nonce`;
 * расширение отвечает с `source: 'keenloom-ext'` и тем же `nonce`.
 */
export type ExtensionMessage =
	| { source: 'keenloom-ext'; type: 'pong'; version?: string }
	| {
			source: 'keenloom-ext';
			type: 'result';
			nonce: string;
			error?: string;
			record?: Record<string, unknown>;
			token?: string;
			cookies?: string;
	  };

/**
 * Type guard для безопасного разбора `MessageEvent.data` от браузерного расширения без `any`.
 */
export function parseExtensionMessage(raw: unknown): ExtensionMessage | null {
	if (!raw || typeof raw !== 'object') return null;
	const obj = raw as Record<string, unknown>;
	if (obj.source !== 'keenloom-ext') return null;

	if (obj.type === 'pong') {
		return {
			source: 'keenloom-ext',
			type: 'pong',
			version: typeof obj.version === 'string' ? obj.version : undefined
		};
	}

	if (obj.type === 'result' && typeof obj.nonce === 'string') {
		return {
			source: 'keenloom-ext',
			type: 'result',
			nonce: obj.nonce,
			error: typeof obj.error === 'string' ? obj.error : undefined,
			record: obj.record && typeof obj.record === 'object' ? (obj.record as Record<string, unknown>) : undefined,
			token: typeof obj.token === 'string' ? obj.token : undefined,
			cookies: typeof obj.cookies === 'string' ? obj.cookies : undefined
		};
	}

	return null;
}
