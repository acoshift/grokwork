<script lang="ts">
	import { page } from '$app/state';
	import CasesBoard from '#lib/views/CasesBoard.svelte';
</script>

{#key page.params.project}<CasesBoard project={page.params.project} />{/key}
