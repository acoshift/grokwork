<script lang="ts">
	import { page } from '$app/state';
	import { path } from '#lib/api.ts';
	import { Page } from '#lib/ui/index.ts';
	import CommitView from '#lib/views/CommitView.svelte';
	import { repoParam } from '#lib/views/repo.ts';
	const project = $derived(page.params.project!);
</script>

<Page title={page.params.sha!.slice(0, 7)} subtitle={project} inline back={path('projects', project, 'commits')}>
	{#key page.url.href}<CommitView {project} sha={page.params.sha!} {...repoParam()} />{/key}
</Page>
