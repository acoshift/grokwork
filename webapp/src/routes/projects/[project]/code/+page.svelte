<script lang="ts">
	import { page } from '$app/state';
	import CodeBrowser from '#lib/views/CodeBrowser.svelte';
</script>

{#key page.params.project}<CodeBrowser project={page.params.project!} />{/key}
