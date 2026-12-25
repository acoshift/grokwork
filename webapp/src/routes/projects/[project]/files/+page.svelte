<script lang="ts">
	import { page } from '$app/state';
	import FilesBrowser from '#lib/views/FilesBrowser.svelte';
</script>

{#key page.params.project}<FilesBrowser project={page.params.project!} />{/key}
