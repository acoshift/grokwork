<script lang="ts">
	import { setParam } from '#lib/nav.ts';
	import type { GitHubRepoRef } from '#lib/types.ts';
	import { Pop } from '#lib/ui/index.ts';
	import { repoParam, repoSlug } from './repo';
	// Which repository of a project with several. Kept in the address as
	// ?repo=owner/name; nothing shows when there is one.
	let { repos, shown }: { repos?: GitHubRepoRef[]; shown?: string } = $props();
	const now = $derived(repoParam());
	const slugs = $derived((repos ?? []).map((r) => `${r.owner}/${r.repo}`));
</script>

{#if slugs.length > 1}
	<Pop label="Repository" options={slugs} value={repoSlug(now.owner, now.repo) || shown || slugs[0]} onpick={(v) => setParam('repo', v)} />
{/if}
