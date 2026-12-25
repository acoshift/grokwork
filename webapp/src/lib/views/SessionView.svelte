<script lang="ts">
	import { path, post } from '#lib/api.ts';
	import { device } from '#lib/device.svelte.ts';
	import { ago, exact, person, plural, title } from '#lib/format.ts';
	import { me } from '#lib/me.svelte.ts';
	import { sessionPath, to } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { LiveRun, OpenQuestion, SessionDetail } from '#lib/types.ts';
	import { Act, Btn, Composer, Empty, Field, Icon, Markdown, Menu, Page, Sheet, State, Status, type MenuItem } from '#lib/ui/index.ts';
	import { act } from '#lib/ui/dialogs.svelte.ts';
	import type { Attachment } from '#lib/ui/files.ts';
	import LiveTurn from './LiveTurn.svelte';
	import SessionDetails from './SessionDetails.svelte';
	import SessionFiles from './SessionFiles.svelte';
	import { stick } from './stick.svelte';

	let { id, project = '' }: { id: string; project?: string } = $props();
	const at = (...rest: string[]) => path('sessions', id, ...rest);

	const session = new Resource<SessionDetail>(() => at(), { live: ['history', 'ship', 'cases'] });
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
	const controls = $derived(!!s && me.controls(s.project, s.ownerId, s.coOwnerIds));
	const closedCase = $derived(!!s && (s.closed || (s.phase || s.casePhase) === 'closed'));
	const ended = $derived(s?.label === 'done' || s?.label === 'abandoned');
	const canFix = $derived(!!s && me.canStartFix(s.project) && !closedCase && (s.mode === 'investigate' || s.phase === 'investigate'));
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
	let replies = $state<Record<string, string>>({});

	let editing = $state(false);
	let goal = $state('');

	const cancelRun = {
		title: 'Cancel the active run on this session?',
		message: 'Messages in the queue stay there.',
		ok: 'Cancel run',
		danger: true
	};
	const menu = $derived.by((): MenuItem[] => {
		if (!s) return [];
		const items: MenuItem[] = [];
		if (canFix) items.push({ label: 'Fix & ship', icon: 'ship', confirm: { title: 'Let this session fix and ship?', message: 'It has only investigated so far. It will now change code and open a pull request.', ok: 'Fix & ship' }, onclick: () => send('', [], 'fix') });
		if (me.isMember) items.push(s.watching ? { label: 'Stop watching', icon: 'bell', onclick: run('unwatch'), done: 'You won’t be told when runs finish.' } : { label: 'Watch', icon: 'bell', onclick: run('watch'), done: 'You’ll be told when a run finishes.' });
		if (s.discordUrl) items.push({ label: 'Open in Discord', icon: 'external', href: s.discordUrl });
		if (me.canControl)
			items.push({
				label: 'Edit goal…',
				icon: 'pencil',
				gap: true,
				onclick: () => {
					goal = s.goal ?? '';
					editing = true;
				}
			});
		if (me.canControl && !ended && s.ownerId !== me.id) items.push({ label: 'Claim', icon: 'account', onclick: run('claim'), done: 'You own this session now.' });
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
	{#if s}<SessionDetails {s} {controls} {changed} />{/if}
{/snippet}

<Page
	title={heading}
	subtitle={s ? [s.project, person(s.ownerName, s.ownerId)].filter(Boolean).join(' · ') : undefined}
	inline
	late
	nested={!device.phone}
	back={device.phone ? (project ? `/projects/${project}/sessions` : '/sessions') : undefined}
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
		{#if s && me.canControl && !closedCase}
			{#key id}<Composer label={running ? 'Queue a follow-up…' : 'Follow up…'} draft={id} attach send={(text, files) => send(text, files)} />{/key}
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
						<span>{plural(s.turns?.length, 'turn')}</span>
						{#if s.worktreeCleaned}<span>Worktree removed</span>{/if}
					</div>
				</header>
				{#each s.turns ?? [] as t, i (t.n ?? i)}
					<article>
						<div class="who"><strong>{person(t.user)}</strong><span class="small sec" title={exact(t.at)}>{ago(t.at)}</span></div>
						{#if t.prompt}<div class="ask"><Markdown text={t.prompt} project={s.project} /></div>{/if}
						<SessionFiles {id} files={t.files} from={t.n ?? i + 1} />
						{#if t.response}<Markdown text={t.response} project={s.project} />{/if}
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
				{#each questions as q (q.id)}
					<section class="question">
						<div class="who"><Icon name="ask" size={17} /><strong>The agent needs a decision</strong></div>
						<Markdown text={q.text} project={s.project} />
						{#if me.canControl && !closedCase}
							{#if q.options?.length}
								<div class="hrow">{#each q.options as o, i (i)}<Btn onclick={answer(q, { optionIndex: i })}>{o}</Btn>{/each}</div>
							{/if}
							<Field label={q.options?.length ? 'Or answer in your own words' : 'Your answer'} bind:value={() => replies[q.id] ?? '', (v) => (replies[q.id] = v)} />
							<div><Btn primary disabled={!replies[q.id]?.trim()} onclick={answer(q, { answer: replies[q.id]?.trim() })}>Answer</Btn></div>
						{/if}
					</section>
				{/each}
				{#if closedCase}<p class="small sec">This case is closed. Reopen it to continue.</p>{/if}
			</div>
		{/snippet}
	</State>
</Page>

<Sheet title="Details" bind:open={sheet}>{@render info()}</Sheet>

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
	.ask {
		padding: 10px 15px;
		border-radius: 20px;
		background: light-dark(#e6e6ec, #26262a);
		max-height: 340px;
		overflow-y: auto;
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
