<script lang="ts">
	import { page } from '$app/state';
	import { path } from '#lib/api.ts';
	import { open, param } from '#lib/nav.ts';
	import NoteView from '#lib/views/NoteView.svelte';
	const project = $derived(page.params.project!);
	const list = $derived(path('projects', project, 'memory'));
</script>

{#key page.url.href}<NoteView {project} name={page.params.name!} trashed={Number(param('revision')) || undefined} ongone={() => open(list)} />{/key}
