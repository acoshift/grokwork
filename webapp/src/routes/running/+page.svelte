<script lang="ts">
	import { path } from '#lib/api.ts';
	import { device } from '#lib/device.svelte.ts';
	import { person, plural } from '#lib/format.ts';
	import { to } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import { newestRuns, runPath } from '#lib/runs.ts';
	import type { ActiveRun, DeployBoard, DeployLane } from '#lib/types.ts';
	import { Empty, Page, Section, State, WorkRow } from '#lib/ui/index.ts';
	import { shell } from '#lib/ui/shell.svelte.ts';
	import RunRows from '#lib/views/RunRows.svelte';

	const isChat = (r: ActiveRun) => r.sessionKind === 'project_agent';
	// The latest deploy of each lane, where it has not ended.
	const board = new Resource<DeployBoard>(() => '/deploys', { live: ['deploy'] });
	const STATES: Record<string, string> = { pending: 'Waits for its turn', running: 'Running', cancelling: 'Stopping' };
	const deploys = $derived((board.data?.lanes ?? []).filter((l) => l.latestRunId && STATES[l.latestStatus ?? '']));
	const name = (l: DeployLane) => [l.service || l.project, l.env].filter(Boolean).join(' to ');
</script>

<Page title="Running" subtitle={shell.projects?.data && shell.running ? plural(shell.running, 'run') : undefined} back={device.phone ? '/more' : undefined}>
	{#if shell.projects}
		<State of={shell.projects}>
			{#snippet children(data)}
				{const runs = $derived(data.runs ?? [])}
				{const chats = $derived(newestRuns(runs.filter(isChat)))}
				{const sessions = $derived(runs.filter((r) => !isChat(r)))}
				{#if runs.length}
					<Section>
						<RunRows runs={sessions} project />
						{#each chats as r (r.sessionId)}
							<WorkRow href={to(runPath(r))} title="Your {r.project} agent" status={r.activity || 'Working'} tone="active" note={r.queueLen ? `${plural(r.queueLen, 'message waits', 'messages wait')}` : undefined} who={person(r.startedByName, r.startedById)} when={r.elapsed} />
						{/each}
					</Section>
				{:else if !deploys.length}
					<Empty title="Nothing is running" text="Sessions show here while the agent is working on them." />
				{/if}
				{#if deploys.length}
					<Section title="Deploys" count={deploys.length}>
						{#each deploys as l (`${l.project}|${l.repo}|${l.service}|${l.env}`)}
							<WorkRow href={to(path('projects', l.project, 'deploys', l.latestRunId!))} title={name(l)} status={STATES[l.latestStatus!]} tone="active" where={l.project} />
						{/each}
					</Section>
				{/if}
			{/snippet}
		</State>
	{/if}
</Page>
