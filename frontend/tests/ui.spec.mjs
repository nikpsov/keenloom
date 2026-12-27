import { test, expect } from '@playwright/test';
import { readFileSync } from 'node:fs';
import { isolate, components, instances } from './fixtures.mjs';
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

for (const result of ['failed', 'installed', 'wrong-version']) {
	test('Обновление панели · ' + result, async ({ page }) => {
		const version = '0.2.8~dev.20';
		await page.route('**/api/system/update{,?*}', route => route.fulfill({ json: {
			branch: 'main', latestVersion: version, currentVersion: 'demo', updateAvailable: true
		} }));
		await page.route('**/api/system/update/apply', route => route.fulfill({ json: {
			updated: true, attempt: 'new', started: 'old', version, route: 'direct', commit: 'abc'
		} }));
		let polls = 0;
		await page.route('**/api/system/info?update=1', route => {
			polls++;
			if (polls === 1) return route.fulfill({ json: {
				version, started: 'old', commit: 'abc', install: { id: 'old', state: 'failed', exitCode: 8 }
			} });
			return route.fulfill({ json: {
				version: result === 'wrong-version' ? 'demo' : version, commit: 'abc', started: 'new',
				install: { id: 'new', state: result === 'failed' ? 'failed' : 'installed', exitCode: 42 }
			} });
		});
		await page.goto('http://panel.test/settings');
		await page.locator('#set-tab-updates').click();
		const panel = page.locator('#set-panel-updates');
		await panel.getByText('Проверить обновления', { exact: true }).click();
		await panel.getByText('Установить', { exact: true }).click();
		await expect(panel).toContainText('Пакет скачан напрямую');
		await expect(panel).toContainText(result === 'failed' ? 'код 42' : result === 'installed' ? 'Запущена версия ' + version : 'запущена другая сборка', { timeout: 9000 });
		expect(polls).toBeGreaterThanOrEqual(2);
	});
}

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
		test('Выбор подключения зависит от установленного клиента', async ({ page }) => {
			const supported = width === 1440;
			const saved = width === 768;
			const wanBinding = { supported, minimum: '1.8.0-kl7' };
			await page.route('**/api/components', route => route.fulfill({ json: components.map(c =>
				c.id === 'vk-turn' ? { ...c, cores: c.cores.map(core => ({ ...core, wanBinding,
					version: supported ? '1.8.0-kl7' : saved ? 'manual-upload' : '1.8.0-kl6' })) } : c) }));
			await page.route('**/api/ndms/policies', route => route.fulfill({ json: { policies: [], wans: [{ id: 'UsbLte0' }] } }));
			if (saved) await page.route('**/api/modules/vk-turn/instances', route => route.fulfill({ json:
				instances.map(i => i.role === 'client' ? { ...i, bindWan: 'UsbLte0', activationMode: 'auto' } : i) }));
			await page.goto('http://panel.test/vk-turn/clients');
			await page.getByRole('button', { name: /^Изменить/ }).first().click();
			const wan = page.locator('#cliBindWan');
			const mode = page.locator('#cliActivationMode');
			const submit = page.locator('dialog[open] button[type=submit]');
			await expect(wan).toBeVisible();
			await expect(mode).toBeDisabled();
			if (supported) {
				await wan.selectOption('UsbLte0');
				await expect(mode).toBeEnabled();
			} else {
				await expect(page.getByRole('link', {name:'Открыть компоненты'})).toHaveAttribute('href','/settings?tab=components');
				await expect(page.locator('dialog[open]')).toContainText('1.8.0-kl7');
				if (saved) {
					await expect(submit).toBeDisabled();
					await wan.selectOption('');
					await expect(mode).toHaveValue('always');
				}
				await expect(wan).toBeDisabled();
			}
			await expect(submit).toBeEnabled();
			await checkWidth(page);
			await page.keyboard.press('Escape');
			await expect(wan).toBeHidden();
		});
		test('Диагностика по запросу', async ({ page }) => {
			await checkRecording(page);
			await checkWidth(page);
		});
		test('Сервисы узла и адреса устройств', async ({ page }) => {
			await page.goto('http://panel.test/hub');
			await page.getByRole('tab', { name: 'Ссылки' }).click();
			for (const [name, host] of [['Панель', '10.0.0.2:2222'], ['Камера', '10.100.3.80:8080'], ['Датчик', '192.168.2.7']]) {
				const card = page.locator('article.kl-card', { hasText: name });
				await expect(card).toContainText(host);
			}
			await expect(page.locator('article.kl-card', { hasText: 'Архив' })).toContainText('Нужна настройка');
			await checkWidth(page);
			await page.getByRole('tab', { name: 'Управление' }).click();
			await page.getByRole('button', { name: 'Изменить · Офисный узел' }).click();
			const dialog = page.locator('dialog[open]');
			await dialog.locator('#hubNodeVS').fill('10.100.7.0/24');
			await dialog.getByRole('tab', { name: 'Общее' }).press('ArrowRight');
			await expect(dialog.getByRole('tab', { name: /Ссылки/ })).toBeFocused();
			await expect(dialog.getByPlaceholder('Имя ссылки').filter({ visible: true })).toHaveCount(0);
			await expect(dialog.getByText('http://10.100.7.80:8080')).toBeVisible();
			await dialog.getByText('+ Добавить ссылку').click();
			const field = dialog.getByPlaceholder('Имя ссылки').filter({ visible: true });
			await expect(field).toBeFocused();
			await dialog.getByRole('tab', { name: 'Общее' }).click();
			await dialog.getByRole('button', { name: 'Сохранить', exact: true }).click();
			await expect(field).toBeFocused();
			await checkWidth(page);
			await dialog.getByRole('button', { name: 'Отмена' }).click();
			await expect(dialog).toHaveCount(0);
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
					await expect(page.getByRole('button', { name: /^Перезапустить Домашний/ })).toBeDisabled();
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
				if (id === 'system') {
					const download = page.getByRole('link', { name: 'Скачать диагностику', exact: true });
					await expect(download).toBeVisible();
					await expect(download).toHaveAttribute('href', '/api/system/diagnostics/logs');
					await expect(download).toHaveAttribute('download', '');
				}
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

		test('Вход из быстрого доступа после прямого перехода', async ({ page }) => {
			await page.route('**/api/auth/status', route => route.fulfill({ json: { authenticated: false } }));
			await page.route('**/api/portal/hub/data', route => route.fulfill({ status: 403, json: { error: 'Нет доступа' } }));
			for (const name of ['Войти в Keenloom', 'Вход для администратора Keenloom']) {
				await page.goto('http://panel.test/portal');
				await page.getByRole('link', { name, exact: true }).click();
				await expect(page.getByLabel('Логин роутера')).toBeVisible();
				await expect(page).toHaveURL('http://panel.test/?admin=1');
			}
		});
		test('Вход и ошибка загрузки бэкапа', async ({ page }) => {
			await page.route('**/api/auth/status', route => route.fulfill({ json: { authenticated: false } }), { times: 1 });
			await page.goto('http://panel.test/?admin=1');
			await expect(page.getByLabel('Логин роутера')).toBeVisible();
			await checkWidth(page);
			await page.route('**/api/system/backups/sections', route => route.fulfill({
				status: 503, json: { error: 'Разделы временно недоступны' }
			}));
			await page.goto('http://panel.test/settings?tab=backups');
			await page.getByRole('button', { name: 'Создать', exact: true }).click();
			await expect(page.locator('dialog[open]')).toContainText('Разделы временно недоступны');
		});

		for (const id of ['hub', 'edit', 'fields']) {
			test('Форма ' + id, async ({ page }) => {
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
				if (id !== 'fields') {
					const bottom = id === 'hub'
						? page.getByLabel('Общение узлов между собой')
						: page.getByText('Проверять связь через туннель', { exact: false });
					await bottom.scrollIntoViewIfNeeded();
					await expect(bottom).toBeInViewport({ ratio: 1 });
				}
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
			});
		}

		test('Справка не закрывает форму', async ({ page }) => {
			await openStory(page, 'keenloom-ui--hub', theme);
			const host = page.locator('#hubFormHost');
			await host.fill('router.example');
			const tip = page.getByRole('button', { name: 'Справка' }).first();
			await tip.focus();
			await expect(page.getByRole('tooltip')).toBeVisible();
			await page.keyboard.press('Escape');
			await expect(page.getByRole('tooltip')).toHaveCount(0);
			await expect(host).toHaveValue('router.example');
			await expect(tip).toBeFocused();
			await page.keyboard.press('Escape');
			await expect(page.locator('dialog[open]')).toHaveCount(0);
		});

		test('Отмена удаления аккаунта', async ({ page }) => {
			await page.goto('http://panel.test/vk-turn/accounts');
			const menu = page.locator('summary[aria-label^="Ещё действия"]:visible').first();
			await menu.click();
			const remove = page.getByRole('button', { name: 'Удалить аккаунт' });
			await expect(remove).toHaveClass(/is-danger/);
			await expect(remove).toBeInViewport();
			await remove.click();
			await expect(page.locator('dialog[open]')).toContainText('Демонстрационный аккаунт');
			await page.getByRole('button', { name: 'Отмена' }).click();
			await expect(menu).toBeVisible();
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

test('Возврат на вкладку Сеть сохраняет настройки без повторных запросов', async ({ page }) => {
	const option = { id: 'exit:c1', group: 'Keenloom', available: true };
	let requests = 0;
	let updates = 0;
	await page.route('**/api/system/keendns-cloud', async route => {
		const n = ++requests;
		await route.fulfill({ json: {
			supported: true, mode: 'auto', target: option.id,
			status: { enabled: true, active: true, route: 'tunnel', interface: 'opkgtun5', addresses: 17 },
			connections: [{ ...option, label: 'Туннель ' + n }]
		} });
	});
	await page.route('**/api/system/update/connections', route =>
		route.fulfill({ json: [{ ...option, label: 'Туннель ' + ++updates }] }));
	await page.goto('http://panel.test/settings?tab=network');
	const selected = page.locator('#selKdnsTarget option:checked');
	await expect(selected).toHaveText('Туннель 1');
	await expect(page.locator('#updateConnection')).toContainText('Туннель 1');
	await page.getByRole('tab', { name: 'Общие' }).click();
	await page.getByRole('tab', { name: 'Сеть' }).click();
	await expect(selected).toHaveText('Туннель 1');
	await expect(page.locator('#updateConnection')).toContainText('Туннель 1');
	expect([requests, updates]).toEqual([1, 1]);
	await expect(page.getByText('Обновить список')).toHaveCount(0);
});
