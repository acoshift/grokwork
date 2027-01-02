<script lang="ts">
	import { path, withQuery } from '#lib/api.ts';
	import { sha7 } from '#lib/format.ts';
	import { me } from '#lib/me.svelte.ts';
	import { to } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { ActionJob, ActionRunDetail } from '#lib/types.ts';
	import { Btn, KV, Menu, Page, Row, Section, State, Status } from '#lib/ui/index.ts';
	import { actionFailed, actionTone, actionWord } from './actions.ts';
	import LogBlock from './LogBlock.svelte';
	import RecordHead from './RecordHead.svelte';
	import { repoSlug } from './repo';

	let { project, id, owner, repo, pane }: { project: string; id: string; owner?: string; repo?: string; pane?: boolean } = $props();
	const at = $derived(path('projects', project, 'actions', 'runs', id));
	const where = $derived(owner && repo ? { owner, repo } : {});
	const run = new Resource<ActionRunDetail>(() => withQuery(at, where), { poll: (d) => (d && d.status !== 'completed' ? 10_000 : 0) });
	// Until somebody picks a job, the one that failed is open. 0 is none.
	let job = $state<number>();
	const picked = $derived(run.data?.jobs?.find((j) => (job === undefined ? actionFailed(j.conclusion) : j.id === job)));
	const name = $derived(run.data?.title || run.data?.workflowName || `Run ${id}`);
	function broke(j: ActionJob) {
		const s = j.steps?.find((s) => actionFailed(s.conclusion));
		return s ? `step ${s.number}, ${s.name}` : '';
	}
	const fixable = $derived(actionFailed(run.data?.conclusion) && me.canStartFix(project));
	const fix = $derived(to(path('projects', project, 'start'), { prompt: `The GitHub Actions run "${name}" failed${run.data?.branch ? ` on ${run.data.branch}` : ''}: ${run.data?.url ?? `run ${id}`}\n\nRead the log of the failed job, find the cause, and fix it.` }));
</script>

{#snippet body()}
	<State of={run}>
		{#snippet children(r)}
			<div class="record">
				<div class="stack">
					<RecordHead title={name} href={pane ? withQuery(path('projects', project, 'actions', id), { repo: repoSlug(owner, repo) }) : undefined} external={pane ? r.url : undefined}>
						{#snippet facts()}<Status text={actionWord(r)} as={actionTone(r)} />{#if r.workflowName !== name}<span>{r.workflowName}</span>{/if}<span><span class="mono">{r.branch}</span> at <span class="mono">{sha7(r.headSha)}</span></span>{/snippet}
						{#if pane && fixable}<Btn primary href={fix}>Fix with an agent</Btn>{/if}
					</RecordHead>
					<div class="record-grid">
						<div class="stack">
							<Section title="Jobs" count={r.jobs?.length}>
								{#each r.jobs ?? [] as j (j.id)}
									<Row title={j.name} status={actionWord(j)} tone={actionTone(j)} sub={broke(j)} selected={j.id === picked?.id} onclick={() => (job = j.id === picked?.id ? 0 : j.id)} />
								{:else}<Row sub="No jobs yet." />{/each}
							</Section>
							{#if picked}
								{#if picked.steps?.length}
									<Section title="Steps of {picked.name}">
										<ol>{#each picked.steps as s (s.number)}<li><span class="sec nums">{s.number}</span><span class="grow">{s.name}</span><Status text={actionWord(s)} as={actionTone(s)} /></li>{/each}</ol>
									</Section>
								{/if}
								{#if picked.status !== 'completed'}
									<Section title="Log of {picked.name}">
										<p class="sec">GitHub has the log only after the job ends.{#if picked.url?.startsWith('https://')} <a href={picked.url} target="_blank" rel="noopener noreferrer">Watch it on GitHub</a>{/if}</p>
									</Section>
								{:else}{#key picked.id}<LogBlock title={picked.name ?? ''} url={at + '/job'} query={{ job: picked.id, ...where }} href={picked.url} />{/key}{/if}
							{/if}
						</div>
						<Section title="Details">
							<KV label="Workflow" value={r.workflowName} /><KV label="Branch" value={r.branch} mono /><KV label="Commit" value={sha7(r.headSha)} mono /><KV label="Started by" value={r.event?.replaceAll('_', ' ')} /><KV label="Attempt" value={r.attempt} />
						</Section>
					</div>
				</div>
			</div>
		{/snippet}
	</State>
{/snippet}

{#if pane}{@render body()}
{:else}
	{#snippet actions()}{#if run.data?.url?.startsWith('https://')}<Menu items={[{ label: 'Open on GitHub', icon: 'external', href: run.data.url }]} />{/if}{/snippet}
	{#snippet main()}<Btn primary href={fix}>Fix with an agent</Btn>{/snippet}
	<Page title={name} subtitle="{project}, on GitHub" inline late back={path('projects', project, 'actions')} {actions} main={fixable ? main : undefined}>{@render body()}</Page>
{/if}

<style>
	ol {
		margin-right: var(--bleed);
		padding: 0;
		list-style: none;
		font-size: var(--sub);
	}
	li {
		display: flex;
		gap: 10px;
		padding: 5px 0;
		line-height: 20px;
		overflow-wrap: anywhere;
	}
	li > :first-child {
		min-width: 1.6em;
	}
</style>
