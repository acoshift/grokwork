<script lang="ts">
	import { page } from '$app/state';
	import { path } from '#lib/api.ts';
	import { me } from '#lib/me.svelte.ts';
	import { open, param } from '#lib/nav.ts';
	import { Page } from '#lib/ui/index.ts';
	import FolderFileView from '#lib/views/FolderFileView.svelte';
	const project = $derived(page.params.project!);
	const list = $derived(path('projects', project, 'folder'));
</script>

<Page title={param('path').split('/').pop() ?? ''} subtitle={project} inline back={list}>
	{#key page.url.href}<FolderFileView {project} file={param('path')} canWrite={me.isAdmin} ongone={() => open(list)} />{/key}
</Page>
