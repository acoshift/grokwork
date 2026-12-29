<script lang="ts">
	import { page } from '$app/state';
	import { path } from '#lib/api.ts';
	import { open } from '#lib/nav.ts';
	import { Page } from '#lib/ui/index.ts';
	import ScheduleView from '#lib/views/ScheduleView.svelte';
	const project = $derived(page.params.project!);
	const list = $derived(path('projects', project, 'schedules'));
</script>

<Page title="Schedule" subtitle={project} inline back={list}>
	{#key page.params.id}<ScheduleView {project} id={page.params.id!} ongone={() => open(list)} />{/key}
</Page>
