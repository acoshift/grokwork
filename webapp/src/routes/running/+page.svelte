<script lang="ts">
	import { path } from '#lib/api.ts';
	import { device } from '#lib/device.svelte.ts';
	import { ago, person, refName } from '#lib/format.ts';
	import { to } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import { newestRuns, runName, runPath } from '#lib/runs.ts';
	import { runWork } from '#lib/slashes.ts';
	import type { ActiveRun, ChecksRun, DeployProgress, RunningList } from '#lib/types.ts';
	import { Empty, Page, Section, State, WorkRow } from '#lib/ui/index.ts';
	import { checksEnded, took } from '#lib/views/checks.ts';

	type Checks = ChecksRun;
	const list = new Resource<RunningList>(() => '/running', { live: ['dashboard', 'checks', 'deploy'] });
	const isChat = (r: ActiveRun) => r.sessionKind === 'project_agent';
	const total = $derived(list.data ? list.data.runs.length + list.data.checks.length + list.data.deploys.length : undefined);

	const DEPLOY = new Map([
		['pending', 'Waits for its turn'],
		['cancelling', 'Stopping']
	]);
	const deploying = (d: DeployProgress) => DEPLOY.get(d.status) ?? (d.step && d.stepCount ? `Step ${d.step} of ${d.stepCount}` : 'Running');
	const checking = (r: ChecksRun) => (r.status === 'queued' ? 'Waits for its turn' : `${r.checks.filter((c) => checksEnded(c.status)).length} of ${r.checks.length} done`);
</script>

<Page title="Running" subtitle={total === undefined ? undefined : total ? `${total} now` : 'Nothing now'} back={device.phone ? '/more' : undefined}>
	<State of={list}>
		{#snippet children(data)}
			{#if !total}<Empty title="Nothing is running" text="Sessions, checks, and deploys show here while they are under way." />{/if}
			{#if data.runs.length}
				<Section title="Agents" count={data.runs.length}>
					{#each newestRuns(data.runs) as r (r.sessionId)}
						<WorkRow
							href={to(runPath(r))}
							title={isChat(r) ? `Your ${r.project} agent` : runName(r)}
							work={isChat(r) ? undefined : runWork(r)}
							status={r.activity || 'Working'}
							tone="active"
							note={r.queueLen ? `${r.queueLen} queued` : undefined}
							where={r.project}
							who={person(r.startedByName, r.startedById)}
							when={r.elapsed}
						/>
					{/each}
				</Section>
			{/if}
			{#if data.checks.length}
				<Section title="Checks" count={data.checks.length}>
					{#each data.checks as Checks[] as r (r.id)}
						<WorkRow
							href={r.project ? to(path('projects', r.project, 'checks', r.id)) : undefined}
							title={r.title || (r.session ? 'Files of a session' : r.number ? refName(r.repo, r.number) : `${r.repo} ${r.branch ?? ''}`.trim())}
							status={checking(r)}
							tone={r.checks.some((c) => c.status === 'failed') ? 'bad' : r.status === 'queued' ? 'neutral' : 'active'}
							note={r.waiting || undefined}
							where={r.number ? refName(r.repo, r.number) : r.project}
							who={r.agent ? 'The agent' : person(r.byName, r.by)}
							when={took(r.seconds)}
						/>
					{/each}
				</Section>
			{/if}
			{#if data.deploys.length}
				<Section title="Deploys" count={data.deploys.length}>
					{#each data.deploys as d (d.runId)}
						<WorkRow
							href={to(path('projects', d.project, 'deploys', d.runId))}
							title="{d.service || d.project} to {d.env}"
							status={deploying(d)}
							tone={d.status === 'pending' ? 'neutral' : 'active'}
							note={d.status === 'running' ? d.stepName : undefined}
							where={d.project}
							who={person(d.actorName)}
							when={ago(d.startedAt || d.queuedAt, true)}
						/>
					{/each}
				</Section>
			{/if}
		{/snippet}
	</State>
</Page>
