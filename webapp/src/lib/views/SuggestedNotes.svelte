<script lang="ts">
	import { path, post } from '#lib/api.ts';
	import { ago, plural } from '#lib/format.ts';
	import { me } from '#lib/me.svelte.ts';
	import { sessionPath, to } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { SuggestedNote, SuggestedNoteList } from '#lib/types.ts';
	import { Btn, FormSheet, Row, Section, Status } from '#lib/ui/index.ts';
	import ModelField from './ModelField.svelte';
	import NoteForm from './NoteForm.svelte';

	// Notes that a model wrote from past sessions. Its words come from what others
	// typed, so they are shown as plain text.
	let { project, onkept }: { project: string; onkept: () => unknown } = $props();
	const base = $derived(path('projects', project, 'memory-suggestions'));
	const list = new Resource<SuggestedNoteList>(() => base, { live: ['memory'] });
	const d = $derived(list.data);
	const can = $derived(me.canStart(project) && me.canShip(project));

	let asking = $state(false);
	let model = $state('');
	let editing = $state(false);
	let picked = $state<SuggestedNote>();

	async function keep(n: SuggestedNote, as: { name: string; description: string; body: string } = n) {
		await post(`${base}/${n.id}/keep`, { name: as.name, description: as.description, body: as.body });
		await Promise.all([list.reload(), onkept()]);
	}
	async function reject(n: SuggestedNote) {
		await post(`${base}/${n.id}/reject`, {});
		await list.reload();
	}
</script>

{#if d && (d.suggestions.length || d.running || d.error || (can && d.unread))}
	<div class="box">
		<Section title="Suggested notes" foot={d.suggestions.length ? 'Agents see a note only after you keep it. It can be wrong or out of date.' : undefined}>
			{#snippet actions()}
				{#if d.running}<Status text="Reading past sessions" as="active" />
				{:else if can && d.unread}<Btn icon="memory" onclick={() => ((model = ''), (asking = true))}>Suggest notes…</Btn>{/if}
			{/snippet}
			{#if d.error && !d.running}<Row title="The last try failed" sub={d.error} />{/if}
			{#each d.suggestions as n (n.id)}
				<Row title={n.description}>
					{#snippet children()}
						<span class="body">{n.body}</span>
						<span class="from small sec">
							<span class="mono">{n.name}</span>
							{#each n.sessions.slice(0, 3) as s (s.sessionId)}<a href={to(sessionPath(s.sessionId, project))}>{s.goal || s.sessionId}</a>{/each}
							{#if n.sessions.length > 3}<span>and {plural(n.sessions.length - 3, 'more session')}</span>{/if}
						</span>
						{#if can}
							<span class="hrow">
								<Btn icon="check" onclick={() => keep(n)}>Keep</Btn>
								<Btn onclick={() => ((picked = n), (editing = true))}>Edit…</Btn>
								<Btn onclick={() => reject(n)}>Reject</Btn>
							</span>
						{/if}
					{/snippet}
				</Row>
			{:else}
				{#if d.running}<Row sub="This takes a few minutes. You get a message in your inbox when it is done." />
				{:else if d.unread}<Row sub={`${plural(d.unread, 'past session')} not read for notes yet.${d.at ? ` Last read ${ago(d.at)}.` : ''}`} />{/if}
			{/each}
		</Section>
	</div>
{/if}

<FormSheet
	title="Suggest notes from past sessions"
	ok="Suggest"
	note="A model reads what people asked and what agents answered, the newest sessions first, in up to 7 calls. You choose what to keep. Private chats and cases are left out."
	bind:open={asking}
	submit={async () => {
		await post(base, { model });
		await list.reload();
	}}
>
	<ModelField {project} kind="review" bind:value={model} />
</FormSheet>

<NoteForm
	bind:open={editing}
	draft={picked}
	submit={(n) => keep(picked!, n)}
	ondone={() => undefined}
/>

<style>
	.box {
		padding: 12px 16px;
	}
	:global([data-ui='phone']) .box {
		padding: 0;
	}
	.body {
		display: block;
		margin-top: 4px;
		white-space: pre-wrap;
		overflow-wrap: anywhere;
		color: var(--sec);
	}
	.from {
		display: flex;
		flex-wrap: wrap;
		gap: 2px 12px;
		margin: 6px 0;
	}
</style>
