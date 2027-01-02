<script lang="ts">
	import { path, post, withQuery } from '#lib/api.ts';
	import { exact, plural, sha7 } from '#lib/format.ts';
	import { me } from '#lib/me.svelte.ts';
	import { open, prPath, to } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { CherryPickResult, CommitRevertResult, CommitRow, ProjectOverview } from '#lib/types.ts';
	import { Btn, Field, FormSheet, KV, Menu, Page, Row, Section, State, type MenuItem } from '#lib/ui/index.ts';
	import { dialogs } from '#lib/ui/dialogs.svelte.ts';
	import ModelField from './ModelField.svelte';
	import RecordHead from './RecordHead.svelte';
	import { repoSlug } from './repo';
	import { start } from './start';

	let { project, sha, owner, repo, pane }: { project: string; sha: string; owner?: string; repo?: string; pane?: boolean } = $props();
	const at = $derived(path('projects', project, 'commits', sha));
	const where = $derived(owner && repo ? { owner, repo } : {});
	const slug = $derived(repoSlug(owner, repo));
	const one = new Resource<CommitRow>(() => withQuery(at, where));
	const diff = $derived(to(at + '/diff', { repo: slug }));
	const targets = $derived(one.data?.revertTargets ?? []);
	const FEW = 12;
	const isPicture = (p: string) => /\.(png|jpe?g|gif|webp|avif|ico)$/i.test(p);
	let all = $state(false);
	let reviewing = $state(false);
	let extra = $state('');
	let model = $state('');
	let reverting = $state(false);
	let target = $state('');

	const overview = new Resource<ProjectOverview>(() => path('projects', project));
	// Some projects move a branch to a commit instead of copying commits onto it.
	const force = $derived(!!overview.data?.forcePushTargets);
	const onto = $derived(one.data?.cherryPickTargets ?? []);
	let picking = $state(false);
	async function pick() {
		const base = path('projects', project, 'commits');
		if (force) {
			await post(base + '/force-push', { target, sha, ...where });
			return dialogs.say(`${target} now points at ${sha7(sha)}.`);
		}
		const r = await post<CherryPickResult>(base + '/cherrypick', { target, shas: [sha], ...where });
		if (r.conflict && r.jobId) return void (await open(path('projects', project, 'cherrypick', r.jobId)));
		dialogs.say(r.noop ? `${target} already has this commit’s changes. Nothing was pushed.` : `Picked ${sha7(sha)} onto ${target}.`);
	}

	async function revert() {
		const r = await post<CommitRevertResult>(at + '/revert', { target, ...where });
		const on = r.target || target;
		dialogs.say(
			r.status === 'pr_opened'
				? `Opened a pull request that reverts ${sha7(sha)} on ${on}.`
				: r.status === 'pr_exists'
					? `A pull request already reverts ${sha7(sha)} on ${on}.`
					: r.status === 'noop'
						? `${on} no longer has this commit’s changes. Nothing was pushed.`
						: `Reverted ${sha7(sha)} on ${on}.`
		);
		const pr = r.url?.match(/\/prs\/([^/]+)\/([^/]+)\/(\d+)/);
		if (pr) await open(prPath(pr[1], pr[2], +pr[3]));
	}
	const menu = $derived<MenuItem[]>([
		{ label: 'Browse the code at this commit', icon: 'code', href: to(path('projects', project, 'code'), { commit: sha, repo: slug }) },
		// Without the main button at the bottom, this is the way to it on the commit's page.
		...(!me.canStart(project) && !pane && onto.length && overview.data && me.canPick(project) ? [{ label: force ? 'Force-push…' : 'Cherry-pick…', icon: 'copy' as const, onclick: () => ((target = onto[0]), (picking = true)) }] : []),
		...(targets.length && me.canPick(project) ? [{ label: 'Revert…', icon: 'history' as const, onclick: () => ((target = targets[0].branch), (reverting = true)) }] : [])
	]);
</script>

