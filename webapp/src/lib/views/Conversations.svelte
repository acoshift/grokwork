<script lang="ts">
	import { path, withQuery } from '#lib/api.ts';
	import { ago, plural } from '#lib/format.ts';
	import { me } from '#lib/me.svelte.ts';
	import { param, setParam } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { ConversationList } from '#lib/types.ts';
	import { Avatar, Btn, Chips, Empty, Row, Search, Section, State, Status } from '#lib/ui/index.ts';
	import { face, found, others } from './messages';

	let { onnew }: { onnew: () => void } = $props();
	const box = $derived(param('box') || 'inbox');
	// A search looks in every box.
	const q = $derived(param('q'));
	const list = new Resource<ConversationList>(() => withQuery('/messages', q ? { query: q } : { box: box === 'inbox' ? '' : box }), { live: ['messages', 'config'] });
	const BOXES = [
		{ value: 'inbox', label: 'Inbox' },
		{ value: 'sent', label: 'Sent' },
		{ value: 'archived', label: 'Archived' }
	];
	const EMPTY: Record<string, [string, string]> = {
		inbox: ['No messages', 'Write to somebody on your projects, or hand work over to them.'],
		sent: ['Nothing sent', 'What you and your agents write is listed here.'],
		archived: ['Nothing archived', 'An archived conversation comes back when somebody answers.']
	};
</script>

<div class="stack">
	<div class="find"><Search label="Search messages" value={q} onsearch={(v) => setParam('q', v)} wide /></div>
	{#if !q}<Chips label="Show" options={BOXES} value={box} onpick={(v) => setParam('box', v === 'inbox' ? '' : v)} />{/if}
	<State of={list}>
		{#snippet children(d)}
			{#if d.conversations.length}
				<Section foot={d.matched > d.conversations.length ? `The newest ${d.conversations.length} of ${d.matched}.${q ? ' Add a word to find fewer.' : ''}` : undefined}>
					{#each d.conversations as c (c.id)}
						<Row title={c.subject} bold={c.unread} trail={ago(c.updatedAt, true)} href={withQuery(path('messages', c.id), { at: c.match?.messageId })}>
							{#snippet lead()}{const p = $derived(face(c, me.id))}<Avatar id={p?.id} name={p?.name} size={44} />{/snippet}
							<span class="last">
								<Status text={c.waitsForYou ? 'Waits for your answer' : c.reminder?.sent ? 'Nobody has answered' : c.unread ? 'New' : undefined} as={c.waitsForYou || c.reminder?.sent ? 'warning' : 'active'} />
								{found(c, me.id)}
							</span>
							<span class="sec small">{[others(c, me.id), c.project, c.count > 1 && plural(c.count, 'message')].filter(Boolean).join(', ')}</span>
						</Row>
					{/each}
				</Section>
			{:else if q}
				<Empty title="Nothing found" text="A search looks in subjects, messages, and the names of people and files. Every word has to be there." />
			{:else}
				<Empty title={EMPTY[box]?.[0] ?? 'No messages'} text={EMPTY[box]?.[1]}>
					{#if box === 'inbox' && me.isMember}<Btn primary onclick={onnew}>New message</Btn>{/if}
				</Empty>
			{/if}
		{/snippet}
	</State>
</div>

<style>
	.stack {
		gap: 14px;
	}
	.find {
		display: flex;
	}
	.last {
		display: -webkit-box;
		overflow: hidden;
		line-clamp: 2;
		-webkit-line-clamp: 2;
		-webkit-box-orient: vertical;
		font-size: var(--sub);
		line-height: 20px;
		color: var(--sec);
		overflow-wrap: anywhere;
	}
	.last > :global(.status) {
		margin-right: 0.3em;
	}
	.small {
		line-height: 18px;
	}
</style>
