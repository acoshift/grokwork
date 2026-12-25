<script lang="ts">
	import { page } from '$app/state';
	import { path } from '#lib/api.ts';
	import { Page } from '#lib/ui/index.ts';
	import DeployRunView from '#lib/views/DeployRunView.svelte';
	const project = $derived(page.params.project!);
</script>

<Page title="Deploy" subtitle={project} inline back={path('projects', project, 'deploys')}>
	{#key page.url.href}<DeployRunView {project} id={page.params.id!} />{/key}
</Page>
