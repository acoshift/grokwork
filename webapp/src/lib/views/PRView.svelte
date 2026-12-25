<script lang="ts">
	import { path, post } from '#lib/api.ts';
	import { ago, exact, label, person, plural, sha7 } from '#lib/format.ts';
	import { me } from '#lib/me.svelte.ts';
	import { prPath, sessionPath, to } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { PRDetail, TeamReview } from '#lib/types.ts';
	import { Btn, Field, FormSheet, Icon, KV, Markdown, Row, Section, State, Status, Toggle } from '#lib/ui/index.ts';
	import BoundSessions from './BoundSessions.svelte';
	import Comments from './Comments.svelte';
	import Dispatch from './Dispatch.svelte';
	import RecordHead from './RecordHead.svelte';

	let { owner, repo, n, pane, onload }: { owner: string; repo: string; n: string | number; pane?: boolean; onload?: (pr: PRDetail) => void } = $props();
	const at = (...rest: string[]) => path('prs', owner, repo, n, ...rest);
	const one = new Resource<PRDetail>(() => at(), { live: ['ship'], poll: () => 30_000 });
	$effect(() => {
		if (one.data) onload?.(one.data);
	});

	// A verdict is about the commit the reader saw. The page refreshes behind
	// them, so the head they opened is kept and a newer one is called out.
	let seen = $state<string>();
	const head = $derived(one.data?.headSha);
	$effect(() => {
		if (seen === undefined && head) seen = head;
	});
	const moved = $derived(!!seen && !!head && seen !== head);

	const isOpen = $derived((one.data?.state ?? '').toUpperCase() === 'OPEN');

	type Form = 'team' | 'github' | 'request' | 'comment' | 'update' | 'merge';
	let form = $state<Form>();
	let text = $state('');
	let choice = $state('');
	let mirror = $state(false);
	let who = $state('');
	function show(f: Form, value = '') {
		text = '';
		who = '';
		choice = value;
		form = f;
	}
	const is = (f: Form) => () => form === f;
	const shut = (v: boolean) => {
		if (!v) form = undefined;
	};
	async function send(action: string[], body: Record<string, unknown> = {}) {
		await post(at(...action), body);
		await one.reload();
	}

	const verdictWord: Record<string, string> = { approve: 'Approved', approved: 'Approved', changes_requested: 'Requested changes', commented: 'Commented' };
	const fresh = (r: TeamReview) => (r.headSha === head ? '' : r.verdict === 'changes_requested' ? 'still blocks' : 'older commit');
</script>

