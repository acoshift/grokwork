<script lang="ts">
	import { path, post, withQuery } from '#lib/api.ts';
	import { ago, sha7 } from '#lib/format.ts';
	import { me } from '#lib/me.svelte.ts';
	import { param, setParam } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { ActionRun, ActionsList, DispatchInput, ProjectOverview } from '#lib/types.ts';
	import { device } from '#lib/device.svelte.ts';
	import { Act, Field, FormSheet, Pop, Row, Section, Segmented, Status, Toggle, type Col } from '#lib/ui/index.ts';
	import { actionFailed, actionTone, actionWord } from './actions.ts';
	import ActionRunView from './ActionRunView.svelte';
	import RecordBoard from './RecordBoard.svelte';
	import { repoParam, repoSlug } from './repo';
	import RepoPick from './RepoPick.svelte';

	let { project }: { project: string } = $props();
	const base = $derived(path('projects', project, 'actions'));
	const where = $derived(repoParam());
	const list = new Resource<ActionsList>(() => withQuery(base, { ...where, branch: param('branch'), workflow: param('workflow') }), { poll: () => 15_000 });
	const overview = new Resource<ProjectOverview>(() => path('projects', project));
	const uniq = (xs: (string | undefined)[]) => [...new Set(xs.filter((x): x is string => !!x))].sort();
	const branches = $derived(uniq([param('branch'), ...(list.data?.runs ?? []).map((r) => r.branch)]));
	const flows = $derived(uniq([param('workflow'), ...(list.data?.workflows ?? []).map((w) => w.name || w.path)]));

	const SHOW = [
		{ value: '', label: 'All' },
		{ value: 'failed', label: 'Failed' },
		{ value: 'running', label: 'Running' }
	];
	const show = $derived(param('show'));
	const shown = (r: ActionRun) => (show === 'failed' ? actionFailed(r.conclusion) : show === 'running' ? r.status !== 'completed' : true);
	const cols: Col<ActionRun>[] = [
		{ label: 'Run', width: 34, text: (r) => r.title || r.workflowName || String(r.id) },
		{ label: 'Result', width: 13, status: true, text: actionWord, tone: actionTone },
		{ label: 'Workflow', width: 16, text: (r) => r.workflowName },
		{ label: 'Branch', width: 14, mono: true, text: (r) => r.branch },
		{ label: 'Commit', width: 9, mono: true, text: (r) => sha7(r.headSha) },
		{ label: 'When', width: 11, text: (r) => ago(r.createdAt, true), sort: (r) => -Date.parse(r.createdAt || '1970-01-01') }
	];

	const runnable = $derived((list.data?.workflows ?? []).filter((w) => w.dispatchable));
	let sheet = $state(false);
	let flow = $state('');
	let ref = $state('');
	let inputs = $state<Record<string, string>>({});
	const chosen = $derived(runnable.find((w) => (w.path || w.name) === flow));
	const value = (i: DispatchInput) => inputs[i.name] ?? i.default ?? '';
	const missing = $derived((chosen?.inputs ?? []).some((i) => i.required && !value(i)));
	function choose(v: string) {
		flow = v;
		inputs = {};
		ref = runnable.find((w) => (w.path || w.name) === v)?.branches?.[0] ?? '';
	}
	async function dispatch() {
		await post(base + '/dispatch', { workflow: flow, ref: ref.trim(), inputs: Object.fromEntries((chosen?.inputs ?? []).map((i) => [i.name, value(i)])), ...where });
		// GitHub lists a new run a moment after accepting it.
		setTimeout(() => void list.reload(), 3000);
	}
</script>

{#snippet controls()}
	{#if device.mac}<Pop label="Result" value={show} options={[{ value: '', label: 'Any result' }, ...SHOW.slice(1)]} onpick={(v) => setParam('show', v)} />
	{:else}<Segmented label="Result" value={show} options={SHOW} onpick={(v) => setParam('show', v)} />{/if}
	{#if branches.length}<Pop label="Branch" value={param('branch')} options={[{ value: '', label: 'Any branch' }, ...branches]} onpick={(v) => setParam('branch', v)} />{/if}
	{#if flows.length}<Pop label="Workflow" value={param('workflow')} options={[{ value: '', label: 'Any workflow' }, ...flows]} onpick={(v) => setParam('workflow', v)} />{/if}
	<RepoPick repos={overview.data?.githubRepos} />
{/snippet}
{#snippet actions()}
	{#if runnable.length && me.canGitHub(project)}
		<Act
			icon="play"
			label="Run workflow"
			primary
			onclick={() => {
				const first = runnable[0];
				choose(first.path || first.name || '');
				sheet = true;
			}}
		/>
	{/if}
{/snippet}

<RecordBoard title="Actions" one="run" icon="play" {project} of={list} rows={(d) => (d.runs ?? []).filter(shown)} {cols} key={(r) => String(r.id)} href={(r) => withQuery(path('projects', project, 'actions', r.id), { repo: repoSlug(where.owner, where.repo) })} {controls} {actions} empty={show ? 'No workflow run matches.' : 'No workflow runs yet.'} min={760}>
	{#snippet below(d)}
		{#if d.workflows?.length}
				<Section title="Workflows">
					{#each d.workflows as w (w.path || w.id)}
						<Row title={w.name || w.path} sub={w.path}>
							{#snippet meta()}
								{#if w.state && w.state !== 'active'}<Status text={w.state} />{/if}
								<span>{w.dispatchable ? (w.locked ? (w.branches?.length ? `Runs by hand on ${w.branches.join(', ')} only` : 'No branch may run it by hand') : 'Runs by hand') : 'Runs on its own events only'}</span>
							{/snippet}
						</Row>
					{/each}
				</Section>
		{/if}
	{/snippet}
	{#snippet detail(id)}<ActionRunView {project} {id} {...where} pane />{/snippet}
</RecordBoard>

<FormSheet title="Run workflow" ok="Run" done="Workflow started." disabled={!flow || !ref.trim() || missing} note={chosen?.locked ? 'The project’s settings limit which branches this can run on.' : undefined} bind:open={sheet} submit={dispatch}>
	<Field label="Workflow" bind:value={() => flow, choose} options={runnable.map((w) => ({ value: w.path || w.name || '', label: w.name || w.path || '' }))} />
	{#if chosen?.branches?.length}<Field label="Branch" bind:value={ref} options={chosen.branches} />{:else}<Field label="Branch or tag" mono bind:value={ref} />{/if}
	{#each chosen?.inputs ?? [] as i (i.name)}
		{#if i.type === 'boolean'}
			<Toggle label={i.name} help={i.description} bind:checked={() => value(i) === 'true', (v) => (inputs[i.name] = String(v))} />
		{:else}
			<Field label={i.required ? `${i.name} (required)` : i.name} help={i.description} options={i.options?.length ? [...(i.default || i.required ? [] : ['']), ...i.options] : undefined} bind:value={() => value(i), (v) => (inputs[i.name] = v)} />
		{/if}
	{/each}
</FormSheet>
