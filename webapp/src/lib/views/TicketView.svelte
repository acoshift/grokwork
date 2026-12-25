<script lang="ts">
	import { path } from '#lib/api.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import { me } from '#lib/me.svelte.ts';
	import type { ClickUpTask, LinearIssue } from '#lib/types.ts';
	import { Markdown, Section, State, Status } from '#lib/ui/index.ts';
	import BoundSessions from './BoundSessions.svelte';
	import Dispatch from './Dispatch.svelte';
	import RecordHead from './RecordHead.svelte';
	// A Linear issue or a ClickUp task.
	let { project, kind, id, pane }: { project: string; kind: 'linear' | 'clickup'; id: string; pane?: boolean } = $props();
	const at = $derived(path('projects', project, kind, id));
	const one = new Resource<Partial<LinearIssue & ClickUpTask>>(() => at, { live: ['history'] });
</script>

<State of={one}>
	{#snippet children(t)}
		<div class="record">
			<div class="stack">
				<RecordHead title={t.title || t.name || id} href={pane ? at : undefined} external={t.url} externalLabel={kind === 'linear' ? 'Linear' : 'ClickUp'}>
					{#snippet facts()}<span class="mono">{t.identifier || t.customId || id}</span><Status text={t.state || t.status} /><Status text={t.workState} />{/snippet}
				</RecordHead>
				<div class="record-grid">
					<div class="stack">
						{#if t.description}<Section title="Description" padded><Markdown text={t.description} {project} /></Section>{/if}
						<Dispatch {project} hits={t.fixHits} actions={me.canStartFix(project) ? [{ label: 'Fix', icon: 'bolt', path: at + '/fix', primary: true }] : []} />
					</div>
					<div class="stack"><BoundSessions sessions={t.sessions} /></div>
				</div>
			</div>
		</div>
	{/snippet}
</State>
