<script lang="ts">
	import { untrack } from 'svelte';
	import type { Note } from '#lib/types.ts';
	import { Field, FormSheet } from '#lib/ui/index.ts';
	// Writes a new note, or a new text for one. What was typed stays when the
	// server refuses it, also when someone else changed the note first.
	interface Draft {
		name: string;
		description: string;
		body: string;
		revision?: number;
	}
	// draft fills in a new note.
	let { open = $bindable(false), note, draft, submit, ondone }: { open?: boolean; note?: Note; draft?: Draft; submit: (d: Draft) => Promise<unknown>; ondone: () => unknown } = $props();
	let name = $state('');
	let description = $state('');
	let body = $state('');
	let revision: number | undefined;
	$effect.pre(() => {
		if (!open) return;
		// Only as it opens: a change that arrives while someone types must not replace it.
		untrack(() => {
			name = note?.name ?? draft?.name ?? '';
			description = note?.description ?? draft?.description ?? '';
			body = note?.body ?? draft?.body ?? '';
			revision = note?.revision;
		});
	});
	async function save() {
		await submit({ name: name.trim(), description, body, revision });
		await ondone();
	}
</script>

<FormSheet title={note ? 'Edit note' : 'New note'} ok="Save" done="Saved." note="Every later session on this project can read it. Leave out secrets and customer data." disabled={!name.trim() || !description.trim() || !body.trim()} bind:open submit={save}>
	{#if !note}<Field label="Name" bind:value={name} mono autofocus placeholder="test-database-setup" help="Lowercase letters, digits, and dashes." />{/if}
	<Field label="About, in one line" bind:value={description} help="Agents see this line before they open the note. Up to 160 characters." />
	<Field label="Note" rows={10} bind:value={body} help="Markdown, up to 8 KB." />
</FormSheet>
