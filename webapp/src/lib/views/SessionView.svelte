<script lang="ts">
	import { path, post } from '#lib/api.ts';
	import { device } from '#lib/device.svelte.ts';
	import { ago, exact, person, plural, sha7, title } from '#lib/format.ts';
	import { me } from '#lib/me.svelte.ts';
	import { sessionPath, to } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { LiveRun, OpenQuestion, SessionDetail, Turn } from '#lib/types.ts';
	import { Act, Btn, Composer, Empty, Field, FormSheet, Icon, Markdown, Menu, Page, Sheet, State, Status, type MenuItem } from '#lib/ui/index.ts';
	import { act } from '#lib/ui/dialogs.svelte.ts';
	import { shell } from '#lib/ui/shell.svelte.ts';
	import type { Attachment } from '#lib/ui/files.ts';
	import LiveTurn from './LiveTurn.svelte';
	import MessageForm from './MessageForm.svelte';
	import Queued from './Queued.svelte';
	import SessionDetails from './SessionDetails.svelte';
	import SessionFiles from './SessionFiles.svelte';
	import { stick } from './stick.svelte';

	let { id, project = '' }: { id: string; project?: string } = $props();
	const at = (...rest: string[]) => path('sessions', id, ...rest);

	const session = new Resource<SessionDetail>(() => at(), { live: ['history', 'ship', 'cases'], poll: (d) => (d?.verifying ? 4000 : 0) });
	// Cheap enough to poll. Fast while the agent writes, and on any change of what
	// is running, which is how the page learns a run began.
	const live = new Resource<LiveRun>(() => at('live'), { live: ['dashboard'], poll: (d) => (d?.running ? 2000 : 0) });
	const running = $derived(live.data?.running ?? session.data?.running ?? false);

	// A run that starts, ends, or changes the queue changes the record around it.
	let last = '';
	$effect(() => {
		const now = live.data ? `${live.data.running} ${live.data.queueLen}` : '';
		if (last && now && now !== last) void session.refresh();
		last = now;
	});

	const s = $derived(session.data);
	const near = $derived([...(s?.prs ?? []), ...(s?.issues ?? [])].map((r) => r.url));
	const next = $derived(s?.turns?.at(-1)?.next);
	// The record holds the newest turns. The rest are read when asked for.
	let earlier = $state(false);
	const history = new Resource<{ turns?: Turn[] }>(() => (earlier ? path('history', id) : null), { live: ['history'] });
	const first = $derived(s?.turns?.[0]?.n ?? 1);
	const turns = $derived([...(history.data?.turns ?? []).filter((t) => (t.n ?? 0) < first), ...(s?.turns ?? [])]);
	// What the viewer sent, the newest last.
	const sent = $derived([...turns.filter((t) => (t.userId ?? '') === (me.id ?? '')), ...(s?.queue ?? []).filter((q) => (q.authorId ?? '') === (me.id ?? ''))].map((t) => t.prompt ?? '').filter(Boolean));
	const lastSent = $derived(turns.findLast((t) => t.prompt && (t.userId ?? '') === (me.id ?? '')));
	let composer = $state<Composer>();
	const canWrite = $derived(me.canControl && s?.stored !== false);
	const controls = $derived(!!s && s.stored !== false && me.controls(s.ownerId, s.coOwnerIds));
	const closedCase = $derived(!!s && (s.closed || (s.phase || s.casePhase) === 'closed'));
	const ended = $derived(s?.label === 'done' || s?.label === 'abandoned');
	const canFix = $derived(!!s && canWrite && me.canStartFix(s.project) && !closedCase && (s.mode === 'investigate' || s.phase === 'investigate'));
	// Files that both changed and that merge cleanly need nobody's attention.
	const warn = $derived((s?.overlaps ?? []).filter((o) => o.state !== 'clean'));
	const conflicts = $derived(warn.filter((o) => o.state === 'conflict').length);
	const questions = $derived((s?.openQuestions ?? []).filter((q) => (q.status || 'open') === 'open'));
	const heading = $derived(s ? title(s.goal, title(s.turns?.[0]?.prompt, id)) : 'Session');

	async function changed() {
		await Promise.all([session.reload(), live.reload()]);
	}
	const send = async (prompt: string, attachments: Attachment[], intent?: string) => {
		await post(at('continue'), { prompt, ...(attachments.length ? { attachments } : {}), ...(intent ? { intent } : {}) });
		await changed();
		pinned.now();
	};
	const run = (name: string, body?: Record<string, unknown>) => async () => {
		await post(at(name), body);
		await changed();
	};
	const answer = (q: OpenQuestion, body: Record<string, unknown>) => async () => {
		await post(at('questions', q.id, 'answer'), body);
		await changed();
	};
	const ship = (anyway: boolean) => async () => {
		await post(at('ship'), { anyway });
		await changed();
	};
	let replies = $state<Record<string, string>>({});

	let fixing = $state(false);
	let fix = $state('');
	let editing = $state(false);
	let goal = $state('');

	const cancelRun = {
		title: 'Cancel the active run on this session?',
		message: 'Messages in the queue stay there.',
		ok: 'Cancel run',
		danger: true
	};
	let writing = $state<'send' | 'handover'>();
	const mail = $derived(me.canWrite && !!s?.project && s.stored !== false);
	const menu = $derived.by((): MenuItem[] => {
		if (!s) return [];
		const items: MenuItem[] = [];
		if (canFix) items.push({ label: 'Fix & ship…', icon: 'ship', onclick: () => ((fix = ''), (fixing = true)) });
		if (me.isMember && me.id && s.stored !== false) items.push(s.watching ? { label: 'Stop watching', icon: 'bell', onclick: run('unwatch'), done: 'You won’t be told when runs finish.' } : { label: 'Watch', icon: 'bell', onclick: run('watch'), done: 'You’ll be told when a run finishes.' });
		if (mail) items.push({ label: 'Send to someone…', icon: 'inbox', gap: true, onclick: () => (writing = 'send') });
		if (mail && !closedCase && s.label !== 'abandoned' && (controls || s.engineerId === me.id)) items.push({ label: 'Hand over…', icon: 'account', onclick: () => (writing = 'handover') });
		if (s.discordUrl) items.push({ label: 'Open in Discord', icon: 'external', href: s.discordUrl });
		if (canWrite)
			items.push({
				label: 'Edit goal…',
				icon: 'pencil',
				gap: true,
				onclick: () => {
					goal = s.goal ?? '';
					editing = true;
				}
			});
		if (canWrite && me.id && !ended && s.ownerId !== me.id)
			items.push({
				label: s.ownerId ? 'Claim…' : 'Claim',
				icon: 'account',
				confirm: s.ownerId ? { title: 'Take over this session?', message: `${person(s.ownerName, s.ownerId)} becomes a co-owner.`, ok: 'Take over' } : undefined,
				onclick: run('claim'),
				done: 'You own this session now.'
			});
		if (controls && running) items.push({ label: 'Cancel run…', icon: 'stop', danger: true, gap: true, confirm: cancelRun, onclick: run('cancel') });
		if (controls && !ended)
			items.push({
				label: 'Abandon…',
				icon: 'trash',
				danger: true,
				gap: !running,
				disabled: running,
				confirm: { title: 'Abandon this session?', message: 'The agent forgets the conversation and its worktree is removed. Work that was not pushed is lost.', ok: 'Abandon', danger: true },
				onclick: run('reset')
			});
		return items;
	});

	let details = $state(innerWidth >= 1240 && localStorage.getItem('details') !== '0');
	let sheet = $state(false);
	function toggleDetails() {
		if (device.phone) sheet = true;
		else {
			details = !details;
			localStorage.setItem('details', details ? '1' : '0');
		}
	}

	let scroller = $state<HTMLElement>();
	const pinned = stick(() => scroller, () => id);
