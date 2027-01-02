<script lang="ts">
	import { Field, FormSheet } from '#lib/ui/index.ts';
	import ModelField from './ModelField.svelte';
	import { start } from './start';
	// Starts a session about something that failed. The server writes the task, and what is
	// typed here goes with it.
	let { project, title, note, ok = 'Start session', path, body = {}, open = $bindable(false) }: { project: string; title: string; note: string; ok?: string; path: string; body?: Record<string, unknown>; open?: boolean } = $props();
	let extra = $state('');
	let model = $state('');
</script>

<FormSheet {title} {ok} {note} bind:open submit={() => start(path, { ...body, ...(extra.trim() ? { prompt: extra.trim() } : {}), ...(model ? { model } : {}) })}>
	<Field label="Anything to add" rows={3} placeholder="Optional" bind:value={extra} />
	<ModelField {project} bind:value={model} />
</FormSheet>
