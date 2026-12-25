<script lang="ts">
	import { device } from '#lib/device.svelte.ts';
	import { person, plural } from '#lib/format.ts';
	import { newestRuns, runName, runPath } from '#lib/runs.ts';
	import type { ActiveRun } from '#lib/types.ts';
	import { Board, Empty, Page, State, type Col } from '#lib/ui/index.ts';
	import { shell } from '#lib/ui/shell.svelte.ts';

	const cols: Col<ActiveRun>[] = [
		{ label: 'Session', width: 46, text: runName },
		{ label: 'Project', width: 18, text: (r) => r.project },
		{ label: 'Started by', width: 16, text: (r) => person(r.startedByName, r.startedById) },
		{ label: 'Running for', width: 11, text: (r) => r.elapsed, sort: (r) => -Date.parse(r.startedAt ?? '') },
		{ label: 'Queue', width: 9, text: (r) => (r.queueLen ? String(r.queueLen) : undefined), sort: (r) => r.queueLen ?? 0, list: (r) => (r.queueLen ? `${r.queueLen} queued` : undefined) }
	];
</script>

<Page title="Running" flush back={device.phone ? '/more' : undefined} status={shell.projects?.data ? plural(shell.running, 'run') : ' '}>
	{#if shell.projects}
		<State of={shell.projects}>
			{#snippet children(data)}
				{#if data.runs?.length}
					<Board label="Running sessions" rows={newestRuns(data.runs)} {cols} key={(r) => r.sessionId} href={runPath} />
				{:else}
					<Empty icon="play" title="Nothing is running" text="Sessions show here while the agent is working on them." />
				{/if}
			{/snippet}
		</State>
	{/if}
</Page>
