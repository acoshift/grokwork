<script lang="ts">
	import { device } from '#lib/device.svelte.ts';
	import { person, plural, title } from '#lib/format.ts';
	import { prPath, sessionPath } from '#lib/nav.ts';
	import type { ActiveRun } from '#lib/types.ts';
	import { Board, Empty, Page, State, type Col } from '#lib/ui/index.ts';
	import { shell } from '#lib/ui/shell.svelte.ts';

	// A run can be the viewer's own private conversation, which has its own page.
	function name(r: ActiveRun) {
		if (r.sessionKind === 'project_agent') return 'Your agent chat';
		return title(r.goal, r.sessionId);
	}
	function href(r: ActiveRun) {
		if (r.sessionKind === 'project_agent') return `/projects/${encodeURIComponent(r.project ?? '')}/agent`;
		const ask = r.sessionKind === 'pr_ask' && /^([^/]+)\/([^#]+)#(\d+)$/.exec(r.askPrKey ?? '');
		return ask ? `${prPath(ask[1], ask[2], +ask[3])}/ask` : sessionPath(r.sessionId);
	}

	const cols: Col<ActiveRun>[] = [
		{ label: 'Session', width: 46, text: name },
		{ label: 'Project', width: 18, text: (r) => r.project },
		{ label: 'Started by', width: 16, text: (r) => person(r.startedByName, r.startedById) },
		{ label: 'Running for', width: 11, text: (r) => r.elapsed, sort: (r) => -Date.parse(r.startedAt ?? '') },
		{ label: 'Queue', width: 9, text: (r) => (r.queueLen ? String(r.queueLen) : undefined), sort: (r) => r.queueLen ?? 0, list: (r) => (r.queueLen ? `${r.queueLen} queued` : undefined) }
	];
	// Newest first, so a row does not move while its run goes on.
	const newest = (runs: ActiveRun[]) => runs.toSorted((a, b) => (b.startedAt ?? '').localeCompare(a.startedAt ?? ''));
</script>

<Page title="Running" flush back={device.phone ? '/more' : undefined} status={shell.projects?.data ? plural(shell.running, 'run') : ' '}>
	{#if shell.projects}
		<State of={shell.projects}>
			{#snippet children(data)}
				{#if data.runs?.length}
					<Board label="Running sessions" rows={newest(data.runs)} {cols} key={(r) => r.sessionId} {href} />
				{:else}
					<Empty icon="play" title="Nothing is running" text="Sessions show here while the agent is working on them." />
				{/if}
			{/snippet}
		</State>
	{/if}
</Page>
