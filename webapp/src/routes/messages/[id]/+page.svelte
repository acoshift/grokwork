<script lang="ts">
	import { page } from '$app/state';
	import { getBlob, path, post } from '#lib/api.ts';
	import { ago, exact, plural, shortRef } from '#lib/format.ts';
	import { me } from '#lib/me.svelte.ts';
	import { open, param } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { Conversation, PersonMessage } from '#lib/types.ts';
	import { Avatar, Btn, Composer, Field, FormSheet, Markdown, Menu, Page, Row, Section, State, Status } from '#lib/ui/index.ts';
	import { base64, type Attachment } from '#lib/ui/files.ts';
	import { shell } from '#lib/ui/shell.svelte.ts';
	import FileList from '#lib/views/FileList.svelte';
	import { byline, eventText, others, REMIND, remind, sender } from '#lib/views/messages.ts';
	import RemindPick from '#lib/views/RemindPick.svelte';

	const id = $derived(page.params.id ?? '');
	const one = new Resource<Conversation>(() => path('messages', id), { live: ['messages', 'cases', 'history'] });
	const c = $derived(one.data);
	const send = sender();

	const update = async (body: Record<string, unknown>) => {
		await post(path('messages', id, 'update'), body);
		await shell.messages?.reload();
	};
	// Once for each new message or reminder, so that Mark unread stays.
	let seen = '';
	$effect(() => {
		const at = c && `${c.id} ${c.count} ${c.reminder?.sent}`;
		if (!at || seen === at) return;
		seen = at;
		if (c.unread) void update({ read: true }).catch(() => (seen = ''));
	});

	let days = $state('');
	let composer = $state<Composer>();
	const reply = async (text: string, attachments: Attachment[]) => {
		await send(path('messages', id, 'reply'), { text, ...remind(days), ...(attachments.length ? { attachments } : {}) });
		days = '';
		await one.reload();
	};

	let reminding = $state(false);
	let later = $state('');
	function askReminder() {
		later = '1';
		reminding = true;
	}
	const setReminder = async (days: string) => {
		await update({ remindAfterDays: +days });
		await one.reload();
	};

	let declining = $state<PersonMessage>();
	let reason = $state('');
	const answer = async (m: PersonMessage, what: string, text = '') => {
		one.data = await post<Conversation>(path('messages', id, 'answer'), { messageId: m.id, answer: what, text });
		await shell.messages?.reload();
	};

	let giving = $state(false);
	let prompt = $state('');
	let along = $state.raw<NonNullable<PersonMessage['files']>>([]);
	const fileAt = (file: string) => path('messages', id, 'files', file);
	function give(m: PersonMessage) {
		prompt = m.text ? `${m.name} wrote:\n\n${m.text.replace(/^/gm, '> ')}\n\n` : `${m.name} sent ${plural(m.files?.length, 'file')}.\n\n`;
		along = m.files ?? [];
		giving = true;
	}
	// It opens at the message that a search found, or else at the end.
	const wanted = $derived(c?.messages.find((m) => m.id === param('at'))?.id ?? (c?.reminder ? 'reminder' : c && c.count > 1 ? c.messages.at(-1)?.id : undefined));
	let shown = '';
	function newest(el: HTMLElement) {
		if (shown === id) return;
		shown = id;
		el.scrollIntoView({ block: 'center' });
	}
	const KIND = { session: 'Session', case: 'Case', pr: 'Pull request', issue: 'Issue' };
	const STATE = { open: 'Waits for an answer', accepted: 'Accepted', declined: 'Declined', withdrawn: 'Taken back', ended: 'No longer open' };
	const TONE = { open: 'warning', accepted: 'good', declined: 'neutral', withdrawn: 'neutral', ended: 'neutral' } as const;
</script>

