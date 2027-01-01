<script lang="ts">
	import { fromServer, prPath, to } from '#lib/nav.ts';
	import type { TrackedPR } from '#lib/types.ts';
	import { Row, Status } from '#lib/ui/index.ts';
	// The pull requests of a session or a case, as rows for a Section.
	let { prs }: { prs: TrackedPR[] } = $props();
</script>

{#each prs as pr (pr.url || pr.number)}
	<Row href={pr.owner && pr.repo ? to(prPath(pr.owner, pr.repo, pr.number)) : fromServer(pr.url) || undefined} external={!(pr.owner && pr.repo)} title={pr.title || `#${pr.number}`}>
		{#snippet meta()}<span class="mono">#{pr.number}</span><Status text={pr.isDraft ? 'draft' : pr.state} />{#if pr.failing}<Status text="CI failing" />{/if}{/snippet}
	</Row>
{/each}
