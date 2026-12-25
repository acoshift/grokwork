<script lang="ts">
	import { page } from '$app/state';
	import StartSession from '#lib/views/StartSession.svelte';
</script>

{#key page.params.project}<StartSession project={page.params.project} />{/key}
