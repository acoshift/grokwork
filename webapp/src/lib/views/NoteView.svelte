<script lang="ts">
	import { ApiError, path, post, withQuery } from '#lib/api.ts';
	import { ago, plural } from '#lib/format.ts';
	import { me } from '#lib/me.svelte.ts';
	import { sessionPath, to } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { Note, NoteBy } from '#lib/types.ts';
	import { Btn, KV, Markdown, Page, Section, State } from '#lib/ui/index.ts';
	import NoteForm from './NoteForm.svelte';
	import RecordHead from './RecordHead.svelte';
	// One project note, or a deleted one when trashed is its revision.
	let { project, name, trashed, pane, ongone }: { project: string; name: string; trashed?: number; pane?: boolean; ongone: () => unknown } = $props();
	const at = $derived(path('projects', project, 'memory', name));
	const one = new Resource<Note>(() => withQuery(at, { trash: !!trashed, revision: trashed }), { live: ['memory'] });
	let editing = $state(false);
	const may = $derived(!!one.data && me.canPick(project));

	async function save(d: { description: string; body: string; revision?: number }) {
		try {
			await post(at, d);
		} catch (err) {
			if (!(err instanceof ApiError) || err.code !== 'conflict') throw err;
			await one.reload();
			throw new Error('This note changed while you were editing. Copy your text, close this, and edit the new version.');
		}
	}
</script>

{#snippet change(label: string, by: NoteBy, when: string)}
	<KV {label}>
		{#if by.sessionId}<a href={to(sessionPath(by.sessionId))}>An agent’s session</a>{:else}{by.name || by.actorId || 'Unknown'}{/if}, {ago(when)}
	</KV>
{/snippet}

{#snippet buttons()}
	{#if trashed}
		<Btn
			primary
			done="Restored."
			onclick={async () => {
				await post(at + '/restore', { revision: one.data!.revision });
				await ongone();
			}}>Restore</Btn
		>
	{:else}
		<Btn primary onclick={() => (editing = true)}>Edit</Btn>
		<Btn
			danger
			confirm={{ title: 'Delete this note?', message: 'Agents stop seeing it. You can restore it for 30 days.', ok: 'Delete', danger: true }}
			onclick={async () => {
				await post(at + '/delete', { revision: one.data!.revision });
				await ongone();
			}}>Delete</Btn
		>
	{/if}
{/snippet}

{#snippet note()}
	<State of={one}>
		{#snippet children(n)}
			{const by = $derived(n.deletedBy ?? n.updatedBy)}
			<div class="record">
				<div class="stack">
					<RecordHead title={n.description} href={pane ? withQuery(at, { revision: trashed }) : undefined}>
						{#snippet facts()}<span>{n.deletedAt ? 'Deleted' : 'Changed'} by {by.sessionId ? 'an agent' : by.name || by.actorId || 'somebody'}</span><span>{ago(n.deletedAt ?? n.updatedAt, true)}</span>{/snippet}
						{#if pane && may}{@render buttons()}{/if}
					</RecordHead>
					<div class="text"><Markdown text={n.body} {project} /></div>
					<Section title="Details">
						<KV label="Name" value={n.name} mono />
						{#if n.reads !== undefined}<KV label="Opened by agents" value={n.reads ? `${plural(n.reads, 'time')}${n.lastReadAt ? `, last ${ago(n.lastReadAt)}` : ''}` : 'Not yet, since this is counted'} />{/if}
						{#if n.deletedAt && n.deletedBy}{@render change('Deleted by', n.deletedBy, n.deletedAt)}{/if}
						{@render change('Changed by', n.updatedBy, n.updatedAt)}
						{@render change('Written by', n.createdBy, n.createdAt)}
					</Section>
				</div>
			</div>
			<NoteForm bind:open={editing} note={n} submit={save} ondone={() => one.reload()} />
		{/snippet}
	</State>
{/snippet}

{#if pane}{@render note()}
{:else}
	<Page title={one.data?.description ?? name} subtitle="{project} memory" inline late back={path('projects', project, 'memory')} main={may ? buttons : undefined}>{@render note()}</Page>
{/if}

<style>
	.text {
		max-width: 720px;
	}
</style>
