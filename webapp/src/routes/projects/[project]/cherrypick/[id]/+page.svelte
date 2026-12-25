<script lang="ts">
	import { page } from '$app/state';
	import CherryPick from '#lib/views/CherryPick.svelte';
</script>

{#key page.params.project}<CherryPick project={page.params.project!} id={page.params.id!} />{/key}
