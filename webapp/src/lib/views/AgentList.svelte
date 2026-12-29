<script lang="ts">
	import { path } from '#lib/api.ts';
	import { ago, exact, plain, plural } from '#lib/format.ts';
	import { to } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { ActiveRun, AgentChatRow, ProjectName } from '#lib/types.ts';
	import { Btn, Section, Spinner, Status } from '#lib/ui/index.ts';

	// The phone's first page: a tap on a project opens the viewer's chat with its
	// agent, and the button beside it opens the project.
	let { projects, runs = [] }: { projects: ProjectName[]; runs?: ActiveRun[] } = $props();
	const chats = new Resource<{ chats: AgentChatRow[] }>(() => '/agent-chats', { live: ['history'] });

	const rows = $derived(
		projects
			.map((p) => ({
				p,
				chat: chats.data?.chats.find((c) => c.project === p.name),
				/** The viewer's own chat at work. Other people's are not sent. */
				busy: runs.find((r) => r.project === p.name && r.sessionKind === 'project_agent'),
				running: runs.filter((r) => r.project === p.name && r.sessionKind !== 'project_agent').length
			}))
			// The latest conversation first, then the projects without one as they come.
			.toSorted((a, b) => (b.chat?.at ?? '').localeCompare(a.chat?.at ?? ''))
	);
	function said(c: AgentChatRow | undefined) {
		if (!c?.at) return chats.data ? 'No messages yet' : '';
		return plain(c.text) || (c.status === 'cancelled' ? 'Stopped.' : c.status === 'error' ? 'The last turn failed.' : '');
	}
</script>

<Section title="Agents">
	{#each rows as { p, chat, busy, running } (p.name)}
		<div class="agent">
			<a href={to(path('projects', p.name, 'agent'))}>
				<span class="top">
					<span class="name">{p.name}</span>
					{#if chat?.at && !busy}<span class="at" title={exact(chat.at)}>{ago(chat.at, true)}</span>{/if}
				</span>
				{#if busy}
					<span class="said now"><Spinner size={13} label="Working" /><span class="trunc">{busy.activity || 'Working'}</span></span>
				{:else}
					<span class="said">{said(chat)}</span>
				{/if}
				{#if running || p.openPRs || p.checksFailing}
					<span class="meta">
						{#if running}<Status text="{running} running" />{/if}
						{#if p.checksFailing}<Status text="{p.checksFailing} failing" as="bad" />{/if}
						{#if p.openPRs}<span>{plural(p.openPRs, 'open PR')}</span>{/if}
					</span>
				{/if}
			</a>
			<Btn icon="projects" label="Open the project {p.name}" href={to(path('projects', p.name))} />
		</div>
	{/each}
</Section>

<style>
	.agent {
		display: flex;
		align-items: center;
		padding-right: 14px;
	}
	.agent + .agent {
		border-top: 0.5px solid var(--line);
	}
	a {
		flex: 1;
		min-width: 0;
		display: flex;
		flex-direction: column;
		gap: 2px;
		padding: 12px 12px 12px 16px;
		text-decoration: none;
	}
	a:active {
		background: var(--fill);
	}
	.agent :global(.btn) {
		width: 44px;
		min-height: 44px;
	}
	.top {
		display: flex;
		align-items: baseline;
		gap: 8px;
	}
	.name {
		flex: 1;
		min-width: 0;
		font-weight: 600;
		overflow-wrap: anywhere;
	}
	.at {
		font-size: 13px;
		color: var(--sec);
		white-space: nowrap;
	}
	/* Kept one line high while the chats load, so the list does not jump. */
	.said {
		min-height: 20px;
		font-size: 15px;
		line-height: 20px;
		color: var(--sec);
		display: -webkit-box;
		-webkit-box-orient: vertical;
		-webkit-line-clamp: 2;
		line-clamp: 2;
		overflow: hidden;
		overflow-wrap: anywhere;
	}
	.now {
		display: flex;
		align-items: center;
		gap: 7px;
	}
	.meta {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 4px 8px;
		padding-top: 4px;
		font-size: 13px;
		line-height: 18px;
		color: var(--sec);
	}
</style>
