<script lang="ts">
	import { page } from '$app/state';
	import { path } from '#lib/api.ts';
	import DiffPage from '#lib/views/DiffPage.svelte';
	const at = $derived(path('prs', page.params.owner!, page.params.repo!, page.params.n!));
</script>

<DiffPage title="Changes" subtitle="{page.params.owner}/{page.params.repo}#{page.params.n}" back={at} path={at + '/diff'} review="pr:{page.params.owner}/{page.params.repo}#{page.params.n}" />
