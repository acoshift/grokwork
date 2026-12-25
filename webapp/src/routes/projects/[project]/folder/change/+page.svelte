<script lang="ts">
	import { page } from '$app/state';
	import { path, withQuery } from '#lib/api.ts';
	import { me } from '#lib/me.svelte.ts';
	import { param } from '#lib/nav.ts';
	import { Page } from '#lib/ui/index.ts';
	import FolderChangeView from '#lib/views/FolderChangeView.svelte';
	const project = $derived(page.params.project!);
	const list = $derived(path('projects', project, 'folder'));
</script>

<Page title={'Change'} subtitle={project} inline back={withQuery(list, { show: 'history' })}>
	{#key page.url.href}<FolderChangeView {project} id={param('id')} canWrite={me.isAdmin} />{/key}
</Page>
