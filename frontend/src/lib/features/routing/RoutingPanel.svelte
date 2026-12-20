<script lang="ts">
	import { onMount } from 'svelte';

	import Modal from '$lib/components/ui/Modal.svelte';
	import MoreMenu from '$lib/components/ui/MoreMenu.svelte';
	import FormField from '$lib/components/patterns/FormField.svelte';
	import { actions, changes, encodeFile, nameOf, normalize, reasons, replace, routing, scopes, uid,
		type Draft, type Group, type Health, type Named, type Review, type Rule, type Decision } from './backend';
	import {catalog, words, validPorts, ipv4} from './plan';

	import Apply from './Apply.svelte';
	let devices=$state<{ip:string;mac:string}[]>([]);
	const tabs=['Обзор','Правила','Подключения','Списки','Диагностика','Настройки'];
	const titles={vpn:'Добавить VPN',list:'Список адресов',rule:'Правило',group:'Группа серверов',remove:'Удаление',settings:'Настройки маршрута',reload:'Загрузить сохранённую версию?'};
	type Kind=keyof typeof titles;
	type Collection='rules'|'groups'|'servers'|'lists'|'sources';

	let d=$state<Draft>(normalize({revision:0,default:{via:'direct'}} as Draft));
	let previous=$state<Draft>();
	let ready=$state(false);
	let busy=$state(false);
	let tab=$state(0);
	let kind=$state<Kind>('rule');
	let open=$state(false);
	let error=$state('');
	let conflict=$state(false);
	let events=$state<string[]>([]);
	let review=$state<Review>();
	let name=$state('');
	let id=$state('');
	let input=$state('');
	let file=$state<File>();
	let origin=$state('text');
	let subdomains=$state(false);
	let group=$state<Group>({id:'',name:'',members:[]});
	let rule=$state<Rule>(newRule());
	let who=$state('');
	let extra=$state('');
	let except=$state('');
	let ports=$state('');
	let inline=$state('');
	let inlineName=$state('');
	let settingsVia=$state('');
	let collection=$state<Collection>('rules');
	let health=$state<Record<string,Health>>({});
	let client=$state('');
	let mac=$state('');
	let policy=$state('');
	let target=$state('');
	let protocol=$state('tcp');
	let port=$state(443);
	let answer=$state<Decision>();
	let search=$state('');
	let exits=$derived([...d.servers,...d.groups]);
	let outputs=$derived([...exits,...actions]);
	let enabled=$derived(d.rules.filter(r=>!r.disabled).length);
	let summary=$derived(d.servers.length+' серверов · '+d.lists.length+' списков');
	const copy=()=>structuredClone($state.snapshot(d));

	function newRule():Rule{
		return {id:uid(),name:'',scope:'all',lists:[],via:'direct',dns:'auto',protocol:'',backup:''};
	}
	function scope(r:Rule){

		if(r.scope==='device')return nameOf(d.devices,r.value);
		return r.value||scopes[r.scope];
	}
	function sites(r:Rule){
		return r.allSites?'Весь интернет':[...(r.lists??[]).map(x=>nameOf(d.lists,x)),...(r.extra??[])].join(', ');
	}
	function issue(message:string):never{throw new Error(message)}
	async function run(task:()=>Promise<void>){
		if(busy)return;
		busy=true;error='';
		try{await task()}catch(e){
			error=e instanceof Error?e.message:'Не удалось выполнить запрос.';
			conflict=!!(e && typeof e==='object' && 'status' in e && e.status===409);
		}finally{busy=false}
	}
	function accept(next:Draft,message:string,undo=false){
		previous=undo?copy():undefined;
		d=normalize(next);ready=true;open=false;answer=undefined;conflict=false;
		events=[message,...events].slice(0,8);
		health=Object.fromEntries(d.servers.map((s,i)=>[s.id,{online:true,udp:true,latency:i}]));
	}
	async function save(next:Draft,message:string,undo=true){
		accept(await routing.save(next),message,undo);
	}
	const load=()=>run(async()=>accept(await routing.load(),'Черновик загружен'));
	onMount(()=>{void load()});

	function edit(k:Kind,item?:Named){
		kind=k;error='';review=undefined;file=undefined;
		id=item?.id??'';name=item?.name??'';input='';origin='text';subdomains=false;
		if(k==='rule'){
			const snapshot=copy();
			rule=snapshot.rules.find(r=>r.id===id)??{...newRule(),via:exits[0]?.id??'direct'};
			rule.lists??=[];rule.value??='';rule.protocol??='';rule.dns||='auto';rule.backup??='';
			const device=d.devices.find(x=>x.id===rule.value);
			who=device?.mac||device?.ip||rule.value;
			extra=rule.extra?.join('\n')??'';except=rule.except?.join('\n')??'';
			ports=rule.ports?.map(p=>p.from===p.to?p.from:p.from+'-'+p.to).join(', ')??'';
			inline='';inlineName='';
		}
		if(k==='group'){
			group=copy().groups.find(g=>g.id===id)??{id:uid(),name:'',members:[]};
			group.selected??='';
		}
		if(k==='list'){
			const l=d.lists.find(l=>l.id===id);
			input=l?.entries.join('\n')??'';subdomains=!!l?.subdomains;
		}
		if(k==='settings'){settingsVia=d.default.via;except=d.exceptions.join('\n')}
		open=true;
	}
	function navigate(event:KeyboardEvent,i:number){
		const next={ArrowRight:(i+1)%6,ArrowLeft:(i+5)%6,Home:0,End:5}[event.key];
		if(next===undefined)return;
		event.preventDefault();tab=next;document.getElementById('routing-tab-'+next)?.focus();
	}
	function move(i:number,by:number){
		const next=copy();
		[next.rules[i],next.rules[i+by]]=[next.rules[i+by],next.rules[i]];
		void run(()=>save(next,'Порядок изменён'));
	}
	function toggle(i:number){
		const next=copy();next.rules[i].disabled=!next.rules[i].disabled;
		void run(()=>save(next,'Состояние правила изменено'));
	}
	function disableRules(){
		const next=copy();
		for(const r of next.rules)r.disabled=true;
		void run(()=>save(next,'Все правила выключены'));
	}
	async function saveRule(next:Draft){
		const r:Rule=structuredClone($state.snapshot(rule));
		r.name=name.trim()||'Правило '+(d.rules.length+1);
		if(r.scope==='device'){
			const value=who.trim().toLowerCase();
			if(!/^([a-f0-9]{2}:){5}[a-f0-9]{2}$/.test(value))issue('Выберите устройство или введите MAC-адрес.');
			let device=next.devices.find(x=>x.ip===value||x.mac?.toLowerCase()===value);
			if(!device){
				const known=devices.find(x=>x.ip===value||x.mac===value);
				const isIP=ipv4(value)!==undefined || (value.includes(':') && !/^([a-f0-9]{2}:){5}[a-f0-9]{2}$/.test(value));
				device={id:uid(),name:known?.ip??value,...(isIP?{ip:value}:{mac:value})};
				next.devices.push(device);
			}
			r.value=device.id;
		}else if(r.scope==='network')r.value=who.trim();
		else if(r.scope==='all')r.value='';
		r.extra=r.allSites?[]:words(extra);
		if(r.allSites)r.lists=[];
		else if(inlineName.trim()||inline.trim()){
			if(!inlineName.trim()||!inline.trim())issue('Добавьте название списка и хотя бы один адрес.');
			if(next.lists.some(l=>l.name.toLowerCase()===inlineName.trim().toLowerCase()))issue('Выберите существующий список с этим названием.');
			const list={id:uid(),name:inlineName.trim(),entries:[...new Set(words(inline))]};
			next.lists.push(list);r.lists?.push(list.id);
		}
		if(!r.allSites&&!r.lists?.length&&!r.extra.length)issue('Выберите список или введите сайт.');
		if(!validPorts(ports))issue('Проверьте порты. Пример — 443, 5000-5500.');
		r.ports=words(ports).map(pair=>{const [from,to=from]=pair.split('-').map(Number);return {from,to}});
		r.except=words(except);
		if(actions.some(a=>a.id===r.via)){r.backup='';r.allowDirect=false}
		replace(next.rules,r);
		await save(next,'Правило сохранено');tab=1;
	}
	function submit(event:SubmitEvent){
		event.preventDefault();
		if(kind==='reload'){void load();return}
		void run(async()=>{
			const next=copy();
			if(review){
				accept(await routing.confirm(review),'Изменения подтверждены');
				tab=kind==='vpn'?2:3;return;
			}
			switch(kind){
				case 'rule':await saveRule(next);break;
				case 'group':
					if(!group.members.length)issue('Выберите серверы группы.');
					replace(next.groups,{...group,name:name.trim()});
					await save(next,'Группа сохранена');break;
				case 'remove':
					next[collection].splice(next[collection].findIndex(x=>x.id===id),1);
					await save(next,'Удалено · '+name,collection==='groups'||collection==='rules');break;
				case 'settings':
					if(settingsVia!==next.default.via)next.default={via:settingsVia};
					next.exceptions=words(except);await save(next,'Настройки сохранены');break;
				case 'vpn':
					if(!id&&!input.trim())issue('Введите ссылку VLESS или адрес подписки.');
					review=await routing.import(d.revision,id,name.trim(),input.trim());break;
				case 'list':{
					const values={id,name:name.trim()};
					if(origin==='file'&&!file)issue('Выберите файл.');
					if(origin!=='refresh'&&origin!=='file'&&!input.trim())issue('Заполните источник списка.');
					review=await routing.list(d.revision,{...values,...(origin==='refresh'?{}:
						origin==='file'?{file:await encodeFile(file!)}:
						origin==='url'?{url:input.trim()}:{text:input,subdomains})});
					break;
				}
			}
		});
	}
	function diagnose(){
		void run(async()=>{
			answer=undefined;
			answer=await routing.check(d,{client,mac,policy,target:target.trim(),protocol,port,servers:health});
		});
	}
