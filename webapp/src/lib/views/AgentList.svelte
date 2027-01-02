<script lang="ts">
	import { path } from '#lib/api.ts';
	import type { ProjectChat } from '#lib/chats.ts';
	import { ago, plain, plural } from '#lib/format.ts';
	import { to } from '#lib/nav.ts';
	import type { AgentChatRow } from '#lib/types.ts';
	import { Icon, Status } from '#lib/ui/index.ts';

	// The phone's first page: each project with the viewer's own chat with its agent.
	let { rows, loading }: { rows: ProjectChat[]; /** The chats are not known yet. */ loading?: boolean } = $props();

	function said(c: AgentChatRow | undefined) {
		if (!c?.at) return loading ? ' ' : 'No messages yet';
		return plain(c.text) || (c.status === 'cancelled' ? 'Stopped.' : c.status === 'error' ? 'The last turn failed.' : ' ');
	}
</script>

<ul>
	{#each rows as { project: p, agent, chat, busy, running } (p.name)}
		{const home = $derived(path('projects', p.name))}
		{const fresh = $derived(!busy && !!chat?.unread)}
		<li>
			<a class="row" href={to(agent ? path('projects', p.name, 'agent') : home)}>
				<span class="top">
					<span class="name">{p.name}</span>
					{#if fresh}<span class="new">New reply</span>{/if}
					{#if chat?.at && !busy}<span class="at">{ago(chat.at, true)}</span>{/if}
				</span>
				{#if busy}<span class="say"><Status text="Working" as="active" /> {busy.activity}</span>
				{:else if agent}<span class={['say', { fresh }]}>{said(chat)}</span>{/if}
				{#if running || p.openPRs || p.checksFailing}
					<span class="facts has">
						{#if running}<span>{running} running</span>{/if}
						{#if p.openPRs}<span>{plural(p.openPRs, 'open pull request')}</span>{/if}
						{#if p.checksFailing}<Status text="{p.checksFailing} failing" as="bad" />{/if}
					</span>
				{/if}
			</a>
			<!-- Beside the link and not in it: a link cannot hold another one. -->
			{#if agent}<a class="open" href={to(home)} aria-label="Open the {p.name} project"><Icon name="info" size={23} weight={1.6} /></a>{/if}
		</li>
	{/each}
</ul>

<style>
	ul {
		margin: -14px calc(-1 * var(--bleed)) 0 0;
		padding: 0;
		list-style: none;
	}
	li {
		display: flex;
		align-items: center;
		padding-right: 8px;
	}
	li + li {
		border-top: 1px solid var(--line);
	}
	.row {
		flex: 1;
		min-width: 0;
		display: flex;
		flex-direction: column;
		gap: 2px;
		padding: 12px 0;
		color: inherit;
		text-decoration: none;
	}
	.row:last-child {
		padding-right: 12px;
	}
	.top {
		display: flex;
		align-items: baseline;
		gap: 8px;
	}
	.name {
		min-width: 0;
		line-height: 22px;
		font-weight: 600;
		overflow-wrap: anywhere;
	}
	.new {
		flex: none;
		font-size: var(--sub);
		font-weight: 600;
	}
	.at {
		flex: none;
		margin-left: auto;
		font-size: var(--sub);
		color: var(--sec);
	}
	.say {
		display: -webkit-box;
		-webkit-box-orient: vertical;
		-webkit-line-clamp: 2;
		line-clamp: 2;
		overflow: hidden;
		font-size: var(--sub);
		line-height: 20px;
		color: var(--sec);
		overflow-wrap: anywhere;
	}
	.fresh {
		color: var(--ink);
	}
	/* A fact goes to the next line whole. */
	.has {
		display: flex;
		flex-wrap: wrap;
		column-gap: 0.3em;
		font-size: 13px;
		line-height: 18px;
		color: var(--sec);
	}
	.has > :global(*) {
		white-space: nowrap;
	}
	.has > :global(:not(:first-child).status) {
		margin-left: 0;
	}
	.has > span:has(+ :global(.status)) {
		margin-right: 0.4em;
	}
	.open {
		display: flex;
		align-items: center;
		justify-content: center;
		flex: none;
		width: 48px;
		height: 48px;
		margin-left: 4px;
		color: var(--sec);
	}
	.row:active .name,
	.open:active {
		opacity: 0.6;
	}
</style>
