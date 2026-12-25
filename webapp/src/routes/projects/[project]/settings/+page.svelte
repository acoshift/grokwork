<script lang="ts">
	import { page } from '$app/state';
	import ProjectConfig from '#lib/config/ProjectConfig.svelte';
</script>

{#key page.params.project}<ProjectConfig project={page.params.project!} />{/key}
