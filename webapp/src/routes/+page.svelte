<script lang="ts">
	import NewProject from '#lib/config/NewProject.svelte';
	import { device } from '#lib/device.svelte.ts';
	import { ago, plural } from '#lib/format.ts';
	import { me } from '#lib/me.svelte.ts';
	import { to } from '#lib/nav.ts';
	import type { ActiveRun, ProjectName } from '#lib/types.ts';
	import { Act, Board, Empty, Page, Row, Section, State, type Col } from '#lib/ui/index.ts';
	import { shell } from '#lib/ui/shell.svelte.ts';
	import AgentList from '#lib/views/AgentList.svelte';
	import RunRows from '#lib/views/RunRows.svelte';

	const num = (n?: number) => (n ? String(n) : undefined);
	const cols: Col<ProjectName>[] = [
		{ label: 'Project', width: 32, text: (p) => p.name },
		{ label: 'Activity', width: 17, status: true, text: (p) => (p.running ? `${p.running} running` : p.queued ? `${p.queued} queued` : undefined), sort: (p) => -(p.running ?? 0) },
		{ label: 'Pull requests', width: 14, text: (p) => num(p.openPRs), sort: (p) => -(p.openPRs ?? 0), list: (p) => (p.openPRs ? plural(p.openPRs, 'open PR') : undefined) },
		{ label: 'CI', width: 12, status: true, tone: () => 'bad', text: (p) => (p.checksFailing ? `${p.checksFailing} failing` : undefined), sort: (p) => -(p.checksFailing ?? 0) },
		{ label: 'Sessions', width: 11, text: (p) => num(p.sessions), sort: (p) => -(p.sessions ?? 0), list: false },
		{ label: 'Last activity', width: 14, text: (p) => ago(p.lastActivity), sort: (p) => -Date.parse(p.lastActivity || '1970-01-01') }
	];
	const canStart = $derived(me.who?.projects.some((p) => me.canStart(p)));
</script>

{#snippet running(runs: ActiveRun[] | undefined)}
	<div class={{ pad: device.mac }}>
		<Section title="Running now">
			{#if runs?.length}<RunRows {runs} project />{:else}<Row sub="Nothing is running." />{/if}
		</Section>
	</div>
{/snippet}

<Page title="Projects" flush status={shell.projects?.data ? plural(shell.projects.data.projects.length, 'project') : ' '}>
	{#snippet actions()}
		{#if me.isAdmin}<NewProject toolbar />{/if}
		{#if canStart}<Act icon="plus" label="New session" primary href={to('/start')} />{/if}
	{/snippet}
	{#if shell.projects}
		<State of={shell.projects}>
			{#snippet children(data)}
				{const active = $derived(data.projects.filter((p) => !p.inactive))}
				{const inactive = $derived(data.projects.filter((p) => p.inactive))}
				{const agents = $derived(device.phone && me.canAgent)}
				{#if !agents}{@render running(data.runs)}{/if}
				{#if active.length && agents}
					<AgentList projects={active} runs={data.runs} />
				{:else if active.length}
					<Board label="Projects" rows={active} {cols} key={(p) => p.name} href={(p) => `/projects/${encodeURIComponent(p.name)}`} />
				{:else}
					<Empty icon="projects" title="No projects" text={me.isAdmin ? 'Create one to start.' : 'Ask an admin to add you to a project.'} />
				{/if}
				<!-- The agent list shows which of the viewer's own chats are busy. -->
				{#if agents}{@render running(data.runs?.filter((r) => r.sessionKind !== 'project_agent'))}{/if}
				{#if inactive.length}
					<details class={{ pad: device.mac }}>
						<summary>{plural(inactive.length, 'inactive project')}</summary>
						<Section>{#each inactive as p (p.name)}<Row href={to(`/projects/${encodeURIComponent(p.name)}`)} title={p.name} />{/each}</Section>
					</details>
				{/if}
			{/snippet}
		</State>
	{/if}
</Page>

<style>
	.pad {
		padding: 16px 18px;
	}
	summary {
		padding: 6px 4px 12px;
		color: var(--sec);
		cursor: pointer;
	}
</style>
