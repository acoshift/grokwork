<script lang="ts">
	import { page } from '$app/state';
	import { path, post } from '#lib/api.ts';
	import { ago, exact } from '#lib/format.ts';
	import { me } from '#lib/me.svelte.ts';
	import { open } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { Conversation, PersonMessage } from '#lib/types.ts';
	import { Btn, Composer, Field, FormSheet, Markdown, Menu, Page, Row, Section, State, Status } from '#lib/ui/index.ts';
	import { shell } from '#lib/ui/shell.svelte.ts';
	import { byline, eventText, others, sendKey } from '#lib/views/messages.ts';

	const id = $derived(page.params.id ?? '');
	const one = new Resource<Conversation>(() => path('messages', id), { live: ['messages', 'cases', 'history'] });
	const c = $derived(one.data);
	const key = sendKey();

	const update = async (body: Record<string, unknown>) => {
		await post(path('messages', id, 'update'), body);
		await shell.messages?.reload();
	};
	// Once for each new message, so that Mark unread stays.
	let seen = '';
	$effect(() => {
		const at = c && `${c.id} ${c.count}`;
		if (!at || seen === at) return;
		seen = at;
		if (c.unread) void update({ read: true }).catch(() => (seen = ''));
	});

	const reply = async (text: string) => {
		await post(path('messages', id, 'reply'), { text, idempotencyKey: key(id + text) });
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
	function give(m: PersonMessage) {
		prompt = `${m.name} wrote:\n\n${(m.text ?? '').replace(/^/gm, '> ')}\n\n`;
		giving = true;
	}
	// A long conversation opens at its newest message.
	let shown = '';
	function newest(el: HTMLElement) {
		if (shown === id) return;
		shown = id;
		el.scrollIntoView({ block: 'center' });
	}
	const KIND = { session: 'Session', case: 'Case', pr: 'Pull request', issue: 'Issue' };
	const STATE = { open: 'waits for an answer', accepted: 'accepted', declined: 'declined', withdrawn: 'taken back', ended: 'no longer open' };
	const TONE = { open: 'warning', accepted: 'good', declined: 'neutral', withdrawn: 'neutral', ended: 'neutral' } as const;
</script>

<Page title={c?.subject ?? 'Message'} subtitle={c ? [others(c, me.id), c.project].join(' · ') : undefined} inline late back={shell.cameTo(path('messages', id)) || '/inbox?tab=messages'}>
	{#snippet actions()}
		{#if c}
			<Menu
				label="Conversation actions"
				items={[
					{ label: 'Mark as unread', icon: 'bell', onclick: async () => (await update({ read: false }), await open('/inbox', { tab: 'messages' })) },
					c.archived ? { label: 'Move to inbox', icon: 'inbox', onclick: () => update({ archived: false }).then(() => one.reload()), done: 'Moved to the inbox.' } : { label: 'Archive', icon: 'folder', onclick: async () => (await update({ archived: true }), await open('/inbox', { tab: 'messages' })), done: 'Archived. A new message brings it back.' }
				]}
			/>
		{/if}
	{/snippet}
	{#snippet bottom()}
		{#if c?.canWrite}{#key id}<Composer label="Reply to {others(c, me.id)}…" draft="message:{id}" project={c.project} skills={false} send={reply} />{/key}{/if}
	{/snippet}
	<State of={one}>
		{#snippet children(c)}
			<div class="talk">
				<header>
					<h2 class="record-title">{c.subject}</h2>
					<span class="sec small">{c.people.map((p) => (p.id === me.id ? 'You' : p.name)).join(', ')}</span>
				</header>
				{#if c.link}
					<Section>
						{#if c.link.url}<Row title={[KIND[c.link.kind], c.link.ref].filter(Boolean).join(' ')} sub={c.link.title && !c.subject.includes(c.link.title) ? c.link.title : undefined} href={c.link.url} />
						{:else}<Row sub="This was about a session that is gone." />{/if}
					</Section>
				{/if}
				{#each c.messages as m, n (m.id)}
					{#if m.event}
						<div class="event small"><span>{eventText({ name: m.mine ? 'You' : m.name, event: m.event })} <span title={exact(m.at)}>{ago(m.at)}</span></span>{#if m.text}<Markdown text={m.text} project={c.project} />{/if}</div>
					{:else}
						<article class={{ mine: m.mine }} {@attach n && n === c.messages.length - 1 ? newest : undefined}>
							<div class="head small">
								<strong>{m.mine ? 'You' : m.name}</strong>
								{#if m.via}<span>{byline(m)}</span>{/if}
								<span title={exact(m.at)}>{ago(m.at)}</span>
							</div>
							<Markdown text={m.text ?? ''} project={c.project} />
							{#if m.offer}
								{const o = $derived(m.offer)}
								<div class="offer">
									<span class="grow">{m.mine ? 'You offer' : `${m.name} offers`} {o.to === me.id ? 'you' : o.toName} {o.asEngineer ? 'the engineering of this case' : c.link?.kind === 'case' ? 'this case' : 'this session'}.</span>
									<Status text={STATE[o.state]} as={TONE[o.state]} />
									{#if o.canAnswer}
										<Btn primary onclick={() => answer(m, 'accept')} done="It is yours now.">Accept</Btn>
										<Btn onclick={() => ((reason = ''), (declining = m))}>Decline…</Btn>
									{/if}
									{#if o.canWithdraw}<Btn confirm={{ title: 'Take the offer back?', message: `${o.toName} can’t accept it any more.`, ok: 'Take back' }} onclick={() => answer(m, 'withdraw')}>Take back…</Btn>{/if}
								</div>
							{/if}
							{#if !m.mine && !m.offer && c.link?.sessionId && me.canControl}<div><Btn onclick={() => give(m)}>Give this to the session…</Btn></div>{/if}
						</article>
					{/if}
				{/each}
				{#if !c.canWrite}<p class="sec small">Your role can read messages, but not write them.</p>{/if}
			</div>
		{/snippet}
	</State>
</Page>

<FormSheet title="Decline this?" ok="Decline" bind:open={() => !!declining, (v) => { if (!v) declining = undefined; }} submit={() => answer(declining!, 'decline', reason.trim())}>
	<Field label="Reason (optional)" rows={3} bind:value={reason} autofocus />
</FormSheet>

<FormSheet
	title="Give this to the session"
	note="The agent goes on with this, as a message from you. Everyone on the project can read it there."
	ok="Send to the session"
	disabled={!prompt.trim()}
	bind:open={giving}
	submit={async () => {
		await post(path('sessions', c!.link!.sessionId!, 'continue'), { prompt: prompt.trim() });
		await open(path('projects', c!.project, 'sessions', c!.link!.sessionId!));
	}}
>
	<Field label="Message to the agent" project={c?.project} rows={9} bind:value={prompt} />
</FormSheet>

<style>
	.talk {
		display: flex;
		flex-direction: column;
		gap: 16px;
		width: 100%;
		max-width: 720px;
		margin: 0 auto;
	}
	header {
		display: flex;
		flex-direction: column;
		gap: 4px;
		padding: 0 4px;
	}
	article {
		display: flex;
		flex-direction: column;
		gap: 10px;
		padding: 14px 16px;
		border-radius: 18px;
		background: var(--cell);
		overflow-wrap: anywhere;
	}
	article.mine {
		background: var(--fill);
	}
	.head {
		display: flex;
		flex-wrap: wrap;
		gap: 2px 10px;
		color: var(--sec);
	}
	.head strong {
		color: var(--ink);
	}
	.offer {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 8px 10px;
		padding-top: 10px;
		border-top: 0.5px solid var(--line);
	}
	.offer .grow {
		min-width: 200px;
	}
	.event {
		display: flex;
		flex-direction: column;
		align-items: center;
		gap: 4px;
		color: var(--sec);
		text-align: center;
	}
	:global([data-ui='mac']) .talk {
		max-width: 632px;
	}
	:global([data-ui='mac']) article {
		border: 0.5px solid var(--line);
		padding: 10px 12px;
		border-radius: 8px;
	}
</style>