</script>

{#snippet menu(key:Collection,item:Named)}
	<MoreMenu label={'Действия · '+item.name}>
		<button class="kl-more-menu-item is-danger" onclick={()=>{collection=key;edit('remove',item)}}>Удалить</button>
	</MoreMenu>
{/snippet}
{#snippet problem()}
	{#if error}<div role="alert" class="kl-card p-4 text-danger break-words">{error}
		{#if conflict}<button class="kl-btn" type="button" onclick={load}>Загрузить актуальную версию</button>{/if}
	</div>{/if}
{/snippet}
{#snippet options(items:Named[])}
	{#each items as item}<option value={item.id}>{item.name}</option>{/each}
{/snippet}
<div class="kl-card p-4 mb-4 flex flex-wrap gap-3 justify-between items-center">
	<div><strong>Черновик {d.revision}</strong>
		<p class="text-muted m-0">Правки сохраняются на роутере. Чтобы включить их, нажмите «Применить».</p></div>
	{#if previous}<button class="kl-btn kl-btn-sm" disabled={busy} onclick={()=>run(async()=>{
		if(previous)await save({...previous,revision:d.revision},'Изменение отменено',false);
	})}>Отменить изменение</button>{/if}
</div>
{#if !open}{@render problem()}{/if}
{#if !ready}
	{#if busy}<p role="status">Загружаем настройки…</p>{:else}<button class="kl-btn" onclick={load}>Повторить</button>{/if}
{:else}
	<Apply revision={d.revision} bind:devices {busy} />
	<div class="kl-tablist" role="tablist" aria-label="Маршрутизация">
		{#each tabs as label,i}
			<button class="kl-tab" role="tab" id="routing-tab-{i}" aria-selected={tab===i} aria-controls="routing-panel" tabindex={tab===i?0:-1}
				onkeydown={e=>navigate(e,i)} onclick={()=>tab=i}>{label}</button>
		{/each}
	</div>
	<div id="routing-panel" role="tabpanel" aria-labelledby="routing-tab-{tab}" class="flex flex-col gap-3" aria-busy={busy} inert={busy}>
	{#if tab===0}
		<div class="kl-card p-4 flex flex-col gap-3">
			<strong>{enabled?'Включено правил — '+enabled:'Настройте первый маршрут'}</strong>
			<p class="m-0 text-muted">Добавьте подписку или ссылку VLESS, создайте правило и выберите устройство для подключения.</p>
			<div class="flex flex-wrap gap-2">
				<button class="kl-btn kl-btn-primary" onclick={()=>edit('vpn')}>Добавить VPN</button>
				<button class="kl-btn" onclick={()=>edit('rule')}>Создать правило</button>
				<button class="kl-btn" onclick={()=>tab=4}>Проверить маршрут</button>
			</div>
		</div>
		<div class="grid grid-cols-2 md:grid-cols-4 gap-3">
			{#each [['Правила',d.rules.length,1],['Серверы',d.servers.length,2],['Списки',d.lists.length,3],['Группы',d.groups.length,2]] as stat}
				<button class="kl-card p-4 text-left" onclick={()=>tab=Number(stat[2])}><span class="text-muted">{stat[0]}</span><strong class="block text-xl">{stat[1]}</strong></button>
			{/each}
		</div>
		<div class="kl-card p-4"><strong>Последние действия в этой вкладке</strong>{#each events as event}<p>{event}</p>{/each}</div>
	{:else if tab===1}
		<div class="flex flex-wrap gap-2 justify-between items-center"><strong>Остальные сайты → {nameOf(outputs,d.default.via)}</strong>
			{#if enabled}<button class="kl-btn" onclick={disableRules}>Выключить все правила</button>{/if}
			<button class="kl-btn kl-btn-primary" onclick={()=>edit('rule')}>Создать правило</button></div>
		<p class="m-0 text-muted">Сначала проверяются правила устройства, затем общие. Действует первое совпадение.</p>
		{#each d.rules as row,i (row.id)}
			<div class="kl-card p-4 flex flex-wrap gap-2 items-center">
				<div class="flex-1 min-w-0 break-words"><strong>{row.name}</strong><p class="m-0">{scope(row)} → {nameOf(outputs,row.via)}</p>
					<span class="text-muted">{sites(row)} {row.protocol?.toUpperCase()}</span></div>
				<label class="kl-label"><input type="checkbox" switch checked={!row.disabled} disabled={busy} onchange={()=>toggle(i)}/> {row.disabled?'Выключено':'Включено'}</label>
				{#if d.rules[i-1]?.scope===row.scope}<button class="kl-btn kl-btn-sm" onclick={()=>move(i,-1)}>Выше</button>{/if}
				{#if d.rules[i+1]?.scope===row.scope}<button class="kl-btn kl-btn-sm" onclick={()=>move(i,1)}>Ниже</button>{/if}
				<button class="kl-btn kl-btn-sm" onclick={()=>edit('rule',row)}>Изменить</button>
				<button class="kl-btn kl-btn-sm" onclick={()=>{edit('rule',row);id='';rule.id=uid();name+=' · копия'}}>Копировать</button>
				{@render menu('rules',row)}
			</div>
		{:else}<p>Правил пока нет. Все сайты используют маршрут по умолчанию.</p>{/each}

	{:else if tab===2}
		<div class="flex flex-wrap gap-2">
			<button class="kl-btn kl-btn-primary" onclick={()=>edit('vpn')}>Добавить VPN</button>
			<button class="kl-btn" disabled={!d.servers.length} onclick={()=>edit('group')}>Создать группу</button>
		</div>
		{#each d.sources as s}
			<div class="kl-card p-4 flex flex-wrap items-center gap-2">
				<strong class="flex-1 break-words">{s.name}</strong>
				<button class="kl-btn" onclick={()=>edit('vpn',s)}>Обновить источник</button>
				{@render menu('sources',s)}
			</div>
		{/each}

		{#each d.servers as s}
			<div class="kl-card p-4 flex flex-wrap items-center gap-3">
				<strong class="flex-1">{s.name}</strong>
				<button class="kl-btn kl-btn-sm" onclick={()=>{edit('rule');rule.via=s.id}}>Создать правило</button>
				{@render menu('servers',s)}
			</div>
		{/each}
		{#each d.groups as g}
			<div class="kl-card p-4 flex flex-wrap items-center gap-2">
				<div class="flex-1"><strong>{g.name}</strong> · {nameOf(d.servers,g.selected)||'Первый в группе'}
					<p class="m-0 text-muted">{g.members.map(x=>nameOf(d.servers,x)).join(', ')}</p></div>
				<button class="kl-btn" onclick={()=>edit('group',g)}>Изменить</button>
				{@render menu('groups',g)}
			</div>
		{/each}
	{:else if tab===3}
		<div><button class="kl-btn kl-btn-primary" onclick={()=>edit('list')}>Добавить список</button></div>
		<p class="text-muted m-0">Один список сайтов и сетей можно выбрать в нескольких правилах. Изменения коснутся их всех.</p>
		{#each d.lists as l}
			<div class="kl-card p-4 flex flex-wrap gap-2 items-center">
				<div class="flex-1"><strong>{l.name}</strong> · адресов {l.entries.length}
					<p class="m-0 text-muted">{d.rules.filter(r=>r.lists?.includes(l.id)).map(r=>r.name).join(', ')||'Пока без правил'}</p></div>
				<button class="kl-btn kl-btn-sm" onclick={()=>{edit('rule');rule.lists=[l.id]}}>Создать правило</button>
				<button class="kl-btn kl-btn-sm" onclick={()=>edit('list',l)}>Изменить</button>
				{@render menu('lists',l)}
			</div>
		{/each}
		<details class="kl-card p-4"><summary>Популярные сайты</summary>
			<input class="kl-input" aria-label="Найти сервис" placeholder="Найти сервис" bind:value={search}/>
			<div class="flex flex-wrap gap-2 mt-3">
				{#each catalog.filter(row=>row[1].toLowerCase().includes(search.toLowerCase())) as row}
					<button class="kl-btn" onclick={()=>{edit('list');name=row[1];input=words(row[2]).join('\n');subdomains=true}}>{row[1]}</button>
				{/each}
			</div>
		</details>
	{:else if tab===4}
		<form class="kl-card p-4 flex flex-col gap-3" oninput={()=>answer=undefined} onchange={()=>answer=undefined} onsubmit={e=>{e.preventDefault();diagnose()}}>
			<strong>Прогноз по черновику</strong><p class="text-muted m-0">Показывает выбор правила при доступных серверах. Соединение с сайтом не проверяется.</p>
			<div class="flex flex-wrap gap-2">{#each devices as x}
				<button type="button" class="kl-btn" onclick={()=>{client=x.ip;mac=x.mac;answer=undefined}}>{x.ip}</button>
			{/each}</div>
			<div class="grid md:grid-cols-3 gap-3">
				<FormField for="client" label="IP устройства"><input class="kl-input" id="client" bind:value={client}/></FormField>
				<FormField for="mac" label="MAC устройства"><input class="kl-input" id="mac" bind:value={mac}/></FormField>

				<FormField for="site" label="Сайт или IP"><input class="kl-input" id="site" bind:value={target} required/></FormField>
				<FormField for="proto" label="Протокол"><select class="kl-select" id="proto" bind:value={protocol}><option value="tcp">TCP</option><option value="udp">UDP</option></select></FormField>
				<FormField for="port" label="Порт"><input class="kl-input" type="number" min="1" max="65535" id="port" bind:value={port} required/></FormField>
			</div>
			<div><button class="kl-btn kl-btn-primary">Проверить маршрут</button></div>
		</form>
		{#if answer}
			<div class="kl-card p-4" role="status"><strong>{target} → {nameOf(outputs,answer.route)}</strong>
				<p>{reasons[answer.reason]??answer.reason} · {nameOf(d.rules,answer.rule)} {answer.dns??''}</p>
				{#if answer.shadowed?.length}Уступили по приоритету — {answer.shadowed.map(x=>nameOf(d.rules,x)).join(', ')}{/if}
			</div>
		{/if}
	{:else}
		<div class="kl-card p-4">
			<strong>Если правило не найдено → {nameOf(outputs,d.default.via)}</strong>
			<p>Исключения — {d.exceptions.join(', ')||'нет'}</p>
			<button class="kl-btn" onclick={()=>edit('settings')}>Настроить</button>
		</div>
		<div class="kl-card p-4"><strong>{summary}</strong>
			<p>Для применения выберите одно устройство в домашней сети. Остальные сохранят свои подключения.</p>
			<button class="kl-btn" onclick={()=>edit('reload')}>Перечитать черновик</button>
		</div>
	{/if}
	</div>
{/if}
<Modal bind:open title={review?'Проверка изменений':titles[kind]} onclose={()=>{review=undefined;input='';file=undefined}}>
	<form class="kl-dialog-form" onsubmit={submit}>
		<div class="kl-dialog-body" inert={busy}>
			{#if review}
				{#if 'list' in review}
					<strong>{review.list.name} · адресов {review.list.entries.length}</strong>
					<p>Повторов — {review.duplicates}. Затронутые правила — {(review.rules??[]).map(x=>nameOf(d.rules,x)).join(', ')||'нет'}.</p>
					<details><summary>Посмотреть адреса</summary><p class="break-words">{review.list.entries.join(', ')}</p></details>
				{:else}
					<strong>{review.source.name}</strong>
					{#each review.changes as x}<p>{changes[x.action]??x.action} · {x.name} {x.transport??''} {x.security??''}</p>{/each}
				{/if}
			{:else if kind==='remove'}
				<p>Удалить «{name}» из черновика? Если объект используется, сначала уберите его из связанных настроек.</p>
			{:else if kind==='reload'}
				<p>Панель загрузит последнюю версию. Отменить прошлое изменение уже не получится.</p>
			{:else if kind==='settings'}
				<FormField for="via" label="Маршрут по умолчанию"><select class="kl-select" id="via" bind:value={settingsVia}>{@render options(actions.slice(0,1))}</select></FormField>
				{@render exceptions()}
			{:else}
				<FormField for="name" label="Название"><input class="kl-input" id="name" bind:value={name} required={kind==='group'||kind==='list'}/></FormField>
				{#if kind==='vpn'}
					<p>Вставьте ссылку VLESS или адрес подписки HTTPS. Перед сохранением проверьте список серверов.</p>

					<FormField for="source" label={id?'Новая ссылка или пустое поле для обновления':'Подписка или ссылка VLESS'}>
						<textarea class="kl-input" id="source" bind:value={input} rows="3"></textarea>
					</FormField>
				{:else if kind==='group'}
					{#each d.servers as s}<label><input type="checkbox" bind:group={group.members} value={s.id} onchange={()=>{if(group.selected===s.id)group.selected=''}}/> {s.name}</label>{/each}
					<FormField for="selected" label="Выбор сервера"><select id="selected" class="kl-select" bind:value={group.selected}><option value="">Первый в группе</option>{@render options(d.servers.filter(s=>group.members.includes(s.id)))}</select></FormField>
				{:else if kind==='list'}
					<FormField for="origin" label="Откуда взять адреса"><select class="kl-select" id="origin" bind:value={origin} onchange={()=>input=''}>
						<option value="text">Ввести вручную</option><option value="url">По ссылке</option><option value="file">Из файла</option>
						{#if id}<option value="refresh">Обновить по сохранённой ссылке</option>{/if}
					</select></FormField>
					{#if origin==='file'}<input type="file" aria-label="Список адресов" onchange={e=>file=e.currentTarget.files?.[0]}/>
					{:else if origin==='url'}

						<input class="kl-input" aria-label="Ссылка на список" type="url" bind:value={input}/>
					{:else if origin==='text'}
						<FormField for="entries" label="Сайты и IP, по одному в строке"><textarea class="kl-input" id="entries" rows="5" bind:value={input}></textarea></FormField>
						<label><input type="checkbox" bind:checked={subdomains}/> Включить поддомены</label>
					{/if}
				{:else}
					<FormField for="scope" label="Для кого"><select class="kl-select" id="scope" bind:value={rule.scope} onchange={()=>{who='';rule.value=''}}>
						<option value="all">Выбранное при применении</option><option value="device">Только указанное устройство</option>
					</select></FormField>
					{#if rule.scope==='device'}
						{#if rule.scope==='device'}<div class="flex flex-wrap gap-2">{#each devices as x}<button class="kl-btn" type="button" onclick={()=>who=x.mac}>{x.ip}</button>{/each}</div>{/if}
						<FormField for="who" label="MAC устройства"><input id="who" class="kl-input" bind:value={who} required/></FormField>
					{/if}
					<label><input type="checkbox" bind:checked={rule.allSites}/> Весь интернет</label>
					{#if rule.allSites}
						<p class="text-muted m-0">Для обязательного VPN оставьте одно правило без исключений. Если сервер перестанет отвечать, устройство потеряет доступ в интернет.</p>
					{/if}
					{#if !rule.allSites}
						{#each d.lists as l}<label><input type="checkbox" bind:group={rule.lists} value={l.id}/> {l.name}</label>{/each}
						<FormField for="extra" label="Отдельные сайты или IP"><textarea id="extra" class="kl-input" placeholder="" bind:value={extra}></textarea></FormField>
						<details><summary>Создать общий список</summary>
							<FormField for="inlineName" label="Название списка"><input id="inlineName" class="kl-input" bind:value={inlineName}/></FormField>
							<FormField for="inline" label="Адреса списка"><textarea id="inline" class="kl-input" bind:value={inline}></textarea></FormField>
						</details>
					{/if}
					<FormField for="via" label="Куда направить"><select class="kl-select" id="via" bind:value={rule.via}>{@render options(outputs)}</select></FormField>
					<details><summary>Дополнительно</summary>
						<div class="flex flex-col gap-3">
							<FormField for="network" label="Протокол"><select class="kl-select" id="network" bind:value={rule.protocol}><option value="">Любой</option><option value="tcp">TCP</option><option value="udp">UDP</option></select></FormField>
							<FormField for="ports" label="Порты"><input id="ports" class="kl-input" placeholder="443, 5000-5500" bind:value={ports}/></FormField>
							{@render exceptions()}
						</div>
					</details>
				{/if}
			{/if}
			{@render problem()}
		</div>
		<div class="kl-dialog-footer">
			<button class="kl-btn" type="button" disabled={busy} onclick={()=>{if(review)review=undefined;else open=false;error=''}}>{review?'Назад':'Отмена'}</button>
			<button class="kl-btn" class:kl-btn-danger={kind==='remove'} class:kl-btn-primary={kind!=='remove'} disabled={busy}>
				{busy?'Подождите…':review?'Подтвердить':kind==='reload'?'Загрузить':kind==='remove'?'Удалить':kind==='vpn'||kind==='list'?'Проверить':'Сохранить'}
			</button>
		</div>
	</form>
</Modal>
{#snippet exceptions()}
	<FormField for="except" label="Исключения"><textarea class="kl-input" id="except" bind:value={except}></textarea></FormField>
{/snippet}
