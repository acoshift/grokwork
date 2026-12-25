<script lang="ts">
	import { page } from '$app/state';
	import ErrorsBoard from '#lib/views/ErrorsBoard.svelte';
</script>

{#key page.params.project}<ErrorsBoard project={page.params.project!} />{/key}
