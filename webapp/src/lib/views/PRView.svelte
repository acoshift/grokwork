<script lang="ts">
	import { page } from '$app/state';
	import { path, post, withQuery } from '#lib/api.ts';
	import { ago, exact, label, person, plural, refName, sha7, tokens, type Tone } from '#lib/format.ts';
	import { device } from '#lib/device.svelte.ts';
	import { changed } from '#lib/live.ts';
	import { me } from '#lib/me.svelte.ts';
	import { param, prPath, sessionPath, to } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import { prCounts, prTrack } from '#lib/slashes.ts';
	import type { PRDetail, TeamReview } from '#lib/types.ts';
	import { Btn, Field, FormSheet, Icon, KV, Markdown, Menu, Page, Row, Section, Segmented, State, Status, Toggle, Track, type MenuItem } from '#lib/ui/index.ts';
	import { checkLog, checkTook } from './checks.ts';
	import type { ConfirmOptions } from '#lib/ui/dialogs.svelte.ts';
	import { shell } from '#lib/ui/shell.svelte.ts';
	import BoundSessions from './BoundSessions.svelte';
	import Clamp from './Clamp.svelte';
	import Comments from './Comments.svelte';
	import CopyLink from './CopyLink.svelte';
	import DeepReview from './DeepReview.svelte';
	import Dispatch from './Dispatch.svelte';
	import GitHubChecks from './GitHubChecks.svelte';
	import MessageForm from './MessageForm.svelte';
	import QuickReview from './QuickReview.svelte';
	import RecordHead from './RecordHead.svelte';
	import ServerChecks from './ServerChecks.svelte';
	import { start } from './start';

	let { owner, repo, n, pane }: { owner: string; repo: string; n: string | number; pane?: boolean } = $props();
	const at = (...rest: string[]) => path('prs', owner, repo, n, ...rest);
	const name = $derived(refName(repo, n));
	// A repository can be in several projects. The address says which one is meant.
	const project = $derived(page.params.project || param('project'));
	const one = new Resource<PRDetail>(() => withQuery(at(), { project }), { live: ['ship', 'checks'], poll: () => 30_000 });
	const back = $derived(shell.cameTo(at()) || (one.data?.project ? path('projects', one.data.project, 'ship') : '/ship'));

	// A verdict is about the commit the reader saw. The page refreshes behind
	// them, so the head they opened is kept and a newer one is called out.
	let seen = $state<string>();
	const head = $derived(one.data?.headSha);
	$effect(() => {
		if (seen === undefined && head) seen = head;
	});
	const moved = $derived(!!seen && !!head && seen !== head);

	const merging = $derived(!!one.data?.mergeJob?.active);
	const conflict = $derived(one.data?.mergeStateStatus === 'DIRTY' || one.data?.mergeable === 'CONFLICTING');
	const behind = $derived(one.data?.mergeStateStatus === 'BEHIND' && !conflict);
	const METHODS = [
		{ value: 'squash', label: 'Squash' },
		{ value: 'merge', label: 'Merge' },
		{ value: 'rebase', label: 'Rebase' }
	];
	const TEAM: Record<string, string> = { changes_requested: 'Changes requested', approved: 'Approved', review_requested: 'Review requested', stale_approvals: 'Approved an older commit' };
	const isOpen = $derived((one.data?.state ?? '').toUpperCase() === 'OPEN');

	const canMerge = $derived(isOpen && !merging && me.canMerge(one.data?.project));

	interface Todo {
		title: string;
		status?: string;
		tone: Tone;
		sub?: string;
		/** Beside the button. */
		log?: string;
		button?: string;
		href?: string;
		confirm?: ConfirmOptions;
		run?: () => Promise<unknown>;
	}
	/** Who asked for changes here, by the newest verdict of each person. GitHub does not say who. */
	const asked = $derived.by(() => {
		const last = new Map<string, TeamReview>();
		for (const r of (one.data?.teamReviews ?? []).toSorted((a, b) => Date.parse(a.at ?? '') - Date.parse(b.at ?? ''))) if (r.verdict !== 'commented') last.set(r.reviewerId || r.id, r);
		const who = [...last.values()].filter((r) => r.verdict === 'changes_requested');
		if (!who.length) return { title: 'A review on GitHub asked for changes' };
		return { title: `${new Intl.ListFormat('en').format(who.map((r) => person(r.reviewerName, r.reviewerId)))} asked for changes`, sub: who.length === 1 ? who[0].body : undefined };
	});
	/** Which checks failed on GitHub, by name when it is one. */
	function failed(pr: PRDetail, c: ReturnType<typeof prCounts>): { title: string; status?: string; sub?: string; log?: string } {
		const bad = pr.checkRuns?.filter((r) => r.result === 'fail') ?? [];
		const rest = c.running ? `${plural(c.running, 'other check')} still ${c.running === 1 ? 'runs' : 'run'}.` : c.passed ? `${c.passed === 1 ? 'The other one' : `The other ${c.passed}`} passed.` : '';
		if (bad.length !== 1) return { title: 'Checks on GitHub', status: `${c.failed} of ${c.passed + c.failed + c.running} failed`, sub: bad.map((r) => r.name).join(', ') };
		const time = checkTook(bad[0]);
		return { title: `The ${bad[0].name} check failed`, sub: [time && `After ${time}.`, rest].filter(Boolean).join(' '), log: checkLog(bad[0]) };
	}
	/** What is between this pull request and its merge, each with the way to deal with it. */
	const todo = $derived.by((): Todo[] => {
		const pr = one.data;
		if (!pr || !isOpen || merging) return [];
		const list: Todo[] = [];
		const may = me.canStart(pr.project);
		const go = (action: string) => () => start(at(action), { project: pr.project, ...(pr.fixHits?.length && action !== 'resolve-conflicts' ? { threadId: pr.fixHits[0].sessionId } : {}) });
		const gh = prCounts(pr);
		if (gh.failed) list.push({ ...failed(pr, gh), tone: 'bad', ...(may ? { button: 'Fix', confirm: { title: 'Fix the failing checks?', message: 'An agent reads the logs, fixes the code, and pushes to this branch.', ok: 'Fix' }, run: go('address-ci') } : {}) });
		else if (gh.running) list.push({ title: 'Checks on GitHub', status: 'Running', tone: 'active', sub: `${gh.passed} of ${gh.passed + gh.running} done` });
		const run = pr.serverChecks?.old ? undefined : pr.serverChecks?.run;
		for (const c of run?.checks ?? []) {
			if (c.status === 'failed') list.push({ title: `The ${c.name} check failed`, tone: 'bad', sub: c.error || 'On this server.', button: 'Log', href: to(path('projects', pr.project ?? '', 'checks', run!.id)) });
			else if (c.status === 'running' || c.status === 'queued') list.push({ title: c.name, status: c.status === 'running' ? 'Running' : 'Waiting', tone: 'active', button: 'Log', href: to(path('projects', pr.project ?? '', 'checks', run!.id)) });
		}
		if (conflict) list.push({ title: `Conflicts with ${pr.baseRef}`, status: 'Cannot merge', tone: 'bad', ...(may ? { button: 'Resolve', confirm: { title: 'Resolve the conflicts?', message: 'A new session brings the branch up to date and resolves them.', ok: 'Resolve' }, run: go('resolve-conflicts') } : {}) });
		if (pr.reviewDecision === 'CHANGES_REQUESTED' || pr.teamRollup === 'changes_requested') list.push({ ...asked, tone: 'bad', ...(may ? { button: 'Fix', confirm: { title: 'Fix what the reviews ask for?', message: 'An agent reads the reviews, changes the code, and pushes to this branch.', ok: 'Fix' }, run: go('address-review') } : {}) });
		else if (pr.reviewDecision === 'REVIEW_REQUIRED') list.push({ title: 'A review on GitHub', status: 'Needed', tone: 'warning' });
		const need = pr.quickReview?.old ? undefined : pr.quickReview?.need;
		if (need === 'review' || need === 'look') list.push({ title: need === 'review' ? 'Read it first' : 'Take a quick look', status: 'Needs you', tone: 'warning', sub: pr.quickReview?.reasons?.[0]?.text, button: 'Files', href: to(at('diff')) });
		if (behind) list.push({ title: `Behind ${pr.baseRef}`, status: 'Not up to date', tone: 'neutral', ...(me.canGitHub(pr.project) ? { button: 'Update', run: async () => show('update', 'merge') } : {}) });
		return list;
	});

	const menu = $derived.by((): MenuItem[] => {
		const pr = one.data;
		if (!pr) return [];
		const items: MenuItem[] = [];
		if (pr.githubUrl) items.push({ label: 'Open on GitHub', icon: 'external', href: pr.githubUrl });
		items.push({ label: 'Copy link', icon: 'copy', onclick: () => copier?.copy() });
		if (me.canWrite && pr.project) items.push({ label: 'Send to someone…', icon: 'inbox', onclick: () => (writing = true) });
		if (isOpen && me.canTeamReview && me.id) {
			items.push({ label: 'Add a team review…', icon: 'reviews', gap: true, onclick: () => show('team', 'approve') });
			if (pr.reviewers?.length) items.push({ label: 'Ask for a team review…', icon: 'account', onclick: () => show('request') });
		}
		if (me.canGitHub(pr.project)) {
			items.push({ label: 'Comment on GitHub…', icon: 'pencil', gap: true, onclick: () => show('comment') });
			if (isOpen) {
				items.push({ label: 'Review on GitHub…', icon: 'check', onclick: () => show('github', 'approve') });
				if (behind) items.push({ label: 'Update branch…', icon: 'worktrees', onclick: () => show('update', 'merge') });
				items.push({ label: 'Close pull request…', icon: 'close', danger: true, gap: true, confirm: { title: 'Close this pull request?', message: 'It is closed on GitHub without merging.', ok: 'Close pull request', danger: true }, onclick: () => send(['close']) });
			}
		}
		return items;
	});
	const lines = (v = 0) => (device.phone && v >= 1000 ? tokens(v) : v);
	let copier = $state<CopyLink>();

	type Form = 'team' | 'github' | 'request' | 'comment' | 'update' | 'merge';
	let form = $state<Form>();
	let text = $state('');
	let choice = $state('');
	let mirror = $state(true);
	let who = $state('');
	function show(f: Form, value = '') {
		text = '';
		who = one.data?.reviewers?.[0]?.id ?? '';
		choice = value;
		form = f;
	}
	const is = (f: Form) => () => form === f;
	let writing = $state(false);
	const shut = (v: boolean) => {
		if (!v) form = undefined;
	};
	async function send(action: string[], body: Record<string, unknown> = {}) {
		await post(at(...action), { ...body, project: one.data?.project });
		changed('ship'); // the table beside this
		if (action[0].startsWith('review')) void shell.counts?.refresh();
		await one.reload();
	}

	const verdictWord: Record<string, string> = { approve: 'Approved', approved: 'Approved', changes_requested: 'Requested changes', commented: 'Commented' };
	const fresh = (r: TeamReview) => (r.headSha === head ? '' : r.verdict === 'changes_requested' ? 'still blocks' : 'older commit');
