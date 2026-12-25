<script lang="ts">
	import { path, post, withQuery } from '#lib/api.ts';
	import { device } from '#lib/device.svelte.ts';
	import { ago, plural } from '#lib/format.ts';
	import { me } from '#lib/me.svelte.ts';
	import { open, param, setParam, to } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { IssueList, IssueRow, ProjectOverview } from '#lib/types.ts';
	import { Act, Btn, Field, FormSheet, Pop, type Col } from '#lib/ui/index.ts';
	import IssueView from './IssueView.svelte';
	import ModelField from './ModelField.svelte';
	import RecordBoard from './RecordBoard.svelte';
	import { repoParam, repoSlug } from './repo';
	import RepoPick from './RepoPick.svelte';

	let { project }: { project: string } = $props();
	const show = $derived(param('state') || 'active');
	const where = $derived(repoParam());
	const base = $derived(path('projects', project, 'issues'));
	const list = new Resource<IssueList>(() => withQuery(base, { state: show, ...where }), { live: ['ship', 'history'] });
	const overview = new Resource<ProjectOverview>(() => path('projects', project));

	const cols: Col<IssueRow>[] = [
		{ label: 'Issue', width: 46, text: (i) => i.title },
		{ label: 'Number', width: 9, mono: true, text: (i) => `#${i.number}`, sort: (i) => i.number },
		{ label: 'State', width: 10, status: true, text: (i) => i.state },
		{ label: 'Work', width: 13, status: true, text: (i) => i.workState },
		{ label: 'Labels', width: 13, text: (i) => i.labels?.join(', ') },
		{ label: 'Author', width: 11, text: (i) => i.author },
		{ label: 'Updated', width: 10, text: (i) => ago(i.updatedAt, true), sort: (i) => -Date.parse(i.updatedAt || '1970-01-01') }
	];

	// Fixing several at once starts one session for each.
	let picked = $state.raw<string[]>();
	let sheet = $state(false);
	let extra = $state('');
	let model = $state('');
	async function fixAll() {
		await post(base + '/fix', { ...where, numbers: picked!.map(Number), ...(extra.trim() ? { extra: extra.trim() } : {}), ...(model ? { model } : {}) });
		picked = undefined;
		await open(path('projects', project, 'sessions'));
	}
</script>

{#snippet controls()}
	<Pop
		label="Show"
		value={show}
		options={[{ value: 'active', label: 'Active' }, { value: 'open', label: 'Open' }, { value: 'fixing', label: 'Fixing' }, { value: 'closed', label: 'Closed' }, { value: 'all', label: 'All' }]}
		onpick={(v) => setParam('state', v === 'active' ? undefined : v)}
	/>
	<RepoPick repos={overview.data?.githubRepos} />
	{#if me.canStartFix(project) && (list.data?.issues.length ?? 0) > 1}
		{#if picked}
			<Btn onclick={() => (picked = undefined)}>Stop picking</Btn>
			<Btn primary disabled={!picked.length} onclick={() => (sheet = true)}>Fix {picked.length}…</Btn>
		{:else}<Btn onclick={() => (picked = [])}>Pick several</Btn>{/if}
	{/if}
{/snippet}
{#snippet actions()}
	{#if me.canGitHub(project)}<Act icon="plus" label="New issue" primary quiet={device.pad} href={to(base + '/new', { repo: repoSlug(where.owner, where.repo) })} />{/if}
{/snippet}

<RecordBoard
	title="Issues"
	one="issue"
	icon="issue"
	{project}
	of={list}
	rows={(d) => d.issues}
	{cols}
	key={(i) => String(i.number)}
	href={(i) => withQuery(path('projects', project, 'issues', i.number), { repo: repoSlug(where.owner, where.repo) })}
	{controls}
	{actions}
	checked={picked}
	oncheck={(k) => (picked = k)}
	min={820}
>
	{#snippet detail(n)}<IssueView {project} {n} {...where} pane />{/snippet}
</RecordBoard>

<FormSheet title="Fix {plural(picked?.length, 'issue')}" ok="Start" note="Starts one session for each issue." bind:open={sheet} submit={fixAll}>
	<Field label="Extra instructions" rows={3} placeholder="Optional" bind:value={extra} />
	<ModelField {project} bind:value={model} />
</FormSheet>
