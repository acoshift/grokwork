<script lang="ts">
	import { path } from '#lib/api.ts';
	import { device } from '#lib/device.svelte.ts';
	import { plural, sha7 } from '#lib/format.ts';
	import { param, setParam } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { DeployBoard, DeployLane } from '#lib/types.ts';
	import { Board, Empty, Page, State, type Col } from '#lib/ui/index.ts';
	import DeployRunView from './DeployRunView.svelte';

	const board = new Resource<DeployBoard>(() => '/deploys', { live: ['deploy'] });
	const cols: Col<DeployLane>[] = [
		{ label: 'Service', width: 20, text: (l) => l.service || l.project },
		{ label: 'Environment', width: 13, text: (l) => l.env },
		{ label: 'Latest', width: 13, status: true, text: (l) => l.latestStatus },
		{ label: 'Live commit', width: 29, text: (l) => (l.hasCurrent ? `${l.shortSha || sha7(l.sha)} ${l.subject ?? ''}` : l.currentUnknown ? 'Unknown' : 'Nothing live yet') },
		{ label: 'By', width: 9, text: (l) => l.actor },
		{ label: 'Project', width: 12, text: (l) => l.project },
		{ label: 'Live since', width: 11, text: (l) => l.age }
	];
	const run = (l: DeployLane) => l.latestRunId || l.runId || '';
	const id = (l: DeployLane) => `${l.project}|${l.repo}|${l.service}|${l.env}`;
	const sel = $derived(param('sel'));
	const picked = $derived(board.data?.lanes.find((l) => id(l) === sel));
</script>

<Page title="Deploys" back={device.phone ? '/more' : undefined} flush sideOpen={!!picked} status={board.data ? `${plural(board.data.lanes.length, 'lane')} across ${plural(board.data.projects, 'project')}, ${board.data.attention ?? 0} need attention` : ' '}>
	{#snippet side()}
		{#if picked && run(picked)}
			{#if picked.runId && picked.runId !== run(picked)}<p class="note small">The newest run is below. <a href={path('projects', picked.project, 'deploys', picked.runId)}>Open the run that is live</a></p>{/if}
			{#key run(picked)}<DeployRunView project={picked.project} id={run(picked)} pane />{/key}
		{:else}<Empty icon="deploys" title="No deploy selected" />{/if}
	{/snippet}
	<State of={board}>
		{#snippet children(b)}
			{#if b.lanes.length}
				<Board label="Deploys" rows={b.lanes} {cols} key={id} href={(l) => path('projects', l.project, 'deploys', run(l))} selected={sel} onselect={(k) => setParam('sel', k)} min={820} />
			{:else}<Empty icon="deploys" title="Nothing deployed yet" />{/if}
			{#if b.truncated}<p class="sec small note">Covers the {b.scanLimit} most recently updated runs. A service that was last deployed long ago may be missing.</p>{/if}
		{/snippet}
	</State>
</Page>

<style>
	.note {
		padding: 12px 18px;
	}
</style>
