<script lang="ts">
	import { page } from '$app/state';
	import NewDeploy from '#lib/views/NewDeploy.svelte';
</script>

{#key page.url.href}<NewDeploy project={page.params.project!} />{/key}
