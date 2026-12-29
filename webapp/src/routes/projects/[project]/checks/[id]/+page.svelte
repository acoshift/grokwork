<script lang="ts">
	import { page } from '$app/state';
	import { path } from '#lib/api.ts';
	import { Page } from '#lib/ui/index.ts';
	import ChecksRunView from '#lib/views/ChecksRunView.svelte';
	const project = $derived(page.params.project!);
</script>

<Page title="Checks" subtitle={project} inline back={path('projects', project, 'checks')}>
	{#key page.params.id}<ChecksRunView {project} id={page.params.id!} />{/key}
</Page>