</script>

{#snippet body()}
<State of={one}>
	{#snippet children(pr)}
		<div class="record">
			<div class="stack">
				<RecordHead title={pr.title ?? ''} href={pane ? to(prPath(owner, repo, +n), { project }) : undefined}>
					{#snippet facts()}
						{#if pane}<span>{name}</span>{/if}
						<span>{pr.author ? `${pr.author} wants to merge into ${pr.baseRef}` : `Into ${pr.baseRef}`}</span>
						{#if pr.createdAt}<span title={exact(pr.createdAt)}>{ago(pr.createdAt)}</span>{/if}
					{/snippet}
					{#if pane}
						{#if canMerge}<Btn primary onclick={() => show('merge', pr.mergeMethod || 'merge')}>Merge…</Btn>{/if}
						<Btn href={to(at('diff'))}>{@render files(pr)}</Btn>
						{#if me.canStart(pr.project)}<Btn href={to(at('ask'), { project })}>Ask</Btn>{/if}
						<Menu items={menu} label="Pull request actions" />
					{/if}
				</RecordHead>
				<Track steps={prTrack(pr)} />
				{#if moved}
					<div class="notice">
						<Icon name="warn" size={18} />
						<span class="grow">New commits were pushed. Reload before you review.</span>
						<Btn onclick={() => (seen = head)}>Reload</Btn>
					</div>
				{/if}
				{#if pr.mergeJob && (merging || (pr.mergeJob.status === 'failed' && isOpen))}
					<div class="notice">
						<span class="grow">{pr.mergeJob.phase || label(pr.mergeJob.status)}{pr.mergeJob.error ? `. ${pr.mergeJob.error}` : ''}</span>
						{#if (pr.mergeJob.ahead ?? 0) > 1}<span class="sec">{pr.mergeJob.ahead} ahead</span>{/if}
						{#if pr.mergeJob.fixThreadId}<Btn href={to(sessionPath(pr.mergeJob.fixThreadId))}>Open fix session</Btn>{/if}
						{#if merging && me.canMerge(pr.project) && pr.mergeJob.status !== 'merging'}<Btn confirm={{ title: 'Stop this merge?', message: 'The pull request leaves the merge queue and stays open. A fix session that is running goes on.', ok: 'Stop merging' }} onclick={() => send(['merge', 'cancel'])}>Stop merging</Btn>{/if}
					</div>
				{/if}
				<div class="record-grid">
					<div class="stack">
						{#if todo.length}
							<Section title="Before you merge" count={todo.length}>
								<!-- A check can have the same name on GitHub and on this server. -->
								{#each todo as t, i (i)}
									{#snippet button()}{#if t.log}<Btn href={t.log}>Log</Btn>{/if}{#if t.href}<Btn href={t.href}>{t.button}</Btn>{:else if t.run}<Btn confirm={t.confirm} onclick={t.run}>{t.button}</Btn>{/if}{/snippet}
									<Row title={t.title} status={t.status} tone={t.tone} sub={t.sub} end={t.href || t.run || t.log ? button : undefined} />
								{/each}
							</Section>
						{/if}
						<Section title="What it does" padded foot={pr.truncated ? 'The rest is on GitHub.' : undefined}>{#if pr.body}<Clamp><Markdown text={pr.body} project={pr.project} repo="{owner}/{repo}" /></Clamp>{:else}<p class="sec">No description.</p>{/if}</Section>
						{#if pr.quickReview}<QuickReview review={pr.quickReview} canRun={me.canStart(pr.project)} onrun={() => send(['quick-review'])} onfix={isOpen ? () => start(at('fix-findings'), { project: pr.project }) : undefined} />{/if}
						{#if pr.deepReview && pr.project}
							<DeepReview
								review={pr.deepReview}
								project={pr.project}
								onrun={(body) => send(['agent-review'], body)}
								onstop={async (id) => (await post(path('sessions', id, 'cancel'), {}), one.reload())}
								onfix={isOpen ? () => start(at('fix-findings'), { project: pr.project, review: 'deep' }) : undefined}
								onend={() => one.reload()}
							/>
						{/if}
						{#if pr.checkRuns?.length}<GitHubChecks runs={pr.checkRuns} />{/if}
						{#if pr.serverChecks}
							<ServerChecks checks={pr.serverChecks} project={pr.project ?? ''} canRun={isOpen && me.canStart(pr.project)} onrun={() => send(['checks'])} onstop={async (id) => (await post(path('projects', pr.project ?? '', 'checks', id, 'stop'), {}), one.reload())} />
						{/if}
						{#if pr.errorsAfterDeploy?.length}
							<Section title="New errors after its deploy" foot="First seen after a deploy with this pull request. Another change can be the reason.">
								{#each pr.errorsAfterDeploy as e (`${e.src}/${e.id}/${e.location}/${e.resource}`)}
									<Row title={e.title || e.id} sub={e.cause} href={withQuery(path('projects', pr.project ?? '', 'errors', e.src, e.id), { location: e.location, name: e.resource })}>
										{#snippet meta()}{#if e.env}<span>{e.env}</span>{/if}<span title={exact(e.firstSeen)}>{ago(e.firstSeen)}</span>{/snippet}
									</Row>
								{/each}
							</Section>
						{/if}
						<Comments comments={pr.comments} omitted={pr.commentsOmitted} project={pr.project} repo="{owner}/{repo}" />
						{#if pr.project}
							<Dispatch
								project={pr.project}
								kind="review"
								hits={pr.fixHits}
								body={{ project: pr.project }}
								actions={[
									...(isOpen
										? ([
												{ label: 'Address CI', icon: 'bolt', path: at('address-ci') },
												{ label: 'Address review', icon: 'pencil', path: at('address-review') }
											] as const)
										: []),
									...(isOpen && conflict ? ([{ label: 'Resolve conflicts', icon: 'worktrees', path: at('resolve-conflicts'), fresh: true }] as const) : [])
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
							{#if pr.updatedAt}<KV label="Updated"><span title={exact(pr.updatedAt)}>{ago(pr.updatedAt)}</span></KV>{/if}
							<KV label="Project" value={pr.project} />
						</Section>
						<Section title="Team review" foot="A verdict of your team here. This is not a GitHub approval.">
							{#if TEAM[pr.teamRollup ?? '']}<KV label="Result"><Status text={TEAM[pr.teamRollup!]} as={pr.teamRollup === 'approved' ? 'good' : 'warning'} /></KV>{/if}
							{#each pr.teamReviews ?? [] as r (r.id)}
								<Row title="{person(r.reviewerName, r.reviewerId)}: {(verdictWord[r.verdict ?? ''] ?? label(r.verdict)).toLowerCase()}" sub={r.body}>
									{#snippet meta()}
										<span title={exact(r.at)}>{ago(r.at)}</span><span class="mono">{sha7(r.headSha)}</span>{#if fresh(r)}<Status text={fresh(r)} as="warning" />{/if}{#if r.ghMirrorErr}<Status text="Not posted on GitHub: {r.ghMirrorErr}" as="bad" />{/if}
									{/snippet}
									{#snippet end()}{#if r.ghCommentUrl?.startsWith('https://')}<a href={r.ghCommentUrl} target="_blank" rel="noopener noreferrer">On GitHub</a>{/if}{/snippet}
								</Row>
							{/each}
							{#each pr.pendingReviewRequests ?? [] as r (r.id)}
								<Row title="Waiting for {person(r.reviewerName, r.reviewerId)}" sub={r.note}>
									{#snippet meta()}<span>Asked by {person(r.requesterName, r.requesterId)}</span>{/snippet}
									{#snippet end()}{#if me.canTeamReview}<Btn plain icon="close" label="Cancel request" onclick={() => send(['review-requests', 'cancel'], { requestId: r.id })} />{/if}{/snippet}
								</Row>
							{/each}
							{#if !pr.teamReviews?.length && !pr.pendingReviewRequests?.length}<Row sub="No team reviews yet." />{/if}
							{#if isOpen && me.canTeamReview && me.id}
								<div class="hrow team">
									<Btn onclick={() => show('team', 'approve')}>Add a review…</Btn>
									{#if pr.reviewers?.length}<Btn onclick={() => show('request')}>Ask someone…</Btn>{/if}
								</div>
							{/if}
						</Section>
						<BoundSessions sessions={pr.sessions} />
					</div>
				</div>
			</div>
		</div>

		<FormSheet title="Merge {name}" ok={conflict || prCounts(pr).failed ? 'Fix and merge' : 'Merge'} done="Added to the merge queue." note="Merges into the same branch go one at a time. Grokwork waits for checks, starts a fix session if they fail or conflict, then merges. It runs in the background." bind:open={is('merge'), shut} submit={() => send(['merge'], { method: choice })}>
			{#each todo.filter((t) => t.tone === 'bad') as t, i (i)}<p class="del">{t.title}{t.status ? `: ${t.status.toLowerCase()}` : ''}.</p>{/each}
			<Segmented label="Method" options={METHODS} value={choice} onpick={(v) => (choice = v)} />
		</FormSheet>
		<FormSheet
			title="Team review"
			ok="Save review"
			note={moved ? 'New commits were pushed since you opened this. Your verdict is for the commit you saw.' : 'Grokwork-local verdict. This is not a GitHub approval.'}
			disabled={choice !== 'approve' && !text.trim()}
			bind:open={is('team'), shut}
			submit={() => send(['reviews'], { verdict: choice, body: text.trim(), headSha: seen, ...(me.canGitHub(pr.project) ? { mirror } : {}) })}
		>
			<Field label="Verdict" bind:value={choice} options={[{ value: 'approve', label: 'Approve' }, { value: 'changes_requested', label: 'Request changes' }, { value: 'commented', label: 'Comment only' }]} />
			<Field label="Message" rows={5} bind:value={text} />
			{#if me.canGitHub(pr.project)}<Toggle label="Also post it as a comment on GitHub" bind:checked={mirror} />{/if}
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
			<Field label="Reviewer" bind:value={who} options={(pr.reviewers ?? []).map((r) => ({ value: r.id, label: person(r.name, r.id) }))} />
			<Field label="Note" rows={3} placeholder="Optional" bind:value={text} />
		</FormSheet>
		<FormSheet title="Comment on GitHub" ok="Comment" disabled={!text.trim()} bind:open={is('comment'), shut} submit={() => send(['comments'], { body: text.trim() })}>
			<Field label="Comment" rows={6} bind:value={text} />
		</FormSheet>
		<FormSheet title="Update branch" ok="Update" note="Brings the branch up to date with its base. A rebase rewrites the branch. The pull request is not merged." bind:open={is('update'), shut} submit={() => send(['update-branch'], { method: choice, expectedHead: seen })}>
			<Field label="Method" bind:value={choice} options={[{ value: 'merge', label: 'Merge the base into the branch' }, { value: 'rebase', label: 'Rebase onto the base' }]} />
		</FormSheet>
	{/snippet}
</State>
{/snippet}

{#snippet files(pr: PRDetail)}
	Files <span class="add nums">+{lines(pr.additions)}</span> <span class="del nums">−{lines(pr.deletions)}</span>
{/snippet}

{#if pane}{@render body()}
{:else}
	<Page title={one.data?.title || name} subtitle={name} inline late {back}>
		{#snippet actions()}<Menu items={menu} label="Pull request actions" />{/snippet}
		{#snippet main()}
			{#if one.data}
				{#if canMerge}<Btn primary onclick={() => show('merge', one.data?.mergeMethod || 'merge')}>Merge…</Btn>{/if}
				{#if me.canStart(one.data.project)}
					{#if device.phone}<Btn icon="ask" label="Ask" href={to(at('ask'), { project })} />{:else}<Btn href={to(at('ask'), { project })}>Ask</Btn>{/if}
				{/if}
				<Btn href={to(at('diff'))}>{@render files(one.data)}</Btn>
			{/if}
		{/snippet}
		{@render body()}
	</Page>
{/if}
{#if one.data}<CopyLink bind:this={copier} to={at()} bare />{/if}
{#if one.data?.project && me.canWrite}<MessageForm bind:open={writing} project={one.data.project} subject={one.data.title} about={{ pr: `${owner}/${repo}#${n}` }} />{/if}

<style>
	.team {
		padding-top: 10px;
	}
</style>
