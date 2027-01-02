<script lang="ts">
	import { ago, exact, label, person, plural, sha7 } from '#lib/format.ts';
	import { prPath, to } from '#lib/nav.ts';
	import type { CaseEvent } from '#lib/types.ts';
	import { Row, Section, Status } from '#lib/ui/index.ts';
	import { resolution } from './case.ts';
	let { events }: { events: CaseEvent[] } = $props();

	function name(e: CaseEvent): string {
		switch (e.kind) {
			case 'run':
				return (e.count ?? 1) > 1 ? plural(e.count, 'message') + ' to the agent' : 'Message to the agent';
			case 'opened':
				return 'Case opened';
			case 'replied':
				return 'First reply to the customer';
			case 'answered':
				return 'Marked as answered';
			case 'escalated':
				return 'Escalated to engineering';
			case 'pr':
				return `Pull request #${e.number} opened`;
			case 'shipped':
				return 'Fix pushed to the main branch';
			case 'reopened':
				return 'Case reopened';
			case 'closed':
				return e.resolution ? `Case closed: ${resolution(e.resolution).toLowerCase()}` : 'Case closed';
		}
		return label(e.kind);
	}
</script>

<Section title="What happened">
	{#each events as e, i (i)}
		<Row title={name(e)} href={e.kind === 'pr' && e.owner && e.repo ? to(prPath(e.owner, e.repo, e.number)) : undefined}>
			{#snippet meta()}
				{#if e.by}<span>{person(e.by)}</span>{/if}
				<span title={exact(e.at)}>{ago(e.at, true)}</span>
				{#if e.sha}<span class="mono">{sha7(e.sha)}</span>{/if}
				{#if e.status === 'error'}<Status text="failed" />{:else if e.status === 'cancelled'}<Status text="cancelled" />{/if}
			{/snippet}
		</Row>
	{/each}
</Section>
