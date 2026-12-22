import type { HubNodeView, NodeService } from '$lib/api';

export function detectedModel(n: {
	modelOverride?: string;
	meta?: { model?: string; displayModel?: string };
}): string {
	if (n.modelOverride?.trim()) return n.modelOverride.trim();
	const code = n.meta?.model?.trim();
	const name = n.meta?.displayModel?.trim();
	return name && code && !name.includes(code) ? `${name} (${code})` : name || code || '';
}

export function ipv4(value: string) {
	const parts = value.split('.');
	if (parts.length !== 4 || parts.some(p => !/^(0|[1-9]\d{0,2})$/.test(p) || Number(p) > 255)) return null;
	return parts.reduce((v, p) => v * 256 + Number(p), 0);
}

function network(cidr: string) {
	const [address, bits] = cidr.split('/');
	const base = ipv4(address);
	if (base === null || !/^\d+$/.test(bits) || +bits < 1 || +bits > 32) return null;
	const size = 2 ** (32 - +bits);
	return { base: base - base % size, size };
}

export function virtualSource(node: HubNodeView) {
	if (!node.virtualSubnet || !node.virtualSourceBridge) return;
	const sources = Object.entries(node.subnetNames ?? {}).filter(([, name]) => name === node.virtualSourceBridge);
	return sources.length === 1 ? sources[0][0] : undefined;
}

export function serviceLink(node: HubNodeView, service: NodeService) {
	const target = service.target?.trim();
	if (target) {
		// Only commands with arguments can be copied.
		if (/^(https?|ssh|sftp|rdp|vnc):\/\/[^\s\\]+$/i.test(target) && URL.canParse(target)) {
			const url = new URL(target);
			if (url.hostname && !url.password) return { href: url.href };
		}
		if (/^[\w.-]+\s+\S/.test(target) && !/\.(lnk|cmd|bat|exe)$/i.test(target)) return { copy: target };
		return { error: 'Укажите ссылку или команду с аргументами. Пути к файлам не поддерживаются.' };
	}
	let host = node.tunnelIp;
	const ip = service.ip?.trim();
	if (ip) {
		const value = ipv4(ip);
		if (value === null) return { error: 'Введите IP устройства, например 192.168.1.80' };
		if (node.profile !== 'bidirectional' && node.profile !== 'hub_to_spoke')
			return { error: 'Для доступа к устройству выберите «Только к узлу» или «Обмен сетями».' };
		const source = network(virtualSource(node) ?? '');
		if (source && value >= source.base && value < source.base + source.size) {
			const target = network(node.virtualSubnet ?? '');
			if (!target || target.size !== source.size) return { error: 'Проверьте размер виртуальной сети.' };
			const mapped = target.base + (value - source.base);
			host = [24, 16, 8, 0].map(shift => (mapped >>> shift) & 255).join('.');
		} else {
			const approved = node.approvedSubnets?.some(cidr => {
				const range = network(cidr);
				return range && value >= range.base && value < range.base + range.size;
			});
			if (!approved || (node.virtualSubnet && !source))
				return { error: 'Проверьте IP и доступные сети узла.' };
			host = ip;
		}
	}
	if (ipv4(host) === null || !Number.isInteger(service.port) || service.port < 1 || service.port > 65535)
		return { error: 'Проверьте адрес узла и порт сервиса.' };
	return { href: `http://${host}:${service.port}` };
}
