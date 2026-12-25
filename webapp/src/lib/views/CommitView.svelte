<script lang="ts">
	import { path, post, withQuery } from '#lib/api.ts';
	import { exact, plural, sha7 } from '#lib/format.ts';
	import { me } from '#lib/me.svelte.ts';
	import { open, prPath, to } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { CherryPickResult, CommitRevertResult, CommitRow, ProjectOverview } from '#lib/types.ts';
	import { Btn, Field, FormSheet, KV, Row, Section, State } from '#lib/ui/index.ts';
	import { dialogs } from '#lib/ui/dialogs.svelte.ts';
	import Dispatch from './Dispatch.svelte';
	import RecordHead from './RecordHead.svelte';
	import { repoSlug } from './repo';

	let { project, sha, owner, repo, pane }: { project: string; sha: string; owner?: string; repo?: string; pane?: boolean } = $props();
	const at = $derived(path('projects', project, 'commits', sha));
	const where = $derived(owner && repo ? { owner, repo } : {});
	const slug = $derived(repoSlug(owner, repo));
	const one = new Resource<CommitRow>(() => withQuery(at, where));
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
</script>

<State of={one}>
	{#snippet children(c)}
		{const targets = $derived(c.revertTargets ?? [])}
		<div class="record">
			<div class="stack">
				<RecordHead title={c.subject || sha7(sha)} href={pane ? withQuery(at, { repo: slug }) : undefined}>
					{#snippet facts()}<span class="mono">{c.shortSha || sha7(sha)}</span><span>{c.authorName}</span><span>{exact(c.authorDate)}</span>{/snippet}
					<Btn primary icon="diff" href={to(at + '/diff', { repo: slug })}>{plural(c.files?.length, 'file')} +{c.totalAdds ?? 0} −{c.totalDels ?? 0}</Btn>
					<Btn icon="code" href={to(path('projects', project, 'code'), { commit: sha, repo: slug })}>Browse code</Btn>
					{#if onto.length && overview.data && me.canPick(project)}
						<Btn
							onclick={() => {
								target = onto[0];
								picking = true;
							}}>{force ? 'Force-push…' : 'Cherry-pick…'}</Btn
						>
					{/if}
					{#if targets.length && me.canPick(project)}
						<Btn
							onclick={() => {
								target = targets[0].branch;
								reverting = true;
							}}>Revert…</Btn
						>
					{/if}
				</RecordHead>
				<div class="record-grid">
					<div class="stack">
						{#if c.body?.trim()}<Section title="Message"><pre>{c.body.trim()}</pre></Section>{/if}
						{#if c.files?.length}
							<Section title="Files">
								{#each c.files.slice(0, 100) as f (f.path)}
									<div class="file row"><span class="grow">{f.path}</span>{#if f.binary}<span class="sec">binary</span>{:else}<span class="add nums">+{f.adds ?? 0}</span><span class="del nums">−{f.dels ?? 0}</span>{/if}</div>
								{/each}
								{#if c.files.length > 100}<Row href={to(at + '/diff', { repo: slug })} title="All {c.files.length} files" />{/if}
							</Section>
						{/if}
					</div>
					<div class="stack">
						<Section title="Details"><KV label="Commit" value={c.sha} mono /><KV label="Author" value={c.authorName} /><KV label="Email" value={c.authorEmail} /></Section>
						<Dispatch {project} kind="review" heading="Review this commit" body={where} actions={[{ label: 'Review commit', icon: 'reviews', path: at + '/review' }]} />
					</div>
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
	{/snippet}
</State>

<style>
	pre {
		padding: 14px 16px;
		white-space: pre-wrap;
		overflow-wrap: anywhere;
		font-family: var(--mono);
		font-size: 13px;
		line-height: 19px;
	}
	.file {
		display: flex;
		gap: 8px;
		padding: 9px 16px;
		font-size: 13px;
		overflow-wrap: anywhere;
	}
	.file + .file {
		border-top: 0.5px solid var(--line);
	}
	:global([data-ui='mac']) pre {
		padding: 12px 0;
		font-size: 12px;
	}
	:global([data-ui='mac']) .file {
		padding: 5px 0;
		font-size: 12px;
	}
</style>
