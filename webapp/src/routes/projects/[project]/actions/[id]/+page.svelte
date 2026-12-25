<script lang="ts">
	import { page } from '$app/state';
	import { path } from '#lib/api.ts';
	import { Page } from '#lib/ui/index.ts';
	import ActionRunView from '#lib/views/ActionRunView.svelte';
	import { repoParam } from '#lib/views/repo.ts';
	const project = $derived(page.params.project!);
</script>

<Page title="Run" subtitle={project} inline back={path('projects', project, 'actions')}>
	{#key page.url.href}<ActionRunView {project} id={page.params.id!} {...repoParam()} />{/key}
</Page>