{#snippet review()}{#if me.canStart(project)}<Btn primary onclick={() => (reviewing = true)}>Review…</Btn>{/if}{/snippet}
{#snippet pickOne()}{#if onto.length && overview.data && me.canPick(project)}<Btn onclick={() => ((target = onto[0]), (picking = true))}>{force ? 'Force-push…' : 'Cherry-pick…'}</Btn>{/if}{/snippet}

{#snippet body()}
	<State of={one}>
		{#snippet children(c)}
			<div class="record">
				<div class="stack">
					<RecordHead title={c.subject || sha7(sha)} href={pane ? withQuery(at, { repo: slug }) : undefined}>
						{#snippet facts()}{#if pane}<span class="mono">{c.shortSha || sha7(sha)}</span>{/if}<span>{c.authorName}</span><span>{exact(c.authorDate)}</span>{/snippet}
						{#if pane}{@render review()}{@render pickOne()}<Menu items={menu} label="Commit actions" />{/if}
					</RecordHead>
					{#if c.body?.trim()}<p class="body">{c.body.trim()}</p>{/if}
					<div class="record-grid">
						{#if c.files?.length}
							<Section title="Files" count={c.files.length}>
								{#snippet actions()}<Btn href={diff}>Changes <span class="add nums">+{c.totalAdds ?? 0}</span> <span class="del nums">−{c.totalDels ?? 0}</span></Btn>{/snippet}
								{#each c.files.slice(0, all ? 200 : FEW) as f (f.path)}
									<div class="file row"><span class="grow mono">{f.path}</span>{#if f.binary}<span class="sec">{isPicture(f.path) ? 'Picture' : 'Binary'}</span>{:else}<span class="nums"><span class="add">+{f.adds ?? 0}</span> <span class="del">−{f.dels ?? 0}</span></span>{/if}</div>
								{/each}
								{#if !all && c.files.length > FEW}<div class="more"><Btn onclick={() => (all = true)}>Show {Math.min(c.files.length, 200) - FEW} more</Btn></div>
								{:else if c.files.length > 200}<Row href={diff} title="All {c.files.length} files" />{/if}
							</Section>
						{:else}<p class="sec">This commit changes no files.</p>{/if}
						<Section title="Details"><KV label="Commit"><span class="mono">{sha7(c.sha)}</span> <Btn plain icon="copy" label="Copy the whole SHA" done="Copied." onclick={() => navigator.clipboard.writeText(c.sha)} /></KV><KV label="Author" value={c.authorName} /><KV label="Email" value={c.authorEmail} /></Section>
					</div>
				</div>
			</div>
			<FormSheet
				title="Revert {sha7(sha)}"
				ok="Revert"
				note={targets.find((t) => t.branch === target)?.pullRequest ? 'Opens a pull request that undoes this commit.' : 'Pushes a commit that undoes this one straight to the branch.'}
				bind:open={reverting}
				submit={revert}
			>
				<Field label="Branch" bind:value={target} options={targets.map((t) => t.branch)} />
			</FormSheet>
			<FormSheet
				title="{force ? 'Force-push' : 'Cherry-pick'} {sha7(sha)}"
				ok={force ? 'Force-push' : 'Cherry-pick'}
				note={force ? 'The branch is moved to this commit on the remote. Commits only on that branch are dropped from it.' : 'Copies this commit onto the branch and pushes it.'}
				bind:open={picking}
				submit={pick}
			>
				<Field label="Branch" bind:value={target} options={onto} />
			</FormSheet>
			<FormSheet title="Review {sha7(sha)}" ok="Start the review" note="An agent reads this commit and files what it finds as GitHub issues." bind:open={reviewing} submit={() => start(at + '/review', { ...where, ...(extra.trim() ? { extra: extra.trim() } : {}), ...(model ? { model } : {}) })}>
				<Field label="Extra instructions" rows={3} placeholder="Optional" bind:value={extra} />
				<ModelField {project} kind="review" bind:value={model} />
			</FormSheet>
		{/snippet}
	</State>
{/snippet}

{#if pane}{@render body()}
{:else}
	{#snippet actions()}<Menu items={menu} label="Commit actions" />{/snippet}
	{#snippet main()}{@render review()}{@render pickOne()}{/snippet}
	<Page title={one.data?.subject || sha7(sha)} subtitle={one.data?.shortSha || sha7(sha)} inline late back={withQuery(path('projects', project, 'commits'), { repo: slug })} {actions} main={one.data && me.canStart(project) ? main : undefined}>{@render body()}</Page>
{/if}

<style>
	.body {
		max-width: 76ch;
		white-space: pre-wrap;
		overflow-wrap: anywhere;
	}
	.file {
		display: flex;
		align-items: baseline;
		gap: 14px;
		padding: 11px var(--bleed) 11px 0;
		font-size: 15px;
		line-height: 20px;
		overflow-wrap: anywhere;
	}
	.file + .file {
		border-top: 1px solid var(--line);
	}
	.more {
		padding-top: 12px;
	}
	:global([data-ui='mac']) .file {
		padding-block: 7px;
		font-size: 13px;
	}
</style>
