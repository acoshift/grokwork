<script lang="ts">
	import { page } from '$app/state';
	import IssuesBoard from '#lib/views/IssuesBoard.svelte';
</script>

{#key page.params.project}<IssuesBoard project={page.params.project!} />{/key}
