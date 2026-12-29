<script lang="ts">
	import { page } from '$app/state';
	import ChecksBoard from '#lib/views/ChecksBoard.svelte';
</script>

{#key page.params.project}<ChecksBoard project={page.params.project!} />{/key}
