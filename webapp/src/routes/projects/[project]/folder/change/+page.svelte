<script lang="ts">
	import { page } from '$app/state';
	import { me } from '#lib/me.svelte.ts';
	import { param } from '#lib/nav.ts';
	import FolderChangeView from '#lib/views/FolderChangeView.svelte';
</script>

{#key page.url.href}<FolderChangeView project={page.params.project!} id={param('id')} canWrite={me.isAdmin} />{/key}
