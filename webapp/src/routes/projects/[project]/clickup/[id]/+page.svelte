<script lang="ts">
	import { page } from '$app/state';
	import TicketView from '#lib/views/TicketView.svelte';
</script>

{#key page.url.href}<TicketView project={page.params.project!} kind="clickup" id={page.params.id!} />{/key}