</script>

{#snippet info()}
	{#if s}<SessionDetails {s} {controls} {running} {changed} />{/if}
{/snippet}

<Page
	title={heading}
	subtitle={s ? [s.project, person(s.ownerName, s.ownerId)].filter(Boolean).join(' · ') : undefined}
	inline
	late
	nested={!device.phone}
	back={device.phone ? shell.cameTo(sessionPath(id, project)) || (project ? path('projects', project, 'sessions') : '/sessions') : undefined}
	bind:scroller
	inspector={info}
	inspectorOpen={details && !!s}
>
	{#snippet actions()}
		{#if s}
			{#if s.hasWorktree !== false}<Act icon="diff" label="Changes" quiet={!device.mac} href={to(sessionPath(id) + '/diff')} />{/if}
			<Act icon="panel" label={details && !device.phone ? 'Hide details' : 'Show details'} quiet onclick={toggleDetails} />
			<Menu items={menu} label="Session actions" />
		{/if}
	{/snippet}
	{#snippet bottom()}
		{#if s && canWrite && !closedCase}
			{#key id}<Composer bind:this={composer} label={running ? 'Queue a follow-up…' : 'Follow up…'} draft={id} attach project={s.project} session={id} next={running ? undefined : next} {sent} send={(text, files) => send(text, files)} />{/key}
		{/if}
	{/snippet}

	<State of={session}>
		{#snippet children(s)}
			<div class="talk">
				<header>
					<h2 class="record-title">{heading}</h2>
					<div class="facts">
						<Status text={running ? 'running' : s.label} />
						{#if s.caseKey}<a class="mono" href={to(path('cases', s.caseKey))}>{s.caseKey}</a>{/if}
						{#if live.data?.queueLen}<span>{live.data.queueLen} queued</span>{/if}
						<span>{plural(s.turnCount || s.turns?.length, 'turn')}</span>
						{#if s.worktreeCleaned}<span>Worktree removed</span>{/if}
					</div>
				</header>
				{#if s.notice}<p class="note">{s.notice}</p>{/if}
				{#if warn.length}
					<div class="note overlap">
						<Icon name="warn" size={17} />
						<span class="grow">{plural(warn.length, 'other session')} {warn.length === 1 ? 'changes' : 'change'} the same files as this one{conflicts ? `, and ${conflicts === warn.length ? (conflicts === 1 ? 'it conflicts' : 'they conflict') : conflicts === 1 ? '1 of them conflicts' : `${conflicts} of them conflict`}` : ''}.</span>
						{#if !details || device.phone}<Btn onclick={toggleDetails}>Show</Btn>{/if}
					</div>
				{/if}
				{#if s.secretFinds?.length}
					<section class="question">
						<div class="who"><Icon name="warn" size={17} /><strong>A secret is in a commit</strong></div>
						<ul>
							{#each s.secretFinds as f (f.name + f.repo + f.file + f.commit)}
								<li><span class="mono">{f.name}</span> in {#if f.file}<span class="mono">{f.file}</span>{:else}the message{/if} of <span class="mono">{sha7(f.commit)}</span></li>
							{/each}
						</ul>
						<p class="small sec">Give it a new value where it comes from, and then in the project’s settings. To take the line out again is not enough, because the commit keeps it.</p>
					</section>
				{/if}
				{#if s.shipBlocked && !running}
					<section class="question">
						<div class="who"><Icon name="warn" size={17} /><strong>Not shipped</strong></div>
						<p class="lines">{s.shipBlocked}</p>
						<p class="small sec">The work is still in this session. Send a message to have it fixed, and it ships after that.</p>
						{#if me.canStartFix(s.project)}
							<div class="hrow">
								<Btn onclick={ship(false)}>Check again and ship</Btn>
								<Btn danger confirm={{ title: 'Ship without passing checks?', message: 'This goes straight to the main branch.', ok: 'Ship anyway', danger: true }} onclick={ship(true)}>Ship anyway…</Btn>
							</div>
						{/if}
					</section>
				{/if}
				{#if first > 1 && !earlier}<div class="hrow center"><Btn onclick={() => (earlier = true)}>Show {first - 1} earlier turns</Btn></div>{/if}
				{#if history.error}<p class="bad">{history.error}</p>{/if}
				{#each turns as t, i (t.n ?? i)}
					<article>
						<div class="who"><strong>{person(t.user)}</strong><span class="small sec" title={exact(t.at)}>{ago(t.at)}</span></div>
						{#if t.prompt}<div class="ask"><Markdown text={t.prompt} project={s.project} {near} repo={s.repo} /></div>{/if}
						{#if t === lastSent && composer}<div class="again"><Btn plain icon="pencil" onclick={() => composer?.again(t.prompt!)}>Edit and resend</Btn></div>{/if}
						<SessionFiles {id} files={t.files} from={t.n ?? i + 1} />
						{#if t.response}<Markdown text={t.response} project={s.project} {near} repo={s.repo} />
						{:else if s.transcript && t.n === s.turnCount}
							<Markdown text={s.transcript} project={s.project} {near} repo={s.repo} />
							<p class="small sec">From the run’s record. It ended without a final reply.</p>
						{:else if !t.error}<p class="sec">No reply.</p>{/if}
						{#if t.error}<p class="bad"><Icon name="warn" size={16} />{t.error}</p>{/if}
						<SessionFiles {id} files={t.artifacts} from="artifact" />
						{#if t.elapsed}<p class="small sec">{t.status && t.status !== 'done' ? `${t.status}, ` : ''}{t.elapsed}{t.exitCode ? `, exit ${t.exitCode}` : ''}</p>{/if}
					</article>
				{:else}
					{#if !running}<Empty icon="sessions" title="No turns yet" />{/if}
				{/each}
				{#if live.data?.running}
					<LiveTurn run={live.data} files={s.runFiles} {id} project={s.project} onstop={controls ? run('cancel') : undefined} stop={cancelRun} />
				{/if}
				<Queued items={s.queue} project={s.project} session={id} {controls} edit={at('queue', 'edit')} remove={at('dequeue')} {changed} />
				{#each questions as q (q.id)}
					<section class="question">
						<div class="who"><Icon name="ask" size={17} /><strong>The agent needs a decision</strong></div>
						<Markdown text={q.text} project={s.project} {near} repo={s.repo} />
						{#if canWrite && !closedCase}
							{#if q.options?.length}
								<div class="hrow">{#each q.options as o, i (i)}<Btn onclick={answer(q, { optionIndex: i })}>{o}</Btn>{/each}</div>
							{:else}
								<Field label="Your answer" bind:value={() => replies[q.id] ?? '', (v) => (replies[q.id] = v)} />
								<div><Btn primary disabled={!replies[q.id]?.trim()} onclick={answer(q, { answer: replies[q.id]?.trim() })}>Answer</Btn></div>
							{/if}
						{/if}
					</section>
				{/each}
				{#if closedCase}<p class="small sec">This case is closed. Reopen it to continue.</p>{/if}
			</div>
		{/snippet}
	</State>
</Page>

{#if s && mail}
	<MessageForm bind:open={() => !!writing, (v) => { if (!v) writing = undefined; }} project={s.project} subject={heading} about={{ sessionId: id }} handOver={writing === 'handover' ? id : undefined} />
{/if}

<Sheet title="Details" bind:open={sheet}>{@render info()}</Sheet>

<FormSheet
	title="Fix & ship"
	ok="Fix & ship"
	note="This session has only investigated so far. It will now change code and open a pull request."
	disabled={!fix.trim()}
	bind:open={fixing}
	submit={() => send(fix.trim(), [], 'fix')}
>
	<Field label="What to fix" rows={5} bind:value={fix} project={s?.project} session={id} autofocus />
</FormSheet>

<Sheet title="Edit goal" bind:open={editing}>
	<Field label="Goal" rows={3} bind:value={goal} autofocus />
	{#snippet footer()}
		<Btn
			primary
			onclick={async () => {
				if (await act(run('goal', { goal: goal.trim() }))) editing = false;
			}}>Save</Btn
		>
	{/snippet}
</Sheet>

<style>
	.note {
		padding: 10px 14px;
		border-radius: 10px;
		background: var(--fill);
	}
	.overlap {
		display: flex;
		align-items: center;
		gap: 10px;
	}
	.lines {
		white-space: pre-line;
	}
	.center {
		justify-content: center;
	}
	.talk {
		display: flex;
		flex-direction: column;
		gap: 28px;
		width: 100%;
		max-width: 720px;
		margin: 0 auto;
	}
	header {
		display: flex;
		flex-direction: column;
		gap: 9px;
	}
	.facts,
	.who {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 4px 12px;
	}
	.facts {
		font-size: 14px;
		color: var(--sec);
	}
	.who {
		gap: 7px;
	}
	strong {
		font-weight: 600;
	}
	article,
	.question {
		display: flex;
		flex-direction: column;
		gap: 10px;
		min-width: 0;
	}
	.again {
		display: flex;
		justify-content: flex-end;
		margin-top: -6px;
	}
	.ask {
		padding: 10px 15px;
		border-radius: 20px;
		background: light-dark(#e6e6ec, #26262a);
	}
	.bad {
		display: flex;
		gap: 7px;
		color: var(--red);
		overflow-wrap: anywhere;
	}
	.question {
		padding: 16px;
		border-radius: var(--radius);
		background: var(--cell);
		box-shadow: 0 0 0 1px var(--orange);
	}
	:global([data-ui='mac']) .talk {
		max-width: 632px;
		gap: 24px;
	}
	:global([data-ui='mac']) .facts {
		font-size: 13px;
	}
	:global([data-ui='mac']) .ask {
		padding: 9px 12px;
		border-radius: 8px;
		background: var(--fill);
	}
	:global([data-ui='mac']) .question {
		border-radius: 10px;
	}
</style>
