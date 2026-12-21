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
		test('Дерево Хаба, история и каталог', async ({ page }) => {
			const requests = [];
			await page.route('**/nodes/*/availability', route => {
				requests.push(route.request().url());
				return route.fulfill({ json: {
					start: 1700000100, end: 1700086200,
					hours: Array.from({length: 24}, (_, i) => ({
						observed: i < 2 ? 3000 : 0, up: i === 0 ? 3000 : i === 1 ? 2700 : 0, outages: i === 1 ? 1 : 0
					}))
				}});
			});
			await page.route('**/modules/hub/status', route => route.fulfill({ json: {
				role: 'hub', hasWireGuard: true, localSubnets: [],
				hub: { name: 'Дом', hubSubnet: '10.100.0.0/24', routerUptimeSec: 86400,
					nodes: Array.from({length: 15}, (_, i) => ({
						id: 'n-' + i, enabled: true, online: i !== 5, name: 'Узел ' + (i + 1),
						profile: 'bidirectional', tunnelIp: '10.100.0.' + (i+2), availability: '+~' + '?'.repeat(22),
						meta: {remoteAdmin: true, routerUptimeSec: 3600},
						services: [{ id: 'camera', name: 'Камера', port: 8080 }, {id:'ssh', name:'Сервер', target:'ssh demo@host'}]
					})) }
			}}));
			await page.goto('http://panel.test/hub');
			const overview = page.getByRole('tab', {name:'Обзор'});
			await expect(overview).toHaveAttribute('aria-selected','true');
			await expect(page.locator('.limb')).toHaveCount(15);
			await expect(page.locator('.strip.mini')).toHaveCount(15);
			await expect(page.locator('.strip.mini [data-state="+"]').first()).not.toHaveCSS('background-color', 'rgba(0, 0, 0, 0)');
			if (width === 1440) {
				await expect(page.getByText('95%')).toBeVisible();
				expect(requests).toHaveLength(1);
			}
			if (width === 390) {
				expect(requests).toHaveLength(0);
				await page.setViewportSize({width:320,height:740});
			}
			await page.getByRole('button',{name:/Узел 15/}).click();
			await expect(page.getByText('95%')).toBeVisible();
			await expect(page.getByText('1ч 0м')).toBeVisible();
			await expect(page.locator('.leaves').getByRole('link',{name:/Открыть Камера/})).toHaveAttribute('href','http://10.100.0.16:8080');
			await page.getByRole('slider').press('Home');
			await expect(page.locator('#hour-detail')).toContainText('На связи');
			await checkWidth(page);
			await page.getByRole('searchbox').fill('Узел 6');
			await expect(page.locator('.limb')).toHaveCount(1);
			await overview.press('End');
			await page.getByRole('searchbox').fill('камера узел 15');
			await page.getByRole('button',{name:/Избранное · Камера/}).click();
			await page.getByRole('button',{name:'Изменить', exact:true}).click();
			await expect(page.getByPlaceholder('Имя ссылки').filter({visible:true})).toHaveValue('Камера');
			await page.keyboard.press('Escape');
			await page.reload();
			await page.getByRole('tab',{name:'Сервисы'}).click();
			await page.getByRole('combobox',{name:'Показать сервисы'}).selectOption('stars');
			await expect(page.getByRole('article')).toHaveCount(1);
			await checkWidth(page);
		});
		test('Сервисы узла и адреса устройств', async ({ page }) => {
			await page.goto('http://panel.test/hub');
			await page.getByRole('tab', { name: 'Подключения' }).click();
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
			await page.locator('summary[aria-label="Ещё действия для Офисный узел"]:visible').click();
			await page.getByRole('menu').getByRole('button', { name: 'Изменить', exact: true }).click();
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
