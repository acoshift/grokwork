<script lang="ts">
	import { page } from '$app/state';
	import PRView from '#lib/views/PRView.svelte';
	const p = $derived(page.params as { owner: string; repo: string; n: string });
</script>

{#key `${p.owner}/${p.repo}/${p.n}`}<PRView {...p} />{/key}
