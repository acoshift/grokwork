<script lang="ts">
	import { page } from '$app/state';
	import { param } from '#lib/nav.ts';
	import ErrorView from '#lib/views/ErrorView.svelte';
</script>

{#key page.url.href}<ErrorView project={page.params.project!} src={page.params.src!} id={page.params.id!} location={param('location')} name={param('name')} />{/key}
