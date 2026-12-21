<script>
	import Topbar from '$lib/components/layout/Topbar.svelte';
	import Sidebar from '$lib/components/layout/Sidebar.svelte';
	import PageHeader from '$lib/components/layout/PageHeader.svelte';
	import Demo from '$lib/mockup/Demo.svelte';
	import config from './mockup.json';
	import { ui } from '$lib/ui.svelte';
	import { theme } from '$lib/theme.svelte';
	import { onMount } from 'svelte';
	let mobileOpen = $state(false), message = $state(''), timer;
	function hint(text){message=text; clearTimeout(timer); timer=setTimeout(()=>message='',2300)}
	onMount(()=>{
		const notify=e=>hint(e.detail);
		document.addEventListener('mockup-message',notify);
		const stop=theme.init();
		return ()=>{stop();document.removeEventListener('mockup-message',notify)}
	});
	function intercept(e){
		const a=e.target.closest('a');
		if(!a)return;
		e.preventDefault();mobileOpen=false;
		if(a.getAttribute('href')!==config.route)hint('В макете доступен только выбранный раздел.');
	}
</script>
<svelte:window onclick={intercept}/>
<div class="kl-shell" class:is-collapsed={ui.sidebarCollapsed}>
	<Topbar bind:mobileOpen headerFull="Keenetic Ultra" headerShort="Ultra" loginLabel="Дом"/>
	<Sidebar bind:mobileOpen onOpenSupport={()=>hint('В макете доступен только выбранный раздел.')}/>
	<main class="kl-main"><div class="kl-container">
		<PageHeader title={config.title} subtitle={config.subtitle}/>
		<Demo state={new URLSearchParams(location.search).get('state') ?? 'ready'}/>
	</div></main>
</div>
{#if message}<div role="status" class="kl-card fixed bottom-5 right-5 p-4 z-50">{message}</div>{/if}
