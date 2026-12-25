<script lang="ts">
	import { person } from '#lib/format.ts';
	import { to } from '#lib/nav.ts';
	import { newestRuns, runName, runPath } from '#lib/runs.ts';
	import type { ActiveRun } from '#lib/types.ts';
	import { Row, Status } from '#lib/ui/index.ts';

	/** runs come from the project list: only those carry a name and who started them. */
	let { runs, project = false }: { runs: ActiveRun[]; project?: boolean } = $props();
</script>

{#each newestRuns(runs) as r (r.sessionId)}
	{const by = $derived(person(r.startedByName, r.startedById))}
	<Row href={to(runPath(r))} title={runName(r)} trail={r.elapsed}>
		{#snippet meta()}
			<Status text="running" />
			{#if project && r.project}<span>{r.project}</span>{/if}
			{#if by}<span>{by}</span>{/if}
			{#if r.queueLen}<span>{r.queueLen} queued</span>{/if}
			{#if r.activity}<span>{r.activity}</span>{/if}
		{/snippet}
	</Row>
{/each}
