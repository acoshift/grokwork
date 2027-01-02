<script lang="ts">
	import NewProject from '#lib/config/NewProject.svelte';
	import { device } from '#lib/device.svelte.ts';
	import { ago, plural } from '#lib/format.ts';
	import { me } from '#lib/me.svelte.ts';
	import { to } from '#lib/nav.ts';
	import { projectChats } from '#lib/chats.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { ActiveRun, AgentChatList, ProjectName } from '#lib/types.ts';
	import { Act, Board, Empty, Page, Row, Section, State, type Col } from '#lib/ui/index.ts';
	import { shell } from '#lib/ui/shell.svelte.ts';
	import AgentList from '#lib/views/AgentList.svelte';
	import AskBar from '#lib/views/AskBar.svelte';
	import RunRows from '#lib/views/RunRows.svelte';

	const num = (n?: number) => (n ? String(n) : undefined);
	const cols: Col<ProjectName>[] = [
		{ label: 'Project', width: 32, text: (p) => p.name },
		{ label: 'Activity', width: 17, status: true, text: (p) => (p.running ? `${p.running} running` : p.queued ? `${p.queued} queued` : undefined), sort: (p) => -(p.running ?? 0) },
		{ label: 'Pull requests', width: 14, text: (p) => num(p.openPRs), sort: (p) => -(p.openPRs ?? 0), list: (p) => (p.openPRs ? plural(p.openPRs, 'open PR') : undefined) },
		{ label: 'CI', width: 12, status: true, tone: () => 'bad', text: (p) => (p.checksFailing ? `${p.checksFailing} failing` : undefined), sort: (p) => -(p.checksFailing ?? 0) },
		{ label: 'Sessions', width: 11, text: (p) => num(p.sessions), sort: (p) => -(p.sessions ?? 0), list: false },
		{ label: 'Last activity', width: 14, text: (p) => (device.mac || !p.lastActivity ? ago(p.lastActivity, true) : `active ${ago(p.lastActivity)}`), sort: (p) => -Date.parse(p.lastActivity || '1970-01-01') }
	];
	// The phone opens with the viewer's chats with the agents, when there are any to have.
	const chats = new Resource<AgentChatList>(() => (device.phone && me.canAgent ? '/agent-chats' : null), { live: ['history', 'chats'] });
	const rows = $derived.by(() => {
		const data = shell.projects?.data;
		if (!device.phone || !data) return [];
		const off = chats.data?.off ?? [];
		return projectChats(data.projects.filter((p) => !p.inactive), data.runs ?? [], chats.data?.chats ?? [], (p) => me.canAgent && !off.includes(p));
	});
	const agents = $derived(rows.filter((r) => r.agent).map((r) => r.project.name));
	const known = $derived(!!chats.data || !!chats.error);
	const canStart = $derived(me.who?.projects.some((p) => me.canStart(p)));
</script>

{#snippet ask()}<AskBar projects={agents} />{/snippet}

{#snippet running(runs: ActiveRun[] | undefined)}
	{#if runs?.length}<Section title="Running now" count={runs.length}><RunRows {runs} project /></Section>{/if}
{/snippet}

<Page title="Projects" bottom={known && agents.length ? ask : undefined}>
	{#snippet actions()}
		{#if me.isAdmin}<NewProject toolbar />{/if}
		{#if canStart}<Act icon="plus" label="New session" primary href={to('/start')} />{/if}
	{/snippet}
	{#if shell.projects}
		<State of={shell.projects}>
			{#snippet children(data)}
				{const active = $derived(data.projects.filter((p) => !p.inactive))}
				{const inactive = $derived(data.projects.filter((p) => p.inactive))}
				{#if !device.phone}{@render running(data.runs)}{/if}
				{#if active.length && device.phone}
					<AgentList {rows} loading={!chats.data} />
				{:else if active.length}
					<Board label="Projects" rows={active} {cols} key={(p) => p.name} href={(p) => `/projects/${encodeURIComponent(p.name)}`} />
				{:else}
					<Empty icon="projects" title="No projects" text={me.isAdmin ? 'Create one to start.' : 'Ask an admin to add you to a project.'} />
				{/if}
				{#snippet closed()}{#each inactive as p (p.name)}<Row href={to(`/projects/${encodeURIComponent(p.name)}`)} title={p.name} />{/each}{/snippet}
				{#if device.phone}
					{#if shell.running || inactive.length}
						<Section>
							{#if shell.running}<Row href={to('/running')} title="Running now" trail={String(shell.running)} />{/if}
							{#if inactive.length}<details><summary>{plural(inactive.length, 'inactive project')}</summary>{@render closed()}</details>{/if}
						</Section>
					{/if}
				{:else if inactive.length}
					<details>
						<summary>{plural(inactive.length, 'inactive project')}</summary>
						<Section>{@render closed()}</Section>
					</details>
				{/if}
			{/snippet}
		</State>
	{/if}
</Page>

<style>
	summary {
		padding: 6px 0 12px;
		color: var(--sec);
		cursor: pointer;
	}
	/* A row like the one above it. */
	:global([data-ui='phone']) summary {
		padding: 12px 0;
		line-height: 22px;
	}
	:global([data-ui='phone'] .row) + details {
		border-top: 1px solid var(--line);
	}
</style>
