<script lang="ts">
	import { page } from '$app/state';
	import DeployRunView from '#lib/views/DeployRunView.svelte';
</script>

{#key page.url.href}<DeployRunView project={page.params.project!} id={page.params.id!} />{/key}
