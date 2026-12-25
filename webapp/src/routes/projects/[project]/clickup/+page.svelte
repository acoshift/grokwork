<script lang="ts">
	import { page } from '$app/state';
	import TicketsBoard from '#lib/views/TicketsBoard.svelte';
</script>

{#key page.params.project}<TicketsBoard project={page.params.project!} kind="clickup" />{/key}
