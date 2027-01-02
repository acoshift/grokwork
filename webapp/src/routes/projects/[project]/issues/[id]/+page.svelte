<script lang="ts">
	import { page } from '$app/state';
	import IssueView from '#lib/views/IssueView.svelte';
	import { repoParam } from '#lib/views/repo.ts';
</script>

{#key page.url.href}<IssueView project={page.params.project!} n={page.params.id!} {...repoParam()} />{/key}
