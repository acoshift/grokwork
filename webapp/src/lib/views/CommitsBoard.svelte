<script lang="ts">
	import { path, post, withQuery } from '#lib/api.ts';
	import { ago, plural, sha7 } from '#lib/format.ts';
	import { me } from '#lib/me.svelte.ts';
	import { open, param, setParam, to } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { CherryPickResult, CommitList, CommitRow, ProjectOverview } from '#lib/types.ts';
	import { Btn, Field, FormSheet, Menu, Pop, type Col } from '#lib/ui/index.ts';
	import { dialogs } from '#lib/ui/dialogs.svelte.ts';
	import CommitView from './CommitView.svelte';
	import RecordBoard from './RecordBoard.svelte';
	import { repoParam, repoSlug } from './repo';
	import RepoPick from './RepoPick.svelte';

	let { project }: { project: string } = $props();
	const base = $derived(path('projects', project, 'commits'));
	const where = $derived(repoParam());
	const page = $derived(Number(param('page')) || 1);
	const list = new Resource<CommitList>(() => withQuery(base, { ref: param('ref'), page: page > 1 ? page : undefined, ...where }));
	const overview = new Resource<ProjectOverview>(() => path('projects', project));
	const cols: Col<CommitRow>[] = [
		{ label: 'Commit', width: 58, text: (c) => c.subject },
		{ label: 'SHA', width: 11, mono: true, text: (c) => c.shortSha || sha7(c.sha) },
		{ label: 'Author', width: 17, text: (c) => c.authorName },
		{ label: 'Date', width: 14, text: (c) => ago(c.authorDate, true), sort: (c) => -Date.parse(c.authorDate || '1970-01-01') }
	];

	const targets = $derived(list.data?.cherryPickTargets ?? []);
	// Some projects move a branch to a commit instead of copying commits onto it.
	const force = $derived(!!overview.data?.forcePushTargets);
	let picked = $state.raw<string[]>();
	let sheet = $state(false);
	let target = $state('');
	async function pick() {
		const shas = picked!;
		if (force) {
			await post(base + '/force-push', { target, shas, ...where });
			dialogs.say(`${target} now points at ${sha7(shas[0])}.`);
		} else {
			const r = await post<CherryPickResult>(base + '/cherrypick', { target, shas, ...where });
			if (r.conflict && r.jobId) return void (await open(path('projects', project, 'cherrypick', r.jobId)));
			dialogs.say(r.noop ? `${target} already has these changes. Nothing was pushed.` : `Picked ${plural(shas.length, 'commit')} onto ${target}.`);
		}
		picked = undefined;
		await list.reload();
	}
	async function change(k: string, v: string) {
		await setParam('page', undefined);
		await setParam('sel', undefined);
		await setParam(k, v);
		picked = picked && [];
	}
</script>

{#snippet controls()}
	{#if list.data?.refs?.length}<Pop label="Branch" value={param('ref') || list.data.ref || ''} options={list.data.refs} onpick={(v) => change('ref', v)} />{/if}
	<RepoPick repos={overview.data?.githubRepos} />
	{#if targets.length && me.canPick(project)}
		{#if picked}
			<Btn onclick={() => (picked = undefined)}>Stop picking</Btn>
			<Btn
				primary
				disabled={force ? picked.length !== 1 : !picked.length || picked.length > 20}
				onclick={() => {
					target = targets[0];
					sheet = true;
				}}>{force ? 'Force-push…' : `Cherry-pick ${picked.length}…`}</Btn
			>
		{:else}<Btn onclick={() => (picked = [])}>{force ? 'Force-push' : 'Cherry-pick'}</Btn>{/if}
	{/if}
{/snippet}
{#snippet actions()}
	{#if me.isMember}
		<Menu
			label="Commit actions"
			items={[
				{
					label: 'Fetch from remote',
					icon: 'download',
					done: 'Up to date with the remote.',
					onclick: async () => {
						await post(base + '/fetch', where);
						await list.reload();
					}
				}
			]}
		/>
	{/if}
{/snippet}

<RecordBoard title="Commits" one="commit" icon="history" {project} of={list} rows={(d) => d.commits} {cols} key={(c) => c.sha} href={(c) => withQuery(path('projects', project, 'commits', c.sha), { repo: repoSlug(where.owner, where.repo) })} {controls} {actions} checked={picked} oncheck={(k) => (picked = force ? k.slice(-1) : k)} canCheck={(c) => force || !picked || picked.length < 20 || picked.includes(c.sha)}>
	{#snippet detail(sha)}<CommitView {project} {sha} {...where} pane />{/snippet}
	{#snippet above(d)}
		{#if d.openCherryPickJob}
			<a class="job" href={to(path('projects', project, 'cherrypick', d.openCherryPickJob.id))}>A cherry-pick onto {d.openCherryPickJob.target} stopped on a conflict. Resolve it</a>
		{/if}
	{/snippet}
	{#snippet below(d)}
		{#if page > 1 || d.hasNext}
			<div class="pager">
				<Btn disabled={page <= 1} onclick={() => setParam('page', page > 2 ? String(page - 1) : undefined)}>Newer</Btn>
				<Btn disabled={!d.hasNext} onclick={() => setParam('page', String(page + 1))}>Older</Btn>
			</div>
		{/if}
	{/snippet}
</RecordBoard>

<FormSheet
	title={force ? `Force-push ${sha7(picked?.[0])}` : `Cherry-pick ${plural(picked?.length, 'commit')}`}
	ok={force ? 'Force-push' : 'Cherry-pick'}
	note={force ? 'The branch is moved to this commit on the remote. Commits only on that branch are dropped from it.' : 'Copies the commits onto the branch and pushes it.'}
	bind:open={sheet}
	submit={pick}
>
	<Field label="Branch" bind:value={target} options={targets} />
</FormSheet>

<style>
	.job {
		display: block;
		padding: 10px 18px;
		background: color-mix(in srgb, var(--orange) 13%, transparent);
	}
	:global(html:not([data-ui='mac'])) .job {
		border-radius: 14px;
	}
	.pager {
		display: flex;
		justify-content: center;
		gap: 8px;
		padding: 16px;
	}
</style>
