<script lang="ts">
	import { path, withQuery } from '#lib/api.ts';
	import { device } from '#lib/device.svelte.ts';
	import { ago, person, plural, sha7 } from '#lib/format.ts';
	import { me } from '#lib/me.svelte.ts';
	import { param, setParam, setParams } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { DeployBoard, DeployList, DeployPipelineRow, DeployRun } from '#lib/types.ts';
	import { Act, Board, Btn, Empty, Field, FormSheet, KV, Menu, Page, Row, Section, Sheet, State, type Col } from '#lib/ui/index.ts';
	import DeployLanes from './DeployLanes.svelte';
	import DeployRunView from './DeployRunView.svelte';
	import { deployTone, deployWord, laneId, laneRun } from './deploys.ts';
	import ModelField from './ModelField.svelte';
	import NewDeploy from './NewDeploy.svelte';
	import { repoParam } from './repo';
	import RepoPick from './RepoPick.svelte';
	import { start } from './start';

	let { project }: { project: string } = $props();
	const base = $derived(path('projects', project, 'deploys'));
	const where = $derived(repoParam());
	const list = new Resource<DeployList>(() => withQuery(base, where), { live: ['deploy', 'config'] });
	const board = new Resource<DeployBoard>(() => '/deploys', { live: ['deploy'] });
	const d = $derived(list.data);
	const mine = $derived(d?.owner ? `${d.owner}/${d.repo}`.toLowerCase() : '');
	const lanes = $derived((board.data?.lanes ?? []).filter((l) => l.project === project && (!mine || !l.repo || l.repo.toLowerCase() === mine)));
	const canTrigger = $derived(me.canDeploy && !!d?.deployEnabled && !d.notConfigured);
	const can = (r: DeployPipelineRow) => !!r.cells?.some((c) => c.deployable && d?.canDeploy?.[c.env ?? '']);
	const ready = $derived(canTrigger && !!d?.rows?.some(can));
	const off = (x: DeployList) =>
		x.featureOn === false
			? 'Deploys are off on this server. An admin turns them on with webAuth.features.deploy in config.json.'
			: x.deployEnabled
				? ''
				: 'Deploys are off for this project. An admin can turn them on in Settings.';

	const cols: Col<DeployRun>[] = [
		{ label: 'What', width: 36, text: (r) => r.subject || r.id },
		{ label: 'Result', width: 17, status: true, text: deployWord, tone: (r) => deployTone(r.status) },
		{ label: 'Where', width: 17, text: (r) => [r.service, r.env].filter(Boolean).join(', ') },
		{ label: 'Commit', width: 10, mono: true, text: (r) => r.shortSha || sha7(r.sha) },
		{ label: 'Who', width: 10, text: (r) => person(r.actorName, r.actorId) },
		{ label: 'When', width: 10, text: (r) => ago(r.queuedAt, true), sort: (r) => -Date.parse(r.queuedAt || '1970-01-01') }
	];

	// One of the two, as ?sel=: a run, or what is live in one place.
	const sel = $derived(param('sel'));
	const lane = $derived(lanes.find((l) => laneId(l) === sel));
	const shown = $derived(lane ? laneRun(lane) : sel);

	let form = $state<NewDeploy>();
	// A link from the page about all projects opens the form.
	$effect(() => {
		if (param('new') && ready && board.data && form) {
			form.ask();
			void setParams({ new: undefined });
		}
	});

	let plan = $state.raw<DeployPipelineRow>();
	let planning = $state(false);
	let writing = $state(false);
	let needs = $state('');
	let model = $state('');
	const cell = (service: string, env: string) => d?.rows?.find((r) => r.service === service)?.cells?.find((c) => c.env === env);
</script>

