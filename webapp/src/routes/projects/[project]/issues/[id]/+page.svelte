<script lang="ts">
	import { page } from '$app/state';
	import { path } from '#lib/api.ts';
	import { Page } from '#lib/ui/index.ts';
	import IssueView from '#lib/views/IssueView.svelte';
	import { repoParam } from '#lib/views/repo.ts';
	const project = $derived(page.params.project!);
</script>

<Page title="#{page.params.id}" subtitle={project} inline back={path('projects', project, 'issues')}>
	{#key page.url.href}<IssueView {project} n={page.params.id!} {...repoParam()} />{/key}
</Page>
