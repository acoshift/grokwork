<script lang="ts">
	import { page } from '$app/state';
	import FolderBoard from '#lib/views/FolderBoard.svelte';
</script>

{#key page.params.project}<FolderBoard project={page.params.project!} />{/key}