{#snippet controls()}<RepoPick repos={d?.repos} shown={d?.owner ? `${d.owner}/${d.repo}` : ''} />{/snippet}
{#snippet actions()}
	{#if ready}<Act icon="plus" label="New deploy" primary onclick={() => form?.ask()} />{/if}
	{#if d?.canGenerate && me.canShip(project) && !d.notConfigured}<Menu items={[{ label: 'Change the pipeline…', icon: 'pencil', onclick: () => (writing = true) }]} />{/if}
{/snippet}

{#snippet tools(service: string)}
	{const r = $derived(d?.rows?.find((x) => x.service === service))}
	<span class="tools">
		{#if r?.cells?.some((c) => c.planned?.length)}<Btn onclick={() => ((plan = r), (planning = true))}>Steps</Btn>{/if}
		{#if r && canTrigger && can(r)}<Btn onclick={() => form?.ask(service)}>Deploy…</Btn>{/if}
	</span>
{/snippet}

<Page title="Deploys" subtitle="{project}, what is live now" back={device.phone ? path('projects', project) : undefined} controls={(d?.repos?.length ?? 0) > 1 ? controls : undefined} {actions} sideOpen={!!shown}>
	{#snippet side()}
		{#if shown}{#key shown}<DeployRunView {project} id={shown} pane />{/key}{:else}<Empty title="No deploy selected" />{/if}
	{/snippet}
	<State of={list}>
		{#snippet children(x)}
			{#if x.pipelineError}<p class="del">{x.pipelineError}</p>{/if}
			{#if x.notConfigured}
				<Empty title="No pipeline yet" text="Deploys run the steps in {x.manifestPath || '.grokwork/deploy.yaml'}, read from the commit that is deployed.">
					{#if x.canGenerate && me.canShip(project)}<Btn onclick={() => (writing = true)}>Write one with an agent…</Btn>{/if}
				</Empty>
			{/if}
			{#if off(x)}<p class="sec">{off(x)}</p>{/if}
			{#if lanes.length || x.rows?.length}
				<DeployLanes
					{lanes}
					services={x.rows?.map((r) => r.service)}
					envs={x.rows?.length ? x.environments : []}
					selected={sel}
					onselect={(k) => setParam('sel', k)}
					tools={x.rows?.length ? tools : undefined}
					why={(s, e) => cell(s, e)?.reason}
				/>
			{/if}
			{#if x.runs.length}
				<Section title="Last deploys"><Board label="Last deploys" rows={x.runs} {cols} key={(r) => r.id} href={(r) => path('projects', project, 'deploys', r.id)} selected={sel} onselect={(k) => setParam('sel', k)} min={720} /></Section>
			{:else if !x.notConfigured}<p class="sec">Nothing has been deployed yet.</p>{/if}
		{/snippet}
	</State>
</Page>

{#if d}<NewDeploy bind:this={form} {project} {d} {lanes} ondone={() => Promise.all([list.reload(), board.reload()])} />{/if}
<Sheet title="Steps of {plan?.service || project}" bind:open={planning}>
	{#each plan?.cells ?? [] as c (c.env)}
		<Section title={c.env}>
			{#each c.planned ?? [] as s, i (i)}<KV label={s.name || `Step ${i + 1}`}><pre>{s.command}</pre>{#if s.timeoutMs}<span class="sec small">stops after {plural(Math.ceil(s.timeoutMs / 60_000), 'minute')}</span>{/if}</KV>{:else}<Row sub={c.reason || 'No steps.'} />{/each}
		</Section>
	{/each}
</Sheet>
<FormSheet title={d?.notConfigured ? 'Write the pipeline' : 'Change the pipeline'} ok="Start session" note="An agent writes {d?.manifestPath || '.grokwork/deploy.yaml'} and opens a pull request." bind:open={writing} submit={() => start(base + '/generate', { requirements: needs.trim(), owner: d?.owner, repo: d?.repo, ...(model ? { model } : {}) })}>
	<Field label="What it should do" rows={5} placeholder="Build the image, run migrations, roll out to staging and prod" bind:value={needs} />
	<ModelField {project} bind:value={model} />
</FormSheet>

<style>
	pre {
		font-family: var(--mono);
		font-size: 12px;
		white-space: pre-wrap;
		overflow-wrap: anywhere;
	}
	.tools {
		display: inline-flex;
		gap: 8px;
	}
</style>
