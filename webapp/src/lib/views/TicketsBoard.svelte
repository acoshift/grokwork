<script lang="ts">
	import { path } from '#lib/api.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { ClickUpList, ClickUpTask, LinearIssue, LinearList } from '#lib/types.ts';
	import type { Col } from '#lib/ui/index.ts';
	import RecordBoard from './RecordBoard.svelte';
	import TicketView from './TicketView.svelte';

	let { project, kind }: { project: string; kind: 'linear' | 'clickup' } = $props();
	type Ticket = Partial<LinearIssue & ClickUpTask>;
	const list = new Resource<Partial<LinearList & ClickUpList>>(() => path('projects', project, kind), { live: ['history'] });
	const id = (t: Ticket) => t.identifier || t.id || '';
	const cols: Col<Ticket>[] = $derived([
		{ label: kind === 'linear' ? 'Issue' : 'Task', width: 56, text: (t) => t.title || t.name },
		{ label: 'Key', width: 14, mono: true, text: (t) => t.identifier || t.customId || t.id },
		{ label: 'State', width: 15, status: true, text: (t) => t.state || t.status },
		{ label: 'Work', width: 15, status: true, text: (t) => t.workState }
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
