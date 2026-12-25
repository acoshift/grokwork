<script lang="ts">
	import { page } from '$app/state';
	import SessionView from '#lib/views/SessionView.svelte';
	const id = $derived(page.params.id!);
</script>

{#key id}<SessionView {id} project={page.url.searchParams.get('project') ?? ''} />{/key}
