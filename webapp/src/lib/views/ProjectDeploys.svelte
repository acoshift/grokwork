<script lang="ts">
	import { path, post, withQuery } from '#lib/api.ts';
	import { device } from '#lib/device.svelte.ts';
	import { ago, person, plural, sha7 } from '#lib/format.ts';
	import { me } from '#lib/me.svelte.ts';
	import { open } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { DeployList, DeployPipelineCell, DeployPipelineRow, DeployRun } from '#lib/types.ts';
	import { Act, Btn, Field, FormSheet, KV, Row, Section, Sheet, Toggle, type Col } from '#lib/ui/index.ts';
	import DeployRunView from './DeployRunView.svelte';
	import ModelField from './ModelField.svelte';
	import RecordBoard from './RecordBoard.svelte';
	import { repoParam } from './repo';
	import RepoPick from './RepoPick.svelte';
	import { start } from './start';

	let { project }: { project: string } = $props();
	const base = $derived(path('projects', project, 'deploys'));
	const where = $derived(repoParam());
	const list = new Resource<DeployList>(() => withQuery(base, where), { live: ['deploy', 'config'] });
	const d = $derived(list.data);
	const canTrigger = $derived(me.canDeploy && !!d?.deployEnabled && !d.notConfigured);
	const why = (x: DeployList) =>
		x.featureOn === false
			? 'Deploys are off on this server. An admin turns them on with webAuth.features.deploy in config.json.'
			: x.deployEnabled
				? undefined
				: 'Deploys are off for this project. An admin can turn them on in Settings.';

	const cols: Col<DeployRun>[] = [
		{ label: 'Deploy', width: 32, text: (r) => r.subject || r.id },
		{ label: 'Status', width: 13, status: true, text: (r) => r.status },
		{ label: 'Service', width: 11, text: (r) => r.service },
		{ label: 'Environment', width: 13, text: (r) => r.env },
		{ label: 'Commit', width: 10, mono: true, text: (r) => r.shortSha || sha7(r.sha) },
		{ label: 'By', width: 10, text: (r) => person(r.actorName, r.actorId) },
		{ label: 'When', width: 11, text: (r) => ago(r.queuedAt, true), sort: (r) => -Date.parse(r.queuedAt || '1970-01-01') }
	];

	let sheet = $state(false);
	let service = $state('');
	let env = $state('');
	let plan = $state.raw<{ service: string; dir?: string; cells: DeployPipelineCell[] }>();
	let planning = $state(false);
	let ref = $state('');
	let sha = $state('');
	const gated = $derived(!!d?.gated?.[env]);
	function ask(s: string, c: DeployPipelineCell) {
		service = s;
		env = c.env ?? '';
		ref = d?.ref ?? '';
		// The commit on screen now. A gated environment deploys exactly that one.
		sha = d?.sha ?? '';
		sheet = true;
	}
	async function deploy() {
		const r = await post<{ runId?: string }>(base, {
			service,
			env,
			ref: gated ? d?.ref : ref.trim(),
			owner: d?.owner,
			repo: d?.repo,
			...(gated ? { expectSha: sha } : {})
		});
		if (r.runId) await open(path('projects', project, 'deploys', r.runId));
	}

	// Several services to one environment, all at the same commit.
	const can = (r: DeployPipelineRow, e: string) => !!r.cells?.some((c) => c.env === e && c.deployable);
	const targets = $derived(canTrigger ? (d?.environments ?? []).filter((e) => d?.canDeploy?.[e] && (d?.rows ?? []).filter((r) => can(r, e)).length > 1) : []);
	let several = $state(false);
	let picked = $state.raw<string[]>([]);
	const choices = $derived((d?.rows ?? []).filter((r) => can(r, env)).map((r) => r.service));
	const chosen = $derived(choices.filter((s) => picked.includes(s)));
	function askSeveral() {
		env = targets[0];
		picked = [];
		ref = d?.ref ?? '';
		sha = d?.sha ?? '';
		several = true;
	}
	const deploySeveral = () =>
		post(base, {
			services: chosen,
			env,
			ref: gated ? d?.ref : ref.trim(),
			owner: d?.owner,
			repo: d?.repo,
			...(gated ? { expectSha: sha } : {})
		});

	let writing = $state(false);
	let needs = $state('');
	let model = $state('');
</script>

