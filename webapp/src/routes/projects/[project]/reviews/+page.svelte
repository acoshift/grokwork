<script lang="ts">
	import { page } from '$app/state';
	import ReviewsBoard from '#lib/views/ReviewsBoard.svelte';
</script>

{#key page.params.project}<ReviewsBoard project={page.params.project} />{/key}
