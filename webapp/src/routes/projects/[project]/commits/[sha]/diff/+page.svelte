<script lang="ts">
	import { page } from '$app/state';
	import { path } from '#lib/api.ts';
	import DiffPage from '#lib/views/DiffPage.svelte';
	import { repoParam } from '#lib/views/repo.ts';
	const at = $derived(path('projects', page.params.project!, 'commits', page.params.sha!));
</script>

<DiffPage title={page.params.sha!.slice(0, 7)} subtitle={page.params.project} back={at} path={at + '/diff'} review="c:{page.params.sha}" query={repoParam()} />
