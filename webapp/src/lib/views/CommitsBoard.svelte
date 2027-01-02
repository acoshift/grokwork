<script lang="ts">
	import { path, post, withQuery } from '#lib/api.ts';
	import { device } from '#lib/device.svelte.ts';
	import { plural, sha7 } from '#lib/format.ts';
	import { me } from '#lib/me.svelte.ts';
	import { open, param, setParam, to } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { CherryPickResult, CommitList, CommitRow, ProjectOverview } from '#lib/types.ts';
	import { Board, Btn, Empty, Field, FormSheet, Icon, Menu, Page, Section, State, type Col } from '#lib/ui/index.ts';
	import { dialogs } from '#lib/ui/dialogs.svelte.ts';
	import CommitView from './CommitView.svelte';
	import RefPick from './RefPick.svelte';
	import { repoParam, repoSlug } from './repo';
	import RepoPick from './RepoPick.svelte';

	let { project }: { project: string } = $props();
	const base = $derived(path('projects', project, 'commits'));
	const where = $derived(repoParam());
	const page = $derived(Number(param('page')) || 1);
	const list = new Resource<CommitList>(() => withQuery(base, { ref: param('ref'), page: page > 1 ? page : undefined, ...where }));
	const overview = new Resource<ProjectOverview>(() => path('projects', project));
	// The day is in the heading, so a row has only the time.
	const clock = new Intl.DateTimeFormat('en', { hour: 'numeric', minute: '2-digit' });
	const cols: Col<CommitRow>[] = [
		{ label: 'Commit', width: 62, text: (c) => c.subject || sha7(c.sha) },
		{ label: 'SHA', width: 11, mono: true, text: (c) => c.shortSha || sha7(c.sha) },
		{ label: 'Author', width: 16, text: (c) => c.authorName },
		{ label: 'Time', width: 11, list: false, text: (c) => (c.authorDate ? clock.format(new Date(c.authorDate)) : undefined) }
	];
	const day = (c: CommitRow) => {
		const at = new Date(c.authorDate ?? '');
		if (Number.isNaN(+at)) return 'No date';
		const days = Math.round((new Date().setHours(0, 0, 0, 0) - new Date(at).setHours(0, 0, 0, 0)) / 86_400_000);
		return days === 0 ? 'Today' : days === 1 ? 'Yesterday' : at.toLocaleDateString('en', { month: 'short', day: 'numeric', ...(at.getFullYear() === new Date().getFullYear() ? {} : { year: 'numeric' }) });
	};
	const days = $derived.by(() => {
		const out: { name: string; commits: CommitRow[] }[] = [];
		for (const c of list.data?.commits ?? []) {
			const name = day(c);
			if (out.at(-1)?.name === name) out.at(-1)!.commits.push(c);
			else out.push({ name, commits: [c] });
		}
		return out;
	});
	const ref = $derived(param('ref') || list.data?.ref || '');
	const sel = $derived(param('sel'));
	const href = (c: CommitRow) => withQuery(path('projects', project, 'commits', c.sha), { repo: repoSlug(where.owner, where.repo) });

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
	{#if device.mac}{@render branch()}{/if}
	<RepoPick repos={overview.data?.githubRepos} />
{/snippet}
{#snippet branch()}{#if list.data?.refs?.length}<RefPick label="Branch" value={ref} options={list.data.refs} onpick={(v) => change('ref', v)} />{/if}{/snippet}
{#snippet actions()}
	{#if !device.mac}{@render branch()}{/if}
	{#if me.isMember}
		<Menu
			label="Commit actions"
			items={[
				...(targets.length && me.canPick(project) && !picked ? [{ label: force ? 'Pick one to force-push' : 'Pick several to cherry-pick', icon: 'check', onclick: () => (picked = []) } as const] : []),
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
{#snippet main()}
	{#if picked}
		<Btn
			primary
			disabled={force ? picked.length !== 1 : !picked.length || picked.length > 20}
			onclick={() => {
				target = targets[0];
				sheet = true;
			}}>{force ? 'Force-push…' : `Cherry-pick ${picked.length}…`}</Btn
		>
		<Btn onclick={() => (picked = undefined)}>Cancel</Btn>
	{/if}
{/snippet}

<Page
	title="Commits"
	subtitle={[project, ref === 'HEAD' ? '' : ref].filter(Boolean).join(', ')}
	back={device.phone ? path('projects', project) : undefined}
	controls={device.mac || (overview.data?.githubRepos?.length ?? 0) > 1 ? controls : undefined}
	actions={picked && device.pad ? undefined : actions}
	main={picked ? main : undefined}
	sideOpen={!!sel}
>
	{#snippet side()}
		{#if sel}{#key sel}<CommitView {project} sha={sel} {...where} pane />{/key}{:else}<Empty title="No commit selected" />{/if}
	{/snippet}
	<State of={list}>
		{#snippet children(d)}
			{#if d.openCherryPickJob}
				<div class="notice">
					<Icon name="warn" size={18} />
					<span class="grow">A cherry-pick onto {d.openCherryPickJob.target} stopped on a conflict.</span>
					<Btn href={to(path('projects', project, 'cherrypick', d.openCherryPickJob.id))}>Resolve</Btn>
				</div>
			{/if}
			{#each days as g, i (i)}
				<Section title={g.name}>
					<div class="day">
						<Board label="Commits, {g.name}" rows={g.commits} {cols} key={(c) => c.sha} {href} selected={sel} onselect={(k) => setParam('sel', k)} checked={picked} oncheck={(k) => (picked = force ? k.slice(-1) : k)} canCheck={(c) => force || !picked || picked.length < 20 || picked.includes(c.sha)} />
					</div>
				</Section>
			{:else}<Empty title="No commits" text="This branch has none, or this clone does not have them yet. Fetch and look again." />{/each}
			{#if page > 1 || d.hasNext}
				<div class="hrow">
					<Btn disabled={page <= 1} onclick={() => setParam('page', page > 2 ? String(page - 1) : undefined)}>Newer</Btn>
					<Btn disabled={!d.hasNext} onclick={() => setParam('page', String(page + 1))}>Older</Btn>
				</div>
			{/if}
		{/snippet}
	</State>
</Page>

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
	/* The heading names the day, so the tables need none. The row stays, because it sets the
	   widths of the columns. */
	.day :global(thead) {
		visibility: hidden;
	}
	.day :global(thead :is(th, button)) {
		height: 0;
		font-size: 0;
		line-height: 0;
	}
	.day :global(thead th) {
		padding-block: 0;
	}
</style>
