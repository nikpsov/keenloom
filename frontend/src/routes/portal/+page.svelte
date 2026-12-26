<script lang="ts">
	import HubWorkspace from '$lib/features/hub/HubWorkspace.svelte';
</script>

<svelte:head>
	<title>Быстрый доступ · Keenloom</title>
	<link rel="manifest" href="/portal.webmanifest" />
	<meta name="apple-mobile-web-app-capable" content="yes" />
	<meta name="apple-mobile-web-app-title" content="Хаб Keenloom" />
</svelte:head>

<HubWorkspace portal />
