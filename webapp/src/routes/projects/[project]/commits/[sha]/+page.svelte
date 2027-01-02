<script lang="ts">
	import { page } from '$app/state';
	import CommitView from '#lib/views/CommitView.svelte';
	import { repoParam } from '#lib/views/repo.ts';
</script>

{#key page.url.href}<CommitView project={page.params.project!} sha={page.params.sha!} {...repoParam()} />{/key}
