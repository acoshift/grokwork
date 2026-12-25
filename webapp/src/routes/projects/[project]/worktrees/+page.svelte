<script lang="ts">
	import { page } from '$app/state';
	import WorktreesBoard from '#lib/views/WorktreesBoard.svelte';
</script>

{#key page.params.project}<WorktreesBoard project={page.params.project!} />{/key}
