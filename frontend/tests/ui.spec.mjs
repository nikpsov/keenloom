import { test, expect } from '@playwright/test';
import { readFileSync } from 'node:fs';
import { isolate } from './fixtures.mjs';
import { checkRecording } from './recording.mjs';
import { checkBackground } from './background.mjs';

const stories = Object.keys(JSON.parse(readFileSync('storybook-static/index.json', 'utf8')).entries);
const errors = new WeakMap();
test.beforeEach(async ({ page }) => {
	errors.set(page, []);
	page.on('pageerror', error => errors.get(page).push(error.message));
	await isolate(page);
});
test.afterEach(({ page }) => expect(errors.get(page)).toEqual([]));

test('Фоновые события объединяются при возвращении во вкладку', async ({ page }) => {
	await checkBackground(page);
});

test('Очистка лога сервера сохраняется после закрытия окна', async ({ page }) => {
	let lines = ['Старая строка'];
	await page.route('**/instances/server/logs*', route => {
		if (route.request().method() === 'DELETE') {
			lines = [];
			return route.fulfill({ json: { success: true } });
		}
		return route.fulfill({ json: { lines } });
	});
	await page.goto('http://panel.test/vk-turn/servers');
	const open = page.getByRole('button', { name: /^Лог(и Домашний сервер)?$/ }).first();
	await open.click();
	await expect(page.getByText('Старая строка')).toBeVisible();
	await page.getByRole('button', { name: 'Очистить', exact: true }).click();
	await expect(page.getByText(/Лог пока пуст/)).toBeVisible();
	await page.keyboard.press('Escape');
	await open.click();
	await expect(page.getByText(/Лог пока пуст/)).toBeVisible();
	expect(lines).toEqual([]);
});

async function openStory(page, id, theme) {
	await page.goto('http://catalog.test/iframe.html?viewMode=story&id=' + id + '&globals=theme:' + theme);
	await expect(page.locator('#storybook-root')).toBeVisible();
	await expect(page.locator('html')).toHaveCSS('color-scheme', theme);
}

async function checkWidth(page) {
	const overflow = await page.evaluate(() => [document.documentElement, ...document.querySelectorAll('dialog[open]')]
		.filter(el => el.scrollWidth > el.clientWidth + 1).map(el => el.tagName));
	expect(overflow).toEqual([]);
}

test('Затемнение вкладок соответствует скрытому содержимому', async ({ page }) => {
	await page.setViewportSize({ width: 390, height: 820 });
	await page.goto('http://panel.test/settings');
	const tabs = page.locator('.kl-tablist');
	await expect(tabs).toBeVisible();
	const fades = () => tabs.evaluate(el => {
		const css = getComputedStyle(el);
		return ['--fade-start', '--fade-end'].map(name => parseFloat(css.getPropertyValue(name)) > 0);
	});
	await expect.poll(fades).toEqual([false, true]);
	// Без привязки к ближайшей вкладке можно остановиться ровно посередине.
	await tabs.evaluate(el => {
		el.style.scrollSnapType = 'none';
		el.scrollLeft = (el.scrollWidth - el.clientWidth) / 2;
	});
	await expect.poll(fades).toEqual([true, true]);
	await tabs.evaluate(el => { el.scrollLeft = el.scrollWidth; });
	await expect.poll(fades).toEqual([true, false]);
	await tabs.evaluate(el => { el.scrollLeft = 0; });
	await expect.poll(fades).toEqual([false, true]);
	await page.setViewportSize({ width: 1440, height: 820 });
	await expect.poll(fades).toEqual([false, false]);
});

test('Действия по обе стороны порогов панели и бокового меню', async ({ page }) => {
	await page.goto('http://panel.test/vk-turn/clients');
	for (const width of [960, 961, 1363, 1364]) {
		await page.setViewportSize({ width, height: 820 });
		const menu = page.locator('.kl-entity-row summary:visible');
		await expect(menu).toHaveCount(1);
		await expect(menu).toBeInViewport({ ratio: 1 });
		await menu.click();
		await expect(page.locator('.kl-more-menu-item:visible')).toBeInViewport();
		await page.keyboard.press('Escape');
	}
});

