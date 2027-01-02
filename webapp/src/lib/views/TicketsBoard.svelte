<script lang="ts">
	import { path } from '#lib/api.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { ClickUpList, ClickUpTask, LinearIssue, LinearList } from '#lib/types.ts';
	import type { Col } from '#lib/ui/index.ts';
	import { issueState } from './issue.ts';
	import RecordBoard from './RecordBoard.svelte';
	import TicketView from './TicketView.svelte';

	let { project, kind }: { project: string; kind: 'linear' | 'clickup' } = $props();
	type Ticket = Partial<LinearIssue & ClickUpTask>;
	const list = new Resource<Partial<LinearList & ClickUpList>>(() => path('projects', project, kind), { live: ['history'] });
	const id = (t: Ticket) => t.identifier || t.id || '';
	const cols: Col<Ticket>[] = $derived([
		{ label: kind === 'linear' ? 'Issue' : 'Task', width: 56, text: (t) => t.title || t.name },
		{ label: 'Status', width: 16, status: true, tone: (t) => issueState(t).tone, text: (t) => issueState(t).text },
		{ label: 'Key', width: 14, text: (t) => t.identifier || t.customId || t.id },
		...(!list.data || [...(list.data.issues ?? []), ...(list.data.tasks ?? [])].some((t) => t.workState) ? [{ label: kind === 'linear' ? 'In Linear' : 'In ClickUp', width: 14, text: (t: Ticket) => t.state || t.status, list: (t: Ticket) => (t.workState ? t.state || t.status : undefined) }] : [])
	]);
</script>

<RecordBoard
	title={kind === 'linear' ? 'Linear' : 'ClickUp'}
	one={kind === 'linear' ? 'issue' : 'task'}
	icon={kind === 'linear' ? 'linear' : 'list'}
	{project}
	of={list}
	rows={(d) => (d.issues ?? d.tasks ?? []) as Ticket[]}
	{cols}
	key={id}
	href={(t) => path('projects', project, kind, id(t))}
>
	{#snippet detail(id)}<TicketView {project} {kind} {id} pane />{/snippet}
</RecordBoard>
