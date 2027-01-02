<script lang="ts">
	import { page } from '$app/state';
	import { path } from '#lib/api.ts';
	import { me } from '#lib/me.svelte.ts';
	import { open, param } from '#lib/nav.ts';
	import FolderFileView from '#lib/views/FolderFileView.svelte';
	const project = $derived(page.params.project!);
</script>

{#key page.url.href}<FolderFileView {project} file={param('path')} canWrite={me.isAdmin} ongone={() => open(path('projects', project, 'folder'))} />{/key}
