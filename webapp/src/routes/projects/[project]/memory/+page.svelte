<script lang="ts">
	import { page } from '$app/state';
	import MemoryBoard from '#lib/views/MemoryBoard.svelte';
</script>

{#key page.params.project}<MemoryBoard project={page.params.project!} />{/key}
