<script lang="ts">
	import { onMount } from 'svelte';
	import { request } from '$lib/api';
	import Modal from '$lib/components/ui/Modal.svelte';
	import MoreMenu from '$lib/components/ui/MoreMenu.svelte';
	import FormField from '$lib/components/patterns/FormField.svelte';

	type Device = {ip:string; mac:string};
	type State = {active:number; running:boolean; installed:boolean; mac?:string; strict?:boolean;
		dual?:boolean; devices?:Device[]; clients:Device[]; warning:string; remaining?:number};
	let {revision,devices=$bindable(),busy}:{revision:number;devices:Device[];busy:boolean}=$props();
	let runtime=$state<State>();
	let selected=$state('');
	let pending=$state(false);
	let error=$state('');
	let open=$state(false);
	let stopping=$state(false);
	let seconds=$state(0);
	const url='/api/modules/routing/runtime';

	async function update(mode?:'apply'|'confirm'|'cancel'|'stop'){
		if(pending)return;
		pending=true;
		open=false;
		error='';
		try{
			const next=await request<State>(url,mode?{method:'POST',body:JSON.stringify({
				mode,mac:selected,revision,active:runtime?.active??0
			})}:{});
			runtime=next;
			devices=next.clients;
			if(!selected)selected=next.mac??'';
			seconds=next.remaining??0;
		}catch(e){
			error=e instanceof Error?e.message:'Обновите страницу и проверьте состояние маршрута.';
		}finally{pending=false}
	}
	onMount(()=>{
		void update();
		const clock=setInterval(()=>{
			if(seconds>0 && !pending && --seconds===0)void update();
		},1000);
		return ()=>clearInterval(clock);
	});
</script>

<section class="kl-card p-4 mb-4 flex flex-col gap-3" aria-label="Маршрут устройства">
	{#if runtime}
		<div class="flex flex-wrap gap-3 justify-between items-center">
			<div><strong>{runtime.running?'Работает версия '+runtime.active:runtime.active?'Ядро остановлено':'Маршрутизация выключена'}</strong>
				{#if runtime.active}
					<p class="text-muted m-0">{runtime.mac} · {runtime.dual?'IPv4 и IPv6':'Только IPv4'} · {runtime.strict?'Обязательный VPN':'По правилам'}</p>
				{/if}
			</div>
			<MoreMenu label="Действия с маршрутом">
				<button class="kl-more-menu-item" disabled={pending} onclick={()=>update()}>Обновить состояние</button>
				<button class="kl-more-menu-item" disabled={busy||pending||(!runtime.active&&!runtime.warning)} onclick={()=>{stopping=true;open=true}}>Остановить</button>
			</MoreMenu>
		</div>
		{#if runtime.warning}<p role="alert">{runtime.warning}</p>{/if}
		{#if runtime.remaining}
			<strong>Откройте нужный сайт на устройстве. До отмены осталось {seconds} с.</strong>
			<div class="flex flex-wrap gap-2">
				<button class="kl-btn kl-btn-primary" disabled={pending} onclick={()=>update('confirm')}>Всё работает, сохранить</button>
				<button class="kl-btn" disabled={pending} onclick={()=>update('cancel')}>Вернуть как было</button>
			</div>
		{:else if !runtime.installed}
			<a href="/settings?tab=components">Установить ядро sing-box-lx</a>
		{:else}
			<div class="flex flex-wrap gap-3 items-end">
				<div class="flex-1 min-w-0">
					<FormField for="routing-client" label="Устройство для подключения" hint="В списке видны недавно подключённые устройства с IPv4. Сверьте адрес с домашней сетью в панели роутера.">
						<select id="routing-client" class="kl-select" bind:value={selected}>
							<option value="">Выберите устройство</option>
							{#each devices as item}<option value={item.mac}>{item.ip} · {item.mac}</option>{/each}
						</select>
					</FormField>
				</div>
				<button class="kl-btn" disabled={pending} onclick={()=>update()}>Обновить</button>
				<button class="kl-btn kl-btn-primary" disabled={busy||pending||!revision||!selected} onclick={()=>{stopping=false;open=true}}>Применить</button>
			</div>
		{/if}
	{:else if !pending}
		<button class="kl-btn" onclick={()=>update()}>Повторить</button>
	{/if}
	{#if pending}<p role="status">Проверяем настройки…</p>{/if}
	{#if error}<p class="text-danger break-words" role="alert">{error}</p>{/if}
</section>
<Modal bind:open title={stopping?'Остановить маршрутизацию?':'Применить черновик '+revision+'?'}>
	<div class="kl-dialog-body">
		{#if stopping}
			<p>Устройство вернётся к прежнему подключению без защиты VPN. Черновик сохранится.</p>
		{:else}
			<p>Правила будут действовать для устройства {selected}. Если раньше было выбрано другое устройство, оно вернётся к прежнему подключению.</p>
			<p>Проверьте связь и подтвердите изменения в течение 90 секунд. Без подтверждения вернутся прежние настройки.</p>
		{/if}
	</div>
	<div class="kl-dialog-footer">
		<button class="kl-btn" onclick={()=>open=false}>Отмена</button>
		<button class="kl-btn kl-btn-primary" disabled={pending} onclick={()=>update(stopping?'stop':'apply')}>{stopping?'Остановить':'Включить на 90 секунд'}</button>
	</div>
</Modal>
