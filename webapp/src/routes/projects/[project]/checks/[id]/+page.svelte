<script lang="ts">
	import { page } from '$app/state';
	import ChecksRunView from '#lib/views/ChecksRunView.svelte';
</script>

{#key page.params.id}<ChecksRunView project={page.params.project!} id={page.params.id!} />{/key}
