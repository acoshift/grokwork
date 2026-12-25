<script lang="ts">
	import { page } from '$app/state';
	import ShipBoard from '#lib/views/ShipBoard.svelte';
</script>

{#key page.params.project}<ShipBoard project={page.params.project} />{/key}
