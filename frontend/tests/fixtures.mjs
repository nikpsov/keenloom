import { existsSync, statSync } from 'node:fs';
import { resolve, sep } from 'node:path';

const core = {
	engine: 'mrtt', installed: true, updateAvailable: false, arch: 'aarch64',
	version: '1.0', binaries: [], roles: ['client', 'server'].map(role => ({ role, installed: true, installedBytes: 1024 }))
};
export const components = ['vk-turn', 'hub', 'demo'].map(id => ({
	id, name: id === 'vk-turn' ? 'VK TURN' : id === 'hub' ? 'Хаб' : 'Тестовый модуль',
	description: 'Описание модуля', state: id === 'demo' ? 'not_installed' : 'active',
	installed: id !== 'demo', enabled: id !== 'demo', category: 'vpn', status: 'available',
	cores: id === 'vk-turn' ? [core] : id === 'demo' ? [{ ...core, installed: false, roles: [] }] : []
}));
export const instances = ['client', 'server'].map(role => ({
	id: role, name: role === 'server' ? 'Домашний сервер' : 'Домашний клиент с очень длинным названием для проверки переноса',
	role, engine: 'mrtt', enabled: false, ifaceMode: 'tun', authMode: 'vk_teams',
	config: { host: 'router.example', externalHost: 'router.example', subnet: '10.9.0.0/24' },
	runtime: { id: role, state: 'stopped' },
	users: role === 'client' ? [] : [{ id: 'guest', name: 'Гость', enabled: false, maxWorkers: 1 }]
}));
const responses = {
	'/api/auth/status': { authenticated: true, login: 'demo' },
	'/api/settings': {},
	'/api/system/info': { hostname: 'router', version: 'demo', osSupported: true, router: { model: 'Demo', release: '5.0', transportMode: 'http' }, uptimeSec: 300 },
	'/api/system/resources': { cpuCores: 2, routerCpuPct: 15, keenloomCpuPct: 2, memTotalMb: 128, memFreeMb: 64, memUsedMb: 64, keenloomRssMb: 8, keenloomRssPct: 6, processes: [] },
	'/api/system/snapshots': { snapshots: [], retention: 3 },
	'/api/system/logs': { lines: ['Запуск службы'] },
	'/api/system/backups/sections': { sections: [{ id: 'settings', label: 'Настройки', description: 'Параметры панели', hasData: true, fileCount: 1, sizeBytes: 512, hasSecrets: false }] },
	'/api/ndms/policies': { policies: [], wans: [] },
	'/api/components': components,
	'/api/components/refresh': components,
	'/api/modules/vk-turn/accounts': [{ id: 'test', label: 'Демонстрационный аккаунт', provider: 'vk', status: 'expired', createdAt: '2026-01-01' }],
	'/api/modules/vk-turn/instances': instances,
	'/api/modules/vk-turn/cores': [core],
	'/api/modules/hub/status': {
		role: 'hub', hasWireGuard: true, localSubnets: [],
		hub: { name: 'Домашний хаб', externalHost: 'router.example', hubSubnet: '10.0.0.0/24',
			controlPort: 56000, localSubnets: [], wgEnabled: true,
			nodes: [{ id: 'office', name: 'Офисный узел', enabled: true, transport: 'wg', tunnelIp: '10.0.0.2', profile: 'bidirectional', online: true,
				virtualSubnet: '10.100.3.0/24', virtualSourceBridge: 'Bridge0',
				subnetNames: { '192.168.1.0/24': 'Bridge0' }, approvedSubnets: ['192.168.2.0/24'],
				services: [{ name: 'Панель', port: 2222 }, { name: 'Камера', port: 8080, ip: '192.168.1.80' },
					{ name: 'Датчик', port: 80, ip: '192.168.2.7' }, { name: 'Архив', port: 80, ip: '192.168.9.4' }] }] }
	}
};

// Обслуживаем только локальную сборку и вымышленные ответы. Сети и роутер не нужны.
export async function isolate(page) {
	await page.route('**/*', route => {
		const url = new URL(route.request().url());
		if (!['panel.test', 'catalog.test'].includes(url.hostname)) return route.abort();
		if (url.pathname.startsWith('/api/')) {
			return route.fulfill({ json: responses[url.pathname] ?? [] });
		}
		const panel = url.hostname === 'panel.test';
		const root = resolve(panel ? 'build' : 'storybook-static');
		const file = resolve(root, '.' + url.pathname);
		if (file.startsWith(root + sep) && existsSync(file) && statSync(file).isFile())
			return route.fulfill({ path: file });
		if (panel && route.request().isNavigationRequest()) return route.fulfill({ path: resolve(root, 'index.html') });
		return route.abort();
	});
}
