<script lang="ts">
	import { page } from '$app/state';
	import { path } from '#lib/api.ts';
	import { Page } from '#lib/ui/index.ts';
	import ErrorView from '#lib/views/ErrorView.svelte';
	import { param } from '#lib/nav.ts';
	const project = $derived(page.params.project!);
</script>

<Page title="Error" subtitle={project} inline back={path('projects', project, 'errors')}>
	{#key page.url.href}<ErrorView {project} src={page.params.src!} id={page.params.id!} location={param('location')} name={param('name')} />{/key}
</Page>