for (const width of [390, 768, 1440]) for (const theme of ['light', 'dark']) {
	const key = width + '-' + theme;
	test.describe(key, () => {
		test.use({ viewport: { width, height: 820 }, colorScheme: theme });
		test('Диагностика по запросу', async ({ page }) => {
			await checkRecording(page);
			await checkWidth(page);
		});
		test('Сервисы узла и адреса устройств', async ({ page }) => {
			await page.goto('http://panel.test/hub');
			await page.locator('.kl-acc-bar').first().click();
			const menu = page.locator('summary[aria-label^="Дополнительные сервисы"]:visible');
			await expect(menu.locator('svg')).toHaveCSS('width', '16px');
			await menu.click();
			for (const [name, url] of [['Панель', '10.0.0.2:2222'], ['Камера', '10.100.3.80:8080'], ['Датчик', '192.168.2.7:80']]) {
				const link = page.getByRole('menuitem', { name: new RegExp(name) });
				await expect(link).toHaveAttribute('href', 'http://' + url);
				await expect(link).toBeInViewport();
			}
			await expect(page.getByRole('menuitem', { name: /Архив/ })).toBeDisabled();
			await checkWidth(page);
			await page.keyboard.press('Escape');
			await expect(menu).toBeFocused();
			await page.getByRole('button', { name: 'Изменить Офисный узел' }).click();
			await page.locator('#hubNodeVS').fill('10.100.7.0/24');
			await page.getByRole('tab', { name: 'Общее' }).press('ArrowRight');
			await expect(page.getByRole('tab', { name: /Ссылки/ })).toBeFocused();
			await expect(page.getByPlaceholder('Имя ссылки').filter({ visible: true })).toHaveCount(0);
			await expect(page.getByText('http://10.100.7.80:8080')).toBeVisible();
			await page.getByText('+ Добавить ссылку').click();
			const field = page.getByPlaceholder('Имя ссылки').filter({ visible: true });
			await expect(field).toBeFocused();
			await page.getByRole('tab', { name: 'Общее' }).click();
			await page.getByRole('button', { name: 'Сохранить', exact: true }).click();
			await expect(field).toBeFocused();
			await checkWidth(page);
			await page.getByRole('button', { name: 'Отмена' }).click();
			await expect(page.locator('dialog[open]')).toHaveCount(0);
		});

		test('Панель и настройки', async ({ page }) => {
			for (const [path, text] of [
				['/', 'Обзор системы'], ['/hub', 'Офисный узел'],
				['/vk-turn/clients', 'Домашний клиент'], ['/vk-turn/servers', 'Домашний сервер'],
				['/vk-turn/accounts', 'Демонстрационный аккаунт']
			]) {
				await page.goto('http://panel.test' + path);
				if (path === '/hub') await page.locator('.kl-acc-bar').first().click();
				await expect(page.getByText(text).first()).toBeVisible();
				await checkWidth(page);
				if (path === '/vk-turn/clients' || path === '/vk-turn/servers') {
					await page.locator('summary[aria-label^="Ещё действия"]:visible').first().click();
					await expect(page.locator('.kl-more-menu-item:visible').first()).toContainText('Удалить');
					await page.keyboard.press('Escape');
					if (path === '/vk-turn/servers') {
						await page.locator('.kl-acc-bar').first().click();
						await expect(page.getByText('Гость', { exact: true }).first()).toBeVisible();
						await page.locator('summary[aria-label="Ещё действия Гость"]:visible').click();
						await expect(page.getByText('Перевыпустить ключ').filter({ visible: true })).toBeVisible();
					}
				}
			}
			await page.goto('http://panel.test/settings');
			for (const id of ['general', 'components', 'updates', 'backups', 'access', 'system']) {
				await page.locator('#set-tab-' + id).click();
				await expect(page.locator('#set-panel-' + id)).toBeVisible();
				await checkWidth(page);
				if (id === 'components') {
					await page.locator('summary[aria-label="Действия с компонентом VK TURN"]').click();
					await page.getByText('Управление ядрами', { exact: true }).click();
					await expect(page.locator('dialog[open]')).toBeVisible();
					await checkWidth(page);
					await page.keyboard.press('Escape');
					await page.getByRole('button', { name: 'Установить', exact: true }).click();
					await expect(page.getByText('Выберите ядра для установки')).toBeVisible();
					await checkWidth(page);
				}
				if (id === 'backups') {
					for (const name of ['Создать', 'Восстановить']) {
						await page.getByRole('button', { name, exact: true }).click();
						await expect(page.locator('dialog[open]')).toBeVisible();
						await checkWidth(page);
						await page.keyboard.press('Escape');
						await expect(page.locator('dialog[open]')).toHaveCount(0);
					}
				}
			}
		});

		test('Вход и ошибка загрузки бэкапа', async ({ page }) => {
			await page.route('**/api/auth/status', route => route.fulfill({ json: { authenticated: false } }), { times: 1 });
			await page.goto('http://panel.test/');
			await expect(page.getByLabel('Логин роутера')).toBeVisible();
			await checkWidth(page);
			await page.route('**/api/system/backups/sections', route => route.fulfill({
				status: 503, json: { error: 'Разделы временно недоступны' }
			}));
			await page.goto('http://panel.test/settings?tab=backups');
			await page.getByRole('button', { name: 'Создать', exact: true }).click();
			await expect(page.locator('dialog[open]')).toContainText('Разделы временно недоступны');
		});

		test('Формы и эталоны', async ({ page }) => {
			for (const id of ['hub', 'edit', 'fields']) {
				await openStory(page, 'keenloom-ui--' + id, theme);
				const input = page.locator('#' + { hub: 'hubFormHost', edit: 'cliName', fields: 'host' }[id]);
				await expect(input).toBeVisible();
				if (id === 'hub') {
					expect(await input.evaluate(el => {
						const ctx = document.createElement('canvas').getContext('2d');
						const css = getComputedStyle(el, '::placeholder');
						ctx.font = [css.fontWeight, css.fontSize, css.fontFamily].join(' ');
						const padding = parseFloat(getComputedStyle(el).paddingInlineStart) + parseFloat(getComputedStyle(el).paddingInlineEnd);
						return ctx.measureText(el.placeholder).width + padding <= el.clientWidth;
					})).toBe(true);
				}
				await checkWidth(page);
				await expect(page).toHaveScreenshot(key + '-' + id + '.png');
				await page.locator('label[for="' + await input.getAttribute('id') + '"]').click();
				await expect(input).toBeFocused();
				if (id === 'edit') {
					const toggle = page.getByLabel('Показывать в Keenetic');
					await toggle.uncheck();
					await expect(page.locator('dialog[open]')).toContainText('Туннель скрыт');
				}
				if (id !== 'fields') {
					await page.keyboard.press('Escape');
					await expect(page.locator('dialog[open]')).toHaveCount(0);
				}
			}
		});

		test('Каталог', async ({ page }) => {
			for (const id of stories) {
				await test.step(id, async () => {
					await openStory(page, id, theme);
					await checkWidth(page);
					if (id === 'keenloom-ui--buttons') {
						const primary = page.locator('.kl-btn-primary');
						for (const hover of [false, true]) {
							if (hover) await primary.hover();
							await primary.evaluate(el => Promise.all(el.getAnimations().map(anim => anim.finished)));
							await expect(primary).toHaveCSS('color', 'rgb(255, 255, 255)');
							if (theme === 'dark') continue;
							const ratio = await primary.evaluate(el => {
								function luminance(color) {
									const [r, g, b] = color.match(/\d+/g).map(Number).map(n => n / 255)
										.map(x => x <= 0.04045 ? x / 12.92 : ((x + 0.055) / 1.055) ** 2.4);
									return 0.2126 * r + 0.7152 * g + 0.0722 * b;
								}
								const style = getComputedStyle(el);
								const a = luminance(style.color), b = luminance(style.backgroundColor);
								return (Math.max(a, b) + 0.05) / (Math.min(a, b) + 0.05);
							});
							expect(ratio).toBeGreaterThanOrEqual(4.5);
						}
					}
					if (['panel--node', 'panel--user', 'panel--spoke', 'panel--server', 'keenloom-ui--edit', 'keenloom-ui--hub'].includes(id)) {
						await expect(page.locator('dialog[open]')).toBeVisible();
						for (const tab of await page.getByRole('tab').all()) {
							await tab.click();
							await expect(tab).toHaveAttribute('aria-selected', 'true');
							await checkWidth(page);
						}
						const unbound = await page.locator('dialog[open] label[for]').evaluateAll(labels =>
							labels.filter(label => !label.control).map(label => label.htmlFor));
						expect(unbound).toEqual([]);
					}
					if (id === 'panel--confirm') {
						await page.getByRole('button', { name: 'Удалить' }).click();
						await page.keyboard.press('Escape');
						await expect(page.locator('#storybook-root')).toContainText('Отменено');
					}
				});
			}
		});
	});
}