<Page title={c?.subject ?? 'Message'} subtitle={c?.project} inline late back={shell.cameTo(path('messages', id)) || '/inbox?tab=messages'}>
	{#snippet actions()}
		{#if c}
			<Menu
				label="Conversation actions"
				items={[
					{ label: 'Mark as unread', icon: 'bell', onclick: async () => (await update({ read: false }), await open('/inbox', { tab: 'messages' })) },
					...(c.canRemind ? [{ label: 'Remind me if nobody answers…', icon: 'clock' as const, onclick: askReminder }] : []),
					c.archived ? { label: 'Move to inbox', icon: 'inbox', onclick: () => update({ archived: false }).then(() => one.reload()), done: 'Moved to the inbox.' } : { label: 'Archive', icon: 'folder', onclick: async () => (await update({ archived: true }), await open('/inbox', { tab: 'messages' })), done: 'Archived. A new message brings it back.' }
				]}
			/>
		{/if}
	{/snippet}
	{#snippet bottom()}
		{#if c?.canWrite}{#key id}<Composer bind:this={composer} label="Reply to {others(c, me.id)}…" draft="message:{id}" project={c.project} people attach send={reply}>{#snippet below()}<RemindPick bind:value={days} />{/snippet}</Composer>{/key}{/if}
	{/snippet}
	<State of={one}>
		{#snippet children(c)}
			<div class="talk">
				<header>
					<h2 class="record-title">{c.subject}</h2>
					<p class="sec">{[...c.people.filter((p) => p.id !== me.id).map((p) => p.name), 'you'].join(c.people.length > 2 ? ', ' : ' and ')}, in {c.project}</p>
				</header>
				{#if c.link}
					{const ref = $derived(shortRef(c.link.ref ?? ''))}
					<Section>
						{#if c.link.url}<Row title={c.link.title || ref || KIND[c.link.kind]} sub={[KIND[c.link.kind], c.link.title && ref].filter(Boolean).join(' ')} href={c.link.url} />
						{:else}<Row sub="This was about a session that is gone." />{/if}
					</Section>
				{/if}
				{#each c.messages as m (m.id)}
					{#if m.event}
						<div class="event small" {@attach m.id === wanted ? newest : undefined}><span>{eventText({ name: m.mine ? 'You' : m.name, event: m.event })}, <span title={exact(m.at)}>{ago(m.at, true)}</span></span>{#if m.text}<Markdown text={m.text} project={c.project} />{/if}</div>
					{:else}
						<article class={{ mine: m.mine }} {@attach m.id === wanted ? newest : undefined}>
							{#if !m.mine}<div class="from"><Avatar id={m.from} name={m.name} size={32} /><p><strong>{m.name}</strong> <span title={exact(m.at)}>{ago(m.at, true)}</span>{#if m.via}, {byline(m)}{/if}</p></div>{/if}
							{#if m.text}<div class={{ bubble: m.mine }}><Markdown text={m.text} project={c.project} /></div>{/if}
							{#if m.files}<div class="files"><FileList id={c.id} files={m.files.map((f) => ({ ...f, at: fileAt(f.id) }))} /></div>{/if}
							{#if m.mine}<p class="by small">You{#if m.via}, {byline(m)}{/if}, <span title={exact(m.at)}>{ago(m.at, true)}</span></p>{/if}
							{#if m.offer}
								{const o = $derived(m.offer)}
								<div class="offer">
									<p class="what">{m.mine ? 'You offer' : `${m.name} offers`} {o.to === me.id ? 'you' : o.toName} {o.asEngineer ? 'the engineering of this case' : c.link?.kind === 'case' ? 'this case' : 'this session'}</p>
									{#if c.link?.title}<p>{c.link.title}</p>{/if}
									<Status text={STATE[o.state]} as={TONE[o.state]} />
									{#if o.canAnswer}
										<div class="answer">
											<Btn primary onclick={() => answer(m, 'accept')} done="It is yours now.">Take over</Btn>
											<Btn onclick={() => ((reason = ''), (declining = m))}>Decline…</Btn>
										</div>
									{/if}
									{#if o.canWithdraw}<div class="answer"><Btn confirm={{ title: 'Take the offer back?', message: `${o.toName} can’t accept it any more.`, ok: 'Take back' }} onclick={() => answer(m, 'withdraw')}>Take back…</Btn></div>{/if}
								</div>
							{/if}
							{#if !m.mine && !m.offer && c.link?.sessionId && me.canControl}<div><Btn onclick={() => give(m)}>Give this to the session…</Btn></div>{/if}
						</article>
					{/if}
				{/each}
				{#if c.reminder?.sent}
					<div class="event" {@attach wanted === 'reminder' ? newest : undefined}>
						<Status text="Nobody has answered" as="warning" />
						<span class="small">Only you see this.</span>
						<div class="answer">
							{#if c.canWrite}<Btn onclick={() => composer?.focus()}>Write again</Btn>{/if}
							{#if c.canRemind}<Btn onclick={askReminder}>Remind me again…</Btn>{/if}
						</div>
					</div>
				{:else if c.reminder}
					<div class="event small" {@attach wanted === 'reminder' ? newest : undefined}>
						<span>If nobody answers, you get a reminder <span title={exact(c.reminder.at)}>{ago(c.reminder.at)}</span>.</span>
						<div class="answer">
							{#if c.canRemind}<Btn onclick={askReminder}>Change…</Btn>{/if}
							<Btn onclick={() => setReminder('0')}>Turn off</Btn>
						</div>
					</div>
				{/if}
				{#if !c.canWrite}<p class="sec small">Your role can read messages, but not write them.</p>{/if}
			</div>
		{/snippet}
	</State>
</Page>

<FormSheet title="Decline this?" ok="Decline" bind:open={() => !!declining, (v) => { if (!v) declining = undefined; }} submit={() => answer(declining!, 'decline', reason.trim())}>
	<Field label="Reason (optional)" rows={3} bind:value={reason} autofocus />
</FormSheet>

<FormSheet title="Remind me if nobody answers" ok="Set reminder" bind:open={reminding} submit={() => setReminder(later)}>
	<Field label="When" options={REMIND.slice(1)} bind:value={later} help="Only you get it. It ends when somebody answers." />
</FormSheet>

<FormSheet
	title="Give this to the session"
	note="The agent goes on with this, as a message from you. Everyone on the project can read it there."
	ok="Send to the session"
	disabled={!prompt.trim()}
	bind:open={giving}
	submit={async () => {
		const attachments = await Promise.all(along.map(async (f) => ({ name: f.name, content: await base64(await getBlob(fileAt(f.id))) })));
		await post(path('sessions', c!.link!.sessionId!, 'continue'), { prompt: prompt.trim(), ...(attachments.length ? { attachments } : {}) });
		await open(path('projects', c!.project, 'sessions', c!.link!.sessionId!));
	}}
>
	<Field label="Message to the agent" project={c?.project} rows={9} bind:value={prompt} />
	{#if along.length}<p class="sec small names">{plural(along.length, 'file')} {along.length === 1 ? 'goes' : 'go'} with it: {along.map((f) => f.name).join(', ')}</p>{/if}
</FormSheet>

<style>
	header {
		display: flex;
		flex-direction: column;
		gap: 4px;
	}
	article {
		display: flex;
		flex-direction: column;
		gap: 6px;
		min-width: 0;
		overflow-wrap: anywhere;
	}
	.from {
		display: flex;
		align-items: center;
		gap: 10px;
		font-size: var(--sub);
		line-height: 20px;
		color: var(--sec);
	}
	.from p {
		min-width: 0;
	}
	.from strong {
		margin-right: 4px;
		font-weight: 600;
		color: var(--ink);
	}
	.by {
		align-self: flex-end;
		color: var(--sec);
	}
	/* Like the work cards of a chat, this asks for an answer in the middle of the text. */
	.offer {
		display: flex;
		flex-direction: column;
		gap: 2px;
		margin-top: 6px;
		padding: 16px;
		border: 1px solid var(--line);
		border-radius: 22px;
	}
	.mine .files {
		align-self: flex-end;
		max-width: 100%;
	}
	.mine .files :global(ul) {
		justify-content: flex-end;
	}
	.names {
		overflow-wrap: anywhere;
	}
	.what {
		font-weight: 600;
	}
	.answer {
		display: flex;
		gap: 8px;
		margin-top: 12px;
	}
	:global([data-ui='phone']) .answer > :global(.btn) {
		flex: 1;
	}
	.event {
		display: flex;
		flex-direction: column;
		align-items: center;
		gap: 4px;
		color: var(--sec);
		text-align: center;
	}
</style>
