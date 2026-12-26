<script lang="ts">
	import { page } from '$app/state';
	import { path } from '#lib/api.ts';
	import { sessionPath } from '#lib/nav.ts';
	import DiffPage from '#lib/views/DiffPage.svelte';
	const at = $derived(path('sessions', page.params.id!));
</script>

<DiffPage title="Changes" back={sessionPath(page.params.id!)} path={at + '/diff'} review="s:{page.params.id}" />
