<script lang="ts">
	import { path, post, withQuery } from '#lib/api.ts';
	import { ago, plural } from '#lib/format.ts';
	import { me } from '#lib/me.svelte.ts';
	import { param, setParam } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { Note, NoteList } from '#lib/types.ts';
	import { Act, Segmented, type Col } from '#lib/ui/index.ts';
	import NoteForm from './NoteForm.svelte';
	import NoteView from './NoteView.svelte';
	import RecordBoard from './RecordBoard.svelte';
	import SuggestedNotes from './SuggestedNotes.svelte';

	let { project }: { project: string } = $props();
	const base = $derived(path('projects', project, 'memory'));
	const trash = $derived(param('show') === 'deleted');
	const list = new Resource<NoteList>(() => withQuery(base, { trash }), { live: ['memory', 'config'] });
	const when = (n: Note) => n.deletedAt ?? n.updatedAt;
	const who = (n: Note) => {
		const by = n.deletedBy ?? n.updatedBy;
		return by.sessionId ? 'From an agent' : by.name || by.actorId;
	};
	/** By agents, since counting began. */
	const opened = (n: Note) => (n.reads === undefined ? undefined : n.reads ? plural(n.reads, 'time') : 'Not yet');
	// The same name can be in the trash more than once.
	const key = (n: Note) => (n.deletedAt ? `${n.name}@${n.revision}` : n.name);
	const cols: Col<Note>[] = $derived([
		{ label: 'About', width: 42, text: (n) => n.description },
		{ label: 'Name', width: 20, mono: true, text: (n) => n.name, list: false },
		{ label: trash ? 'Deleted by' : 'Changed by', width: 14, text: who },
		{ label: trash ? 'Deleted' : 'Changed', width: 14, text: (n) => ago(when(n), true), sort: (n) => -Date.parse(when(n)) },
		...(list.data?.readsSince && !trash ? [{ label: 'Opened', width: 10, text: (n: Note) => opened(n), sort: (n: Note) => -(n.reads ?? 0), list: false as const }] : [])
	]);
	let adding = $state(false);
	async function show(v: string) {
		await setParam('sel', undefined);
		await setParam('show', v);
	}
</script>

{#snippet controls()}
	<Segmented label="Show" options={[{ value: '', label: 'Notes' }, { value: 'deleted', label: 'Deleted' }]} value={trash ? 'deleted' : ''} onpick={show} />
{/snippet}
{#snippet actions()}
	{#if me.canPick(project)}<Act icon="plus" label="New note" primary onclick={() => (adding = true)} />{/if}
{/snippet}

<RecordBoard
	title="Memory"
	one="note"
	icon="memory"
	{project}
	of={list}
	rows={(d) => d.notes}
	{cols}
	{key}
	href={(n) => withQuery(path('projects', project, 'memory', n.name), { revision: n.deletedAt && n.revision })}
	{controls}
	{actions}
	empty={trash ? 'Deleted notes stay here for 30 days.' : 'Agents keep notes here for later sessions on this project.'}
>
	{#snippet above(d)}
		{#if !d.enabled}<p class="off">Agents don’t see or change these notes. Memory is turned off for this project.</p>{/if}
		{#if d.enabled && !trash}<SuggestedNotes {project} onkept={() => list.reload()} />{/if}
	{/snippet}
	{#snippet detail(k)}
		{const [name, revision] = $derived(k.split('@'))}
		<NoteView {project} {name} trashed={Number(revision) || undefined} pane ongone={() => setParam('sel', undefined)} />
	{/snippet}
</RecordBoard>

<NoteForm bind:open={adding} submit={(n) => post(path('projects', project, 'memory', n.name), { ...n })} ondone={() => list.reload()} />

<style>
	.off {
		color: var(--sec);
	}
</style>
