import { existsSync, mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import assert from 'node:assert/strict';
import { isolate } from '../../tests/fixtures.mjs';

async function capture(page, selector, width) {
	await page.mouse.move(0,0);
	await page.evaluate(() => { window.scrollTo(0,0); document.activeElement?.blur(); });
	const el = page.locator(selector);
	await el.waitFor();
	assert(await el.evaluate(e => e.scrollWidth <= e.clientWidth + 1), selector+' переполнен');
	const clip = await el.boundingBox();
	assert(clip && clip.x >= 0 && clip.y >= 0 && clip.x + clip.width <= width, 'Область за пределами окна');
	return page.screenshot({fullPage:true,clip,animations:'disabled'});
}

export async function verify({browser, out, url, config, integrated, record, hooks}) {
	const { selector, route, widths = [390,768,1440,320,960,961] } = config;
	const baseline = join(out,'reference');
	const rows = new Set();
	const pending = new Map();
	assert(Array.isArray(widths) && [390,768,1440].every(w=>widths.includes(w)), 'Нужны ширины 390, 768, 1440');
	for (const colorScheme of ['light','dark']) {
		const opts = {colorScheme,locale:'ru-RU',timezoneId:'UTC',deviceScaleFactor:1,reducedMotion:'reduce',serviceWorkers:'block'};
		const demo = await browser.newPage({...opts,offline:true});
		const panel = await browser.newPage(opts);
		const pair = [demo,panel];
		const errors = [];
		for (const p of pair) {
			p.setDefaultTimeout(8000);
			p.on('pageerror', e => errors.push(e.message));
		}
		await isolate(panel);
		await hooks.setup?.(panel);
		await Promise.all([demo.goto(url),panel.goto('http://panel.test'+route)]);
		for (const p of pair) {
			await p.locator(selector).waitFor();
			await p.addStyleTag({content:'*, *::before, *::after {transition:none!important;animation:none!important;caret-color:transparent!important}'});
		}
		for (const width of widths) {
			assert(Number.isInteger(width) && width > 0);
			await Promise.all(pair.map(p=>p.setViewportSize({width,height:width===390?844:900})));
			const scenarios = hooks.scenarios?.(width) ?? [{name:'main'}];
			assert(scenarios.length, 'Нет сценариев');
			for (const {name,show,reset} of scenarios) {
				const key = width+'-'+colorScheme+'-'+name;
				assert(/^[\w-]+$/.test(name) && !rows.has(key), 'Проверьте имя сценария '+name);
				const [a,b] = await Promise.all(pair.map(async p => {
					await show?.(p);
					return capture(p,selector,width);
				}));
				if (!a.equals(b)) {
					writeFileSync(join(out,key+'-demo.png'),a);
					writeFileSync(join(out,key+'-panel.png'),b);
					throw Error('Различие с панелью · '+key);
				}
				if ([390,768,1440].includes(width)) {
					const file = join(baseline,key+'.png');
					if (record && !existsSync(file)) pending.set(file,a);
					else {
						assert(existsSync(file), 'Нет эталона '+file+' · после просмотра добавьте --record');
						if (!readFileSync(file).equals(a)) {
							writeFileSync(join(out,key+'-actual.png'),a);
							throw Error('Различие с эталоном · '+key);
						}
					}
					await demo.screenshot({path:join(out,key+'.png'),fullPage:true});
				}
				rows.add(key);
				for (const p of pair) await reset?.(p);
			}
			console.log(width,colorScheme,rows.size);
		}
		assert.deepEqual(errors,[]);
		await Promise.all(pair.map(p=>p.close()));
	}
	// Новые образцы записываются только после прохождения всей матрицы.
	if (pending.size) mkdirSync(baseline,{recursive:true});
	for (const [file, png] of pending) writeFileSync(file,png,{flag:'wx'});
	writeFileSync(join(out,'parity.json'),JSON.stringify({
		browser:browser.version(),platform:process.platform,integrated,identical:[...rows]
	},null,2));
}