<State of={one}>
	{#snippet children(pr)}
		<div class="record">
			<div class="stack">
				<RecordHead title={pr.title ?? ''} href={pane ? prPath(owner, repo, +n) : undefined} external={pr.githubUrl}>
					{#snippet facts()}
						<span class="mono">{owner}/{repo}#{n}</span>
						<Status text={pr.isDraft && isOpen ? 'draft' : pr.state} />
						<Status text={pr.reviewDecision} />
						<Status text={pr.checks} />
					{/snippet}
					{#if isOpen && me.canMerge(pr.project)}<Btn primary icon="ship" onclick={() => show('merge')}>Merge…</Btn>{/if}
					<Btn icon="diff" href={to(at('diff'))}>
						{plural(pr.changedFiles, 'file')} <span class="add nums">+{pr.additions ?? 0}</span> <span class="del nums">−{pr.deletions ?? 0}</span>
					</Btn>
					{#if me.canStart(pr.project)}<Btn icon="ask" href={to(at('ask'))}>Ask</Btn>{/if}
				</RecordHead>
				{#if moved}
					<div class="note">
						<Icon name="warn" size={18} />
						<span class="grow">New commits were pushed. Reload before you review.</span>
						<Btn onclick={() => (seen = head)}>Reload</Btn>
					</div>
				{/if}
				{#if pr.mergeJob?.status}
					<div class="note">
						<span class="grow">Merge {[label(pr.mergeJob.status).toLowerCase(), pr.mergeJob.phase].filter(Boolean).join(': ')}{pr.mergeJob.error ? `. ${pr.mergeJob.error}` : ''}</span>
						{#if pr.mergeJob.fixThreadId}<Btn href={to(sessionPath(pr.mergeJob.fixThreadId))}>Open fix session</Btn>{/if}
					</div>
				{/if}
				<div class="record-grid">
					<div class="stack">
						{#if pr.body}<Section title="Description" padded foot={pr.truncated ? 'The rest is on GitHub.' : undefined}><Markdown text={pr.body} project={pr.project} /></Section>{/if}
						<Comments comments={pr.comments} omitted={pr.commentsOmitted} project={pr.project} />
						{#if pr.project}
							<Dispatch
								project={pr.project}
								kind="review"
								hits={pr.fixHits}
								actions={[
									...(isOpen
										? ([
												{ label: 'Address CI', icon: 'bolt', path: at('address-ci') },
												{ label: 'Address review', icon: 'pencil', path: at('address-review') },
												{ label: 'Resolve conflicts', icon: 'worktrees', path: at('resolve-conflicts') }
											] as const)
										: []),
									{ label: 'Review in new session', icon: 'reviews', path: at('agent-review'), fresh: true }
								]}
							/>
						{/if}
					</div>
					<div class="stack">
						<Section title="Details">
							<KV label="Author" value={pr.author} />
							<KV label="Branch" value={pr.headRef} mono />
							<KV label="Into" value={pr.baseRef} mono />
							<KV label="Head" value={sha7(pr.headSha)} mono />
							{#if isOpen}<KV label="Mergeable" value={label(pr.mergeStateStatus || pr.mergeable)} />{/if}
							<KV label="Project" value={pr.project} />
						</Section>
						<Section title="Team review" foot="Grokwork-local verdict. This is not a GitHub approval.">
							{#each pr.teamReviews ?? [] as r (r.id)}
								<Row title="{person(r.reviewerName, r.reviewerId)}: {(verdictWord[r.verdict ?? ''] ?? label(r.verdict)).toLowerCase()}" sub={r.body}>
									{#snippet meta()}
										<span title={exact(r.at)}>{ago(r.at)}</span><span class="mono">{sha7(r.headSha)}</span>{#if fresh(r)}<Status text={fresh(r)} as="warning" />{/if}
									{/snippet}
								</Row>
							{/each}
							{#each pr.pendingReviewRequests ?? [] as r (r.id)}
								<Row title="Waiting for {person(r.reviewerName, r.reviewerId)}" sub={r.note}>
									{#snippet meta()}<span>Asked by {person(r.requesterName, r.requesterId)}</span>{/snippet}
									{#snippet end()}{#if me.canTeamReview}<Btn plain icon="close" label="Cancel request" onclick={() => send(['review-requests', 'cancel'], { requestId: r.id })} />{/if}{/snippet}
								</Row>
							{/each}
							{#if !pr.teamReviews?.length && !pr.pendingReviewRequests?.length}<Row sub="No team reviews yet." />{/if}
							{#if isOpen && me.canTeamReview}
								<Row title="Add team review…" onclick={() => show('team', 'approve')} />
								<Row title="Request a team review…" onclick={() => show('request')} />
							{/if}
						</Section>
						{#if me.canGitHub(pr.project)}
							<Section title="GitHub" foot="These act on GitHub as the server’s GitHub account.">
								<Row title="Comment…" onclick={() => show('comment')} />
								{#if isOpen}
									<Row title="GitHub review…" onclick={() => show('github', 'approve')} />
									<Row title="Update branch…" onclick={() => show('update', 'merge')} />
									<div class="close">
										<Btn danger confirm={{ title: 'Close this pull request?', message: 'It is closed on GitHub without merging.', ok: 'Close pull request', danger: true }} onclick={() => send(['close'])}>Close pull request…</Btn>
									</div>
								{/if}
							</Section>
						{/if}
						<BoundSessions sessions={pr.sessions} />
					</div>
				</div>
			</div>
		</div>

		<FormSheet title="Merge #{n}" ok="Merge" done="Merge started." note="Grokwork waits for checks, starts a fix session if they fail or conflict, then merges. It runs in the background." bind:open={is('merge'), shut} submit={() => send(['merge'], choice ? { method: choice } : {})}>
			<Field label="Method" bind:value={choice} options={[{ value: '', label: 'Default' }, { value: 'merge', label: 'Merge commit' }, { value: 'squash', label: 'Squash' }, { value: 'rebase', label: 'Rebase' }]} />
		</FormSheet>
		<FormSheet
			title="Team review"
			ok="Save review"
			note={moved ? 'New commits were pushed since you opened this. Your verdict is for the commit you saw.' : 'Grokwork-local verdict. This is not a GitHub approval.'}
			disabled={choice !== 'approve' && !text.trim()}
			bind:open={is('team'), shut}
			submit={() => send(['reviews'], { verdict: choice, body: text.trim(), headSha: seen, ...(me.canMirrorReview ? { mirror } : {}) })}
		>
			<Field label="Verdict" bind:value={choice} options={[{ value: 'approve', label: 'Approve' }, { value: 'changes_requested', label: 'Request changes' }, { value: 'commented', label: 'Comment only' }]} />
			<Field label="Message" rows={5} bind:value={text} />
			{#if me.canMirrorReview}<Toggle label="Also post it as a comment on GitHub" bind:checked={mirror} />{/if}
		</FormSheet>
		<FormSheet
			title="GitHub review"
			ok={choice === 'approve' ? 'Approve on GitHub' : 'Send to GitHub'}
			note="Files a real GitHub review as the server’s GitHub account. An approval counts for branch protection."
			disabled={choice !== 'approve' && !text.trim()}
			bind:open={is('github'), shut}
			submit={() => send(['github-reviews'], { verdict: choice, body: text.trim() })}
		>
			<Field label="Verdict" bind:value={choice} options={[{ value: 'approve', label: 'Approve' }, { value: 'request-changes', label: 'Request changes' }, { value: 'comment', label: 'Comment' }]} />
			<Field label="Message" rows={5} bind:value={text} />
		</FormSheet>
		<FormSheet title="Request a team review" ok="Request" disabled={!who.trim()} bind:open={is('request'), shut} submit={() => send(['review-requests'], { reviewerId: who.trim(), note: text.trim(), headSha: seen })}>
			<Field label="Reviewer’s account id" mono bind:value={who} />
			<Field label="Note" rows={3} placeholder="Optional" bind:value={text} />
		</FormSheet>
		<FormSheet title="Comment on GitHub" ok="Comment" disabled={!text.trim()} bind:open={is('comment'), shut} submit={() => send(['comments'], { body: text.trim() })}>
			<Field label="Comment" rows={6} bind:value={text} />
		</FormSheet>
		<FormSheet title="Update branch" ok="Update" bind:open={is('update'), shut} submit={() => send(['update-branch'], { method: choice, expectedHead: seen })}>
			<Field label="Method" bind:value={choice} options={[{ value: 'merge', label: 'Merge the base into the branch' }, { value: 'rebase', label: 'Rebase onto the base' }]} />
		</FormSheet>
	{/snippet}
</State>

<style>
	.note {
		display: flex;
		align-items: center;
		gap: 10px;
		padding: 10px 14px;
		border-radius: 14px;
		background: color-mix(in srgb, var(--orange) 13%, transparent);
		overflow-wrap: anywhere;
	}
	.close {
		padding: 10px 16px 14px;
		border-top: 0.5px solid var(--line);
	}
	:global([data-ui='mac']) .note {
		border-radius: 8px;
	}
	:global([data-ui='mac']) .close {
		padding: 10px 0;
	}
</style>
