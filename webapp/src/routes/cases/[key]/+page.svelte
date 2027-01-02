<script lang="ts">
	import { page } from '$app/state';
	import CaseView from '#lib/views/CaseView.svelte';
	const key = $derived(page.params.key!);
</script>

{#key key}<CaseView id={key} />{/key}