{#snippet controls()}<RepoPick repos={d?.repos} shown={d?.owner ? `${d.owner}/${d.repo}` : ''} />{/snippet}
{#snippet actions()}
	{#if targets.length}<Act icon="deploys" label="Deploy several" onclick={askSeveral} />{/if}
	{#if d?.canGenerate && me.canShip(project)}<Act icon="bolt" label={d.notConfigured ? 'Write pipeline' : 'Change pipeline'} quiet={!d.notConfigured} onclick={() => (writing = true)} />{/if}
{/snippet}

{#snippet cells(r: DeployPipelineRow)}
	<div class="cells">
		{#if r.cells?.some((c) => c.planned?.length)}<Btn onclick={() => ((plan = { service: r.service, dir: r.dir, cells: r.cells ?? [] }), (planning = true))}>Steps</Btn>{/if}
		{#each r.cells ?? [] as c (c.env)}
			{#if canTrigger && c.deployable && d?.canDeploy?.[c.env ?? '']}<Btn onclick={() => ask(r.service, c)}>{c.env}…</Btn>
			{:else}<span class="sec small" title={c.reason}>{c.env}: {c.reason || plural(c.steps, 'step')}</span>{/if}
		{/each}
	</div>
{/snippet}

<RecordBoard title="Deploys" one="deploy" icon="deploys" {project} of={list} rows={(x) => x.runs} {cols} key={(r) => r.id} href={(r) => path('projects', project, 'deploys', r.id)} {controls} {actions} empty="Nothing has been deployed yet." min={820}>
	{#snippet detail(id)}<DeployRunView {project} {id} pane />{/snippet}
	{#snippet above(x)}
		<div class="top">
			{#if x.pipelineError}<p class="del">{x.pipelineError}</p>{/if}
			{#if x.notConfigured}
				<Section title="No pipeline yet"><Row sub="Deploys run the steps in {x.manifestPath || '.grokwork/deploy.yaml'}, read from the commit being deployed." /></Section>
			{:else if x.rows?.length}
				<Section title="Pipeline" foot={why(x)}>
					{#each x.rows as r (r.service)}
						<!-- Beside the name there is no room for the buttons on a phone. -->
						{#if device.ui === 'phone'}<Row title={r.service} sub={r.dir}>{@render cells(r)}</Row>
						{:else}<Row title={r.service} sub={r.dir}>{#snippet end()}{@render cells(r)}{/snippet}</Row>{/if}
					{/each}
				</Section>
			{/if}
		</div>
	{/snippet}
</RecordBoard>

{#snippet what()}
	{#if gated}<p>Deploys <span class="mono">{d?.ref}</span> at <span class="mono">{sha7(sha)}</span>. If the branch has moved since, the deploy is refused.</p>
	{:else}<Field label="Branch, tag, or commit" mono bind:value={ref} />{/if}
{/snippet}
<FormSheet title="Deploy {service} to {env}" ok="Deploy" bind:open={sheet} submit={deploy}>{@render what()}</FormSheet>
<FormSheet title="Deploy several services" ok={chosen.length ? `Deploy ${chosen.length} to ${env}` : 'Deploy'} disabled={!chosen.length} done="{plural(chosen.length, 'deploy')} started" bind:open={several} submit={deploySeveral}>
	<Field label="Environment" options={targets} bind:value={env} />
	{@render what()}
	<div class="all">
		<span class="sec">Services</span>
		<Btn onclick={() => (picked = chosen.length === choices.length ? [] : choices)}>{chosen.length === choices.length ? 'None' : 'All'}</Btn>
	</div>
	{#each choices as s (s)}
		<Toggle label={s} bind:checked={() => picked.includes(s), (on) => (picked = on ? [...picked, s] : picked.filter((x) => x !== s))} />
	{/each}
</FormSheet>
<Sheet title="Steps for {plan?.service}" bind:open={planning}>
	{#each plan?.cells ?? [] as c (c.env)}
		<Section title={c.env}>
			{#each c.planned ?? [] as s, i (i)}<KV label={s.name || `Step ${i + 1}`}><pre>{s.command}</pre>{#if s.timeoutMs}<span class="sec small">stops after {plural(Math.ceil(s.timeoutMs / 60_000), 'minute')}</span>{/if}</KV>{:else}<Row sub={c.reason || 'No steps.'} />{/each}
		</Section>
	{/each}
</Sheet>
<FormSheet title="Write the pipeline" ok="Start session" note="An agent writes {d?.manifestPath || '.grokwork/deploy.yaml'} and opens a pull request." bind:open={writing} submit={() => start(base + '/generate', { requirements: needs.trim(), owner: d?.owner, repo: d?.repo, ...(model ? { model } : {}) })}>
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
	.cells {
		display: flex;
		flex-wrap: wrap;
		justify-content: flex-end;
		align-items: center;
		gap: 8px;
	}
	.all {
		display: flex;
		align-items: center;
		justify-content: space-between;
	}
	.top {
		display: flex;
		flex-direction: column;
		gap: 12px;
	}
	:global([data-ui='phone']) .cells {
		justify-content: flex-start;
		padding-top: 6px;
	}
	:global([data-ui='mac']) .top {
		padding: 16px 18px;
	}
</style>
