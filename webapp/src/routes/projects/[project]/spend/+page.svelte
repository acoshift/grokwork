<script lang="ts">
	import { page } from '$app/state';
	import SpendReport from '#lib/views/SpendReport.svelte';
</script>

{#key page.params.project}<SpendReport project={page.params.project!} />{/key}
