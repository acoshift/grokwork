<script lang="ts">
	import { page } from '$app/state';
	import ProjectDeploys from '#lib/views/ProjectDeploys.svelte';
</script>

{#key page.params.project}<ProjectDeploys project={page.params.project!} />{/key}
