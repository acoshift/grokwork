<script lang="ts">
	import { title, person } from '#lib/format.ts';
	import { sessionPath, to } from '#lib/nav.ts';
	import type { BoundSession } from '#lib/types.ts';
	import { Row, Section, Status } from '#lib/ui/index.ts';
	let { sessions }: { sessions?: BoundSession[] } = $props();
	const kinds: Record<string, string> = { pr_review: 'review', imported_pr: 'imported' };
</script>

{#if sessions?.length}
	<Section title="Sessions">
		{#each sessions as s (s.sessionId)}
			<Row href={to(sessionPath(s.sessionId))} title={title(s.goal, s.sessionId)}>
				{#snippet meta()}
					{#if s.busy}<Status text="running" />{:else}<Status text={s.label} />{/if}
					{#if kinds[s.sessionKind ?? '']}<span>{kinds[s.sessionKind!]}</span>{/if}
					{#if s.ownerName || s.ownerId}<span>{person(s.ownerName, s.ownerId)}</span>{/if}
				{/snippet}
			</Row>
		{/each}
	</Section>
{/if}
