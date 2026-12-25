<script lang="ts">
	import { page } from '$app/state';
	import ActionsBoard from '#lib/views/ActionsBoard.svelte';
</script>

{#key page.params.project}<ActionsBoard project={page.params.project!} />{/key}
