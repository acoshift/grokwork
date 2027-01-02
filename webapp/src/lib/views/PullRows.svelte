<script lang="ts">
	import { refName } from '#lib/format.ts';
	import { fromServer, prPath, to } from '#lib/nav.ts';
	import { trackedWork } from '#lib/slashes.ts';
	import type { TrackedPR } from '#lib/types.ts';
	import { WorkRow } from '#lib/ui/index.ts';
	// The pull requests of a session or a case, as rows for a Section.
	let { prs }: { prs: TrackedPR[] } = $props();
</script>

{#each prs as pr (pr.url || pr.number)}
	<WorkRow href={pr.owner && pr.repo ? to(prPath(pr.owner, pr.repo, pr.number)) : fromServer(pr.url) || undefined} title={pr.title || `#${pr.number}`} work={trackedWork(pr)} where={refName(pr.repo, pr.number)} />
{/each}