test('Маршрутизация: вкладки, модалки, диагностика и мобильная раскладка', async ({ page }) => {
	const routingState = {
		status: {
			enabled: true,
			state: 'running',
			captureMode: 'hybrid',
			activeCore: 'sing-box',
			activeCoreVersion: '1.14.4-lx.37-kl1',
			recommendedCore: 'sing-box',
			routerMemMb: 256,
			dnsActive: true,
			firewallActive: true
		},
		config: {
			enabled: true,
			corePreference: 'auto',
			settings: {
				dnsMode: 'router',
				segments: ['Bridge0'],
				dropAaaa: true,
				excludeNtp: true
			},
			connections: [
				{ id: 'c1', name: 'Германия VLESS', kind: 'link', protocol: 'vless', server: 'de.example', serverPort: 443 }
			],
			subscriptions: [
				{
					id: 's1',
					name: 'Основная подписка',
					url: 'https://sub.example/list',
					mode: 'manual',
					activeServerId: 'srv1',
					servers: [{ id: 'srv1', name: 'Нидерланды 1', protocol: 'vless', server: 'nl.example', serverPort: 443 }]
				}
			],
			groups: [
				{ id: 'g1', name: 'VK TURN → Германия', mode: 'chain', members: ['exit:vk1', 'conn:c1'] }
			],
			rules: [
				{
					id: 'r1',
					name: 'YouTube через подписку',
					enabled: true,
					scope: { kind: 'all' },
					match: { kind: 'list', presets: ['youtube'] },
					target: 'sub:s1'
				}
			]
		},
		presets: [
			{ id: 'youtube', name: 'YouTube', description: 'Видео и превью', category: 'media' },
			{ id: 'ai', name: 'AI-сервисы', description: 'ChatGPT и др.', category: 'ai' }
		],
		snapshot: {
			devices: [{ mac: 'aa:bb:cc:dd:ee:01', ip: '192.168.1.50', name: 'Телефон', active: true, registered: true }],
			policies: [{ id: 'Policy0', description: 'ТВ', markHex: '0xffffaaa' }],
			segments: [{ id: 'Bridge0', description: 'Домашняя сеть', kernelIface: 'br0', cidr: '192.168.1.0/24' }],
			interfaces: [{ id: 'exit:vk1', kind: 'exit', name: 'VK TURN NL', kernelIface: 'opkgtun5', available: true }]
		}
	};

	await page.route('**/api/components', route => route.fulfill({
		json: [{
			id: 'routing', name: 'Маршрутизация', description: 'Маршрутизация трафика',
			state: 'active', installed: true, enabled: true, category: 'routing', status: 'beta',
			nav: { group: 'routing', order: 10, label: 'Маршрутизация', href: '/routing', icon: 'route', matchPrefixes: ['/routing'] }
		}]
	}));
	await page.route('**/api/modules/routing/state', route => route.fulfill({ json: routingState }));
	await page.route('**/api/modules/routing/geodata/tags', route => route.fulfill({
		json: { geosite: [{ tag: 'youtube', count: 25 }], geoip: [{ tag: 'ru', count: 100 }] }
	}));
	await page.route('**/api/modules/routing/connections/live', route => route.fulfill({
		json: {
			connections: [{
				id: 'lc1', network: 'tcp', sourceIp: '192.168.1.50', host: 'youtube.com',
				destIp: '198.18.0.5', destPort: '443', rule: 'rule_set', chains: ['sub-s1'], upload: 1024, download: 4096, start: ''
			}]
		}
	}));
	await page.route('**/api/modules/routing/diagnose', route => route.fulfill({
		json: {
			input: 'youtube.com', normalizedHost: 'youtube.com', isIp: false,
			matchedRule: { id: 'r1', name: 'YouTube через подписку', priority: 1, reason: 'совпал с пресетом «YouTube»' },
			target: 'sub:s1', targetLabel: 'Подписка: Основная подписка', bypassKernel: false,
			explanation: 'Трафик направляется через «Подписка: Основная подписка».', delayMs: 42
		}
	}));

	await page.route('**/api/modules/routing/requests', route => route.fulfill({
		contentType: 'text/event-stream', body: 'data: "dns: exchanged A review.example"\n\n'
	}));
	let submitted;
	await page.route('**/api/modules/routing/rules', route => {
		submitted = route.request().postDataJSON();
		return route.fulfill({ json: { ...routingState, rule: submitted } });
	});
	for (const theme of ['light', 'dark']) for (const width of [1440, 768, 390]) {
		await page.emulateMedia({ colorScheme: theme });
		await page.setViewportSize({ width, height: 860 });
		await page.goto('http://panel.test/routing');
		await expect(page.getByRole('heading', { name: 'Маршрутизация' })).toBeVisible();
		await expect(page.getByText('YouTube через подписку')).toBeVisible();
		await checkWidth(page);

		// Проверка модалки добавления правила и связей label[for]
		await page.getByRole('button', { name: 'Добавить правило' }).click();
		await expect(page.locator('dialog[open]')).toBeVisible();
		const unboundRule = await page.locator('dialog[open] label[for]').evaluateAll(labels =>
			labels.filter(label => !label.control).map(label => label.htmlFor));
		expect(unboundRule).toEqual([]);
		await expect(page.locator('#ruleTarget')).toBeInViewport();
		await expect(page.locator('#ruleEntries')).toBeHidden();
		await page.getByRole('button', { name: 'YouTube', exact: true }).click();
		await page.getByRole('button', { name: 'Создать правило' }).click();
		await expect(page.getByRole('alert').filter({ hasText: 'Выберите, куда' })).toBeVisible();
		await page.locator('#ruleTarget').selectOption('sub:s1');
		submitted = undefined;
		await page.getByRole('button', { name: 'Создать правило' }).click();
		await expect.poll(() => submitted).toMatchObject({ target: 'sub:s1', match: { kind: 'list', presets: ['youtube'] } });
		await expect(page.locator('dialog[open]')).toHaveCount(0);
		await page.getByRole('button', { name: 'Добавить правило' }).click();
		await checkWidth(page);
		await page.keyboard.press('Escape');

		// Проверка опасного удаления в MoreMenu + отмена по Escape
		await page.locator('summary[aria-label="Ещё действия для правила YouTube через подписку"]').click();
		await page.locator('.kl-more-menu[open] button', { hasText: 'Удалить' }).click();
		await expect(page.getByText('Удалить правило «YouTube через подписку»?')).toBeVisible();
		await page.keyboard.press('Escape');

		// Вкладка «Подключения» и модалка Multi-hop
		await page.getByRole('tab', { name: /Подключения/ }).click();
		await expect(page.getByRole('tabpanel', { name: /Подключения/ }).getByText('VK TURN → Германия')).toBeVisible();
		await checkWidth(page);
		await page.locator('summary[aria-label="Добавить подключение"]').click();
		await page.getByRole('button', { name: 'Группа или цепочка' }).click();
		await expect(page.locator('dialog[open]')).toBeVisible();
		await page.keyboard.press('Escape');

		// Вкладка «Настройки» и диагностика «Проверить сайт»
		await page.getByRole('tab', { name: 'Настройки' }).click();
		await checkWidth(page);
		await page.locator('summary').filter({hasText: 'Обновление подписок'}).click();
		await page.locator('#routingUpdates').selectOption('conn:c1');
		await page.locator('#routingInterval').selectOption({label: 'Каждые 6 часов'});
		await expect(page.getByRole('button',{name: 'Сохранить настройки'})).toBeVisible();
		await page.getByRole('tab', {name: /Правила/}).click();
		await page.locator('summary[aria-label="Действия маршрутизации"]').click();
		await page.getByRole('button',{name: 'Проверить сайт'}).click();
		await page.getByLabel('Домен или IP для проверки').fill('youtube.com');
		await page.getByRole('button', { name: 'Проверить' }).click();
		await expect(page.getByText(/Правило #1 «YouTube через подписку»/)).toBeVisible();
		await expect(page.getByText('42 мс')).toBeVisible();

		// Модалка живых соединений
		await page.keyboard.press('Escape');
		await page.getByRole('tab', {name:'Настройки'}).click();
		await page.locator('summary').filter({hasText: 'Обновление подписок'}).click();
		await expect(page.locator('#routingUpdates')).toHaveValue('conn:c1');
		await expect(page.locator('#routingInterval option:checked')).toHaveText('Каждые 6 часов');
		await page.locator('summary').filter({hasText: 'Диагностика'}).click();
		await page.getByRole('button', { name: 'Активные соединения' }).click();
		await expect(page.getByText('youtube.com:443')).toBeVisible();
		await page.keyboard.press('Escape');
		await page.locator('summary[aria-label="Действия маршрутизации"]').click();
		await page.getByRole('button', { name: 'Журнал запросов' }).click();
		await expect(page.getByText(/review.example/)).toBeVisible();
		await page.getByRole('button', { name: 'Пауза' }).click();
		await page.getByRole('button', { name: 'Очистить список' }).click();
		await expect(page.getByText(/review.example/)).toHaveCount(0);
		await page.keyboard.press('Escape');
	}
});
