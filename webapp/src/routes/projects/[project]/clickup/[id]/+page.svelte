<script lang="ts">
	import { page } from '$app/state';
	import { path } from '#lib/api.ts';
	import { Page } from '#lib/ui/index.ts';
	import TicketView from '#lib/views/TicketView.svelte';
	const project = $derived(page.params.project!);
</script>

<Page title={page.params.id!} subtitle={project} inline back={path('projects', project, 'clickup')}>
	{#key page.url.href}<TicketView {project} kind="clickup" id={page.params.id!} />{/key}
</Page>
