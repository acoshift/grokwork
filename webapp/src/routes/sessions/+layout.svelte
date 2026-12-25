<script lang="ts">
	import { page } from '$app/state';
	import SessionsFrame from '#lib/views/SessionsFrame.svelte';
	let { children } = $props();
	const wide = $derived(page.route.id === '/sessions/[id]/diff');
</script>

{#if wide}{@render children()}{:else}<SessionsFrame project={page.url.searchParams.get('project') ?? ''} selected={page.params.id}>{@render children()}</SessionsFrame>{/if}
