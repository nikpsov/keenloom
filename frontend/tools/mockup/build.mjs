import { build } from 'vite';
import { svelte } from '@sveltejs/vite-plugin-svelte';
import tailwind from '@tailwindcss/vite';
import { readFileSync, writeFileSync } from 'node:fs';
import { resolve } from 'node:path';

const template = name => readFileSync(new URL(name, import.meta.url), 'utf8');
const escape = text => String(text).replaceAll('&', '&amp;').replaceAll('<', '&lt;').replaceAll('>', '&gt;');

export async function buildPreview(out, config) {
	const { title, route, states, navGroups } = config;
	const layout = readFileSync('src/routes/+layout.svelte', 'utf8');
	const styles = layout.match(/<style>[\s\S]*?<\/style>/)?.[0];
	if (!styles) throw Error('Проверьте изменения оболочки панели');

	// Все файлы ниже создаются во временной копии приложения.
	writeFileSync('src/Shell.svelte', template('Shell.svelte') + '\n' + styles);
	writeFileSync('src/mockup.json', JSON.stringify(config));
	writeFileSync('entry.js', `import './src/app.css';
		import { mount } from 'svelte';
		import Shell from './src/Shell.svelte';
		mount(Shell, {target:document.body});`);
	writeFileSync('page.js', `export const page = { url: new URL(${JSON.stringify('https://panel.invalid'+route)}) };`);
	const nav = navGroups ?? [{id:'demo',label:'Демонстрация',items:[{id:'example',nav:{href:route,label:title}}]}];
	writeFileSync('fixture.js', `export const app = {
		auth:{devMode:true}, sseConnected:true, systemInfo:{version:'Демо'},
		navGroups:${JSON.stringify(nav)}, notifySuccess:show, notifyError:show
	};
	function show(text){document.dispatchEvent(new CustomEvent('mockup-message',{detail:text}))}`);

	const result = await build({
		configFile:false, publicDir:false,
		resolve:{alias:{
			'$lib/app.svelte':resolve('fixture.js'),
			'$app/state':resolve('page.js'),
			'$lib':resolve('src/lib')
		}},
		plugins:[tailwind(),svelte()],
		build:{write:false,cssCodeSplit:false,assetsInlineLimit:()=>true,
			rollupOptions:{input:resolve('entry.js'),output:{inlineDynamicImports:true}}}
	});
	const js = result.output.find(x=>x.type==='chunk').code;
	const css = result.output.find(x=>x.fileName.endsWith('.css')).source;
	writeFileSync(resolve(out,'index.html'),`<!doctype html><html lang="ru"><head>
<meta charset="UTF-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src data: blob:; font-src data:; form-action 'none'">
<meta name="color-scheme" content="light dark"><title>${escape(title)} · Keenloom · Макет</title>
<style>${css}</style></head><body><script type="module">${js.replaceAll('</script','<\\/script')}</script></body></html>`);
	const options = Object.entries(states).map(([id,label])=>`<option value="${id}">${escape(label)}</option>`).join('');
	writeFileSync(resolve(out,'preview.html'),template('preview.html')
		.replaceAll('{{title}}',()=>escape(title)).replace('{{states}}',()=>options));
}
