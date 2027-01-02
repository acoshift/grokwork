<script lang="ts">
	import { person, refName } from '#lib/format.ts';
	import { to } from '#lib/nav.ts';
	import { newestRuns, runName, runPath } from '#lib/runs.ts';
	import { leadPR, runWork } from '#lib/slashes.ts';
	import type { ActiveRun } from '#lib/types.ts';
	import { WorkRow } from '#lib/ui/index.ts';

	/** runs come from the project list: only those carry a name and who started them. */
	let { runs, project = false }: { runs: ActiveRun[]; project?: boolean } = $props();
	function where(r: ActiveRun) {
		const pr = leadPR(r.prs);
		return pr?.number ? refName(pr.repo || r.project, pr.number) : project ? r.project : undefined;
	}
</script>

{#each newestRuns(runs) as r (r.sessionId)}
	<WorkRow href={to(runPath(r))} title={runName(r)} work={runWork(r)} note={r.queueLen ? `${r.queueLen} queued` : undefined} where={where(r)} who={person(r.startedByName, r.startedById)} when={r.elapsed} />
{/each}
