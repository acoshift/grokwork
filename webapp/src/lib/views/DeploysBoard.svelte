<script lang="ts">
	import { path } from '#lib/api.ts';
	import { device } from '#lib/device.svelte.ts';
	import { plural } from '#lib/format.ts';
	import { me } from '#lib/me.svelte.ts';
	import { param, setParam, to } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { DeployBoard, DeployLane } from '#lib/types.ts';
	import { Act, Empty, Menu, Page, State } from '#lib/ui/index.ts';
	import DeployLanes from './DeployLanes.svelte';
	import DeployRunView from './DeployRunView.svelte';
	import { laneId, laneRun } from './deploys.ts';
	import ProjectPick from './ProjectPick.svelte';

	const board = new Resource<DeployBoard>(() => '/deploys', { live: ['deploy'] });
	const only = $derived(param('project'));
	const lanes = $derived((board.data?.lanes ?? []).filter((l) => !only || l.project === only));
	// Projects and repositories name their services and environments as they like, so each
	// one gets a table of its own.
	const groups = $derived.by(() => {
		const out = new Map<string, DeployLane[]>();
		for (const l of lanes) out.set(`${l.project}|${l.repo}`, [...(out.get(`${l.project}|${l.repo}`) ?? []), l]);
		const all = [...out.values()].sort((a, b) => a[0].project.localeCompare(b[0].project));
		return all.map((l) => {
			const several = all.filter((x) => x[0].project === l[0].project).length > 1;
			return { name: several && l[0].repo ? `${l[0].project}, ${l[0].repo.split('/').pop()}` : l[0].project, lanes: l };
		});
	});
	const projects = $derived([...new Set(lanes.map((l) => l.project))].sort());
	const fresh = (p: string) => to(path('projects', p, 'deploys'), { new: 1 });
	const sel = $derived(param('sel'));
	const picked = $derived(board.data?.lanes.find((l) => laneId(l) === sel));
	const attention = $derived(only ? 0 : (board.data?.attention ?? 0));
</script>

{#snippet controls()}<ProjectPick />{/snippet}
<Page title="Deploys" subtitle={attention ? `What is live now, ${attention === 1 ? '1 needs' : `${attention} need`} somebody` : 'What is live now'} back={device.phone ? '/more' : undefined} sideOpen={!!picked} controls={(me.who?.projects.length ?? 0) > 1 ? controls : undefined}>
	{#snippet actions()}
		{#if me.canDeploy && projects.length === 1}<Act icon="plus" label="New deploy" primary href={fresh(projects[0])} />
		{:else if me.canDeploy && projects.length}<Menu icon="plus" label="New deploy" items={projects.map((p) => ({ label: `New deploy in ${p}`, href: fresh(p) }))} />{/if}
	{/snippet}
	{#snippet side()}
		{#if picked && laneRun(picked)}
			{#if picked.runId && picked.runId !== laneRun(picked)}<p class="note small">This is the newest deploy. <a href={path('projects', picked.project, 'deploys', picked.runId)}>Open the one that is live</a></p>{/if}
			{#key laneRun(picked)}<DeployRunView project={picked.project} id={laneRun(picked)} pane />{/key}
		{:else}<Empty title="No deploy selected" />{/if}
	{/snippet}
	<State of={board}>
		{#snippet children(b)}
			{#each groups as g (g.name)}
				<div class="group">
					{#if groups.length > 1}<h2>{g.name}</h2>{/if}
					<DeployLanes lanes={g.lanes} selected={sel} onselect={(k) => setParam('sel', k)} />
				</div>
			{:else}<Empty title="Nothing deployed yet" text="A project deploys with the steps in its .grokwork/deploy.yaml." />{/each}
			{#if b.truncated}<p class="sec small">Covers the {plural(b.scanLimit, 'most recently updated run')}. A service that was last deployed long ago may be missing.</p>{/if}
		{/snippet}
	</State>
</Page>

<style>
	.note {
		margin-bottom: 16px;
		color: var(--sec);
	}
	.group {
		display: flex;
		flex-direction: column;
		gap: 20px;
	}
	.group + .group {
		margin-top: 10px;
	}
	/* Over the services, whose headings are as large as any other. */
	h2 {
		font-size: 15px;
		line-height: 20px;
		font-weight: 500;
		color: var(--sec);
	}
	:global([data-ui='mac']) .group {
		gap: 4px;
	}
	:global([data-ui='mac']) h2 {
		font-size: 17px;
		line-height: 22px;
		font-weight: 700;
		letter-spacing: -0.01em;
		color: var(--ink);
	}
	:global(:not([data-ui='mac'])) .group > h2 {
		margin-bottom: -12px;
	}
</style>
