<script lang="ts">
	import { page } from '$app/state';
	import CommitsBoard from '#lib/views/CommitsBoard.svelte';
</script>

{#key page.params.project}<CommitsBoard project={page.params.project!} />{/key}
