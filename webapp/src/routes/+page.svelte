<script lang="ts">
	import { device } from '#lib/device.svelte.ts';
	import { ago, plural } from '#lib/format.ts';
	import { me } from '#lib/me.svelte.ts';
	import { sessionPath, to } from '#lib/nav.ts';
	import type { ProjectName } from '#lib/types.ts';
	import { Act, Board, Empty, Page, Row, Section, State, Status, type Col } from '#lib/ui/index.ts';
	import { shell } from '#lib/ui/shell.svelte.ts';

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

<Page title="Projects" flush status={shell.projects?.data ? plural(shell.projects.data.projects.length, 'project') : ' '}>
	{#snippet actions()}
		{#if canStart}<Act icon="plus" label="New session" primary href={to('/start')} />{/if}
	{/snippet}
	{#if shell.projects}
		<State of={shell.projects}>
			{#snippet children(data)}
				{const active = $derived(data.projects.filter((p) => !p.inactive))}
				{const inactive = $derived(data.projects.filter((p) => p.inactive))}
				{#if data.runs?.length}
					<div class={{ pad: device.mac }}>
						<Section title="Running now">
							{#each data.runs as r (r.sessionId)}
								<Row href={to(sessionPath(r.sessionId))} title={r.activity || 'Working'} trail={r.elapsed}>
									{#snippet meta()}<Status text="running" /><span>{r.project}</span>{#if r.queueLen}<span>{r.queueLen} queued</span>{/if}{/snippet}
								</Row>
							{/each}
						</Section>
					</div>
				{/if}
				{#if active.length}
					<Board label="Projects" rows={active} {cols} key={(p) => p.name} href={(p) => `/projects/${encodeURIComponent(p.name)}`} />
				{:else}
					<Empty icon="projects" title="No projects" text={me.isAdmin ? 'Add one in Config.' : 'Ask an admin to add you to a project.'} />
				{/if}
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
