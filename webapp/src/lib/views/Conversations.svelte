<script lang="ts">
	import { path, withQuery } from '#lib/api.ts';
	import { ago, plural } from '#lib/format.ts';
	import { me } from '#lib/me.svelte.ts';
	import { param, setParam } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { ConversationList } from '#lib/types.ts';
	import { Btn, Empty, Row, Section, State, Status } from '#lib/ui/index.ts';
	import { others, preview } from './messages';

	let { onnew }: { onnew: () => void } = $props();
	const box = $derived(param('box') || 'inbox');
	const list = new Resource<ConversationList>(() => withQuery('/messages', { box: box === 'inbox' ? '' : box }), { live: ['messages', 'config'] });
	const BOXES = [
		['inbox', 'Inbox'],
		['sent', 'Sent'],
		['archived', 'Archived']
	];
	const EMPTY: Record<string, [string, string]> = {
		inbox: ['No messages', 'Write to somebody on your projects, or hand work over to them.'],
		sent: ['Nothing sent', 'What you and your agents write is listed here.'],
		archived: ['Nothing archived', 'An archived conversation comes back when somebody answers.']
	};
</script>

<div class="stack">
	<div class="hrow" role="group" aria-label="Show">
		{#each BOXES as [v, name] (v)}<button type="button" class="chip" aria-pressed={box === v} onclick={() => setParam('box', v === 'inbox' ? '' : v)}>{name}</button>{/each}
	</div>
	<State of={list}>
		{#snippet children(d)}
			{#if d.conversations.length}
				<Section foot={d.matched > d.conversations.length ? `The newest ${d.conversations.length} of ${d.matched}.` : undefined}>
					{#each d.conversations as c (c.id)}
						<Row title={c.subject} bold={c.unread} sub={preview(c, me.id)} href={path('messages', c.id)}>
							{#snippet meta()}
								{#if c.unread}<span class="dot"></span>Unread{/if}
								{#if c.waitsForYou}<Status text="waits for your answer" as="warning" />{/if}
								<span>{others(c, me.id)}</span><span>{c.project}</span><span>{ago(c.updatedAt)}</span>
								{#if c.count > 1}<span>{plural(c.count, 'message')}</span>{/if}
							{/snippet}
						</Row>
					{/each}
				</Section>
			{:else}
				<Empty icon="inbox" title={EMPTY[box]?.[0] ?? 'No messages'} text={EMPTY[box]?.[1]} />
				{#if box === 'inbox' && me.isMember}<div class="center"><Btn primary onclick={onnew}>New message</Btn></div>{/if}
			{/if}
		{/snippet}
	</State>
</div>

<style>
	.chip {
		min-height: 32px;
		padding: 0 14px;
		border: 0;
		border-radius: 99px;
		background: var(--fill);
		font-size: 14px;
	}
	.chip[aria-pressed='true'] {
		background: var(--ink);
		color: var(--bg);
	}
	.dot {
		width: 8px;
		height: 8px;
		border-radius: 50%;
		background: var(--blue);
	}
	.center {
		display: flex;
		justify-content: center;
	}
	.stack :global(.sub) {
		display: -webkit-box;
		overflow: hidden;
		line-clamp: 2;
		-webkit-line-clamp: 2;
		-webkit-box-orient: vertical;
	}
	:global([data-ui='mac']) .chip {
		min-height: 22px;
		padding: 0 10px;
		font-size: 12px;
	}
</style>
