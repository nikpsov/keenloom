import { cpSync, existsSync, mkdirSync, mkdtempSync, readFileSync, realpathSync, rmSync, writeFileSync } from 'node:fs';
import { dirname, join, resolve, sep } from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';
import { execFileSync } from 'node:child_process';
import assert from 'node:assert/strict';
import { chromium } from 'playwright';
import { buildPreview } from './build.mjs';
import { verify } from './verify.mjs';

const root = fileURLToPath(new URL('../../', import.meta.url));
const frontend = resolve(root);
const scratch = resolve(root, '../scratch');
const [command, key, ...flags] = process.argv.slice(2);
const help = 'npm run mockup -- init|build|check|test|verify <section>/v1 [--record | --integrated]';
if (!command || command === '--help') {
	console.log(help);
	process.exit(0);
}
assert(['init','build','check','test','verify'].includes(command), help);
assert(/^[a-z][a-z0-9-]*\/v[1-9]\d*$/.test(key ?? ''), help);
assert(!flags.length || (command === 'verify' && flags.length === 1 &&
	['--record','--integrated'].includes(flags[0])), help);
const [section, version] = key.split('/');
const out = join(scratch, section, 'mockups', version);
for (let path = out; path !== dirname(scratch); path = dirname(path)) {
	if (existsSync(path)) assert.equal(realpathSync.native(path), path, 'Выберите обычную папку внутри scratch');
}

if (command === 'init') {
	assert(!existsSync(out), 'Версия уже существует. Выберите новый номер.');
	mkdirSync(join(out,'src'), {recursive:true});
	writeFileSync(join(out,'mockup.json'), JSON.stringify({
		title:section, route:'/'+section, selector:'[data-mockup]', states:{ready:'Обзор', empty:'Нет данных'}
	}, null, 2)+'\n');
	writeFileSync(join(out,'src/Demo.svelte'), `<script lang="ts">
	let { state: scenario = 'ready' }: { state?: string } = $props();
	let count = $state(0);
</script>

<section class="kl-card p-4" data-mockup>
	{#if scenario === 'empty'}
		Пока нет данных.
	{:else}
		<button class="kl-btn" onclick={() => count++}>Нажатий · {count}</button>
	{/if}
</section>
`);
	console.log(out);
	process.exit(0);
}

const config = JSON.parse(readFileSync(join(out,'mockup.json'),'utf8'));
const { route, title, selector, states = {ready:'Обзор'} } = config;
assert(typeof route === 'string' && /^\/(?:[a-zA-Z0-9_-]+(?:\/[a-zA-Z0-9_-]+)*)?$/.test(route), 'Проверьте route');
assert(typeof title === 'string' && title.trim() && typeof selector === 'string' && selector.trim(), 'Укажите title и selector');
assert(states.ready && Object.keys(states).every(s => /^[a-z][\w-]*$/.test(s)), 'Проверьте состояния макета');
const url = pathToFileURL(join(out, 'index.html')).href;
const integrated = flags.includes('--integrated');
const dir = command === 'test' ? null : mkdtempSync(join(frontend, '.mockup-'));
let browser;
try {
	if (dir) {
		for (const f of ['src','static','svelte.config.js','vite.config.ts','package.json','tsconfig.json']) {
			cpSync(join(frontend,f),join(dir,f),{recursive:true});
		}
		process.chdir(dir);
		// Временная папка исключена из Git. Tailwind должен видеть классы панели.
		writeFileSync('src/app.css', '\n@source "./";\n', {flag:'a'});
	}
	if (dir && !integrated) {
		assert(!existsSync('src/lib/mockup'), 'Имя src/lib/mockup занято');
		cpSync(join(out,'src'),'src/lib/mockup',{recursive:true});
		const page = join('src/routes', route.slice(1), '+page.svelte');
		mkdirSync(dirname(page),{recursive:true});
		writeFileSync(page, '<script lang="ts">import Demo from "$lib/mockup/Demo.svelte";</script><Demo/>');
	}
	const run = (bin, ...args) => execFileSync(process.execPath, [join(frontend,'node_modules',bin),...args],{stdio:'inherit'});
	if (dir) run('@sveltejs/kit/svelte-kit.js','sync');
	if (command === 'check') {
		run('svelte-check/bin/svelte-check','--tsconfig','./tsconfig.json');
	} else if (command === 'build') {
		await buildPreview(out,{...config,states});
		console.log(join(out, 'preview.html'));
	} else {
		assert(existsSync(join(out,'index.html')), 'Сначала выполните build для этого макета');
		if (command === 'verify') run('vite/bin/vite.js','build');
		browser = await chromium.launch();
		if (command === 'test') {
			const custom = join(out,'test.mjs');
			if (existsSync(custom)) await (await import(pathToFileURL(custom))).test(browser,url);
			const page = await browser.newPage({offline:true});
			const errors = [];
			page.on('pageerror', e => errors.push(e.message));
			await page.goto(pathToFileURL(join(out,'preview.html')).href);
			for (const state of Object.keys(states)) {
				const frame = await page.locator('iframe').elementHandle();
				const child = await frame.contentFrame();
				await Promise.all([
					child.waitForURL(url+'?state='+state, {timeout:5000}),
					page.selectOption('#example',state)
				]);
				await page.frameLocator('iframe').locator(selector).waitFor({timeout:5000});
			}
			assert.deepEqual(errors,[]);
			console.log('Просмотрщик проверен');
		} else {
			const hooks = join(out,'scenarios.mjs');
			await verify({browser, out, url, config, integrated, record:flags.includes('--record'),
				hooks:existsSync(hooks) ? await import(pathToFileURL(hooks)) : {}});
		}
	}
} finally {
	process.chdir(frontend);
	await browser?.close();
	if (dir && dirname(dir) === frontend && dir.startsWith(frontend + sep + '.mockup-')) {
		rmSync(dir,{recursive:true, maxRetries:5});
	}
}
