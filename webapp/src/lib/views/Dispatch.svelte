<script lang="ts">
	import { me } from '#lib/me.svelte.ts';
	import type { BoundSession } from '#lib/types.ts';
	import { title } from '#lib/format.ts';
	import { Btn, Field, Section } from '#lib/ui/index.ts';
	import type { ConfirmOptions } from '#lib/ui/dialogs.svelte.ts';
	import type { IconName } from '#lib/ui/icons.ts';
	import ModelField from './ModelField.svelte';
	import { start } from './start';

	export interface Action {
		label: string;
		icon: IconName;
		/** API path to post to. */
		path: string;
		primary?: boolean;
		/** Always a new session, whatever is picked under Session. */
		fresh?: boolean;
		confirm?: ConfirmOptions;
	}
	interface Props {
		project: string;
		actions: Action[];
		/** Sessions already on this record that can take the work. */
		hits?: BoundSession[];
		/** Sent with every action. */
		body?: Record<string, unknown>;
		kind?: 'task' | 'review';
		heading?: string;
		note?: string;
	}
	let { project, actions, hits = [], body = {}, kind = 'task', heading = 'Start a session', note }: Props = $props();

	let extra = $state('');
	let model = $state('');
	let picked = $state<string>();
	const reuse = $derived(picked !== undefined && (picked === '' || hits.some((h) => h.sessionId === picked)) ? picked : (hits[0]?.sessionId ?? ''));
	// A session keeps the model it began with.
	const takesModel = $derived(!reuse || actions.some((a) => a.fresh));

	const run = (a: Action) =>
		start(a.path, {
			...body,
			...(extra.trim() ? { extra: extra.trim() } : {}),
			...(model && (a.fresh || !reuse) ? { model } : {}),
			...(a.fresh || !hits.length ? {} : reuse ? { threadId: reuse } : { forceNew: true })
		});
</script>

{#if me.canStart(project) && actions.length}
	<Section title={heading} foot={note} padded>
		<Field label="Extra instructions" rows={2} placeholder="Optional" bind:value={extra} />
		{#if hits.length}
			<Field
				label="Session"
				bind:value={() => reuse, (v) => (picked = v)}
				options={[...hits.map((h) => ({ value: h.sessionId, label: `Continue: ${title(h.goal, h.sessionId)}${h.busy ? ' (busy)' : ''}` })), { value: '', label: 'New session' }]}
			/>
		{/if}
		{#if takesModel}<ModelField {project} {kind} bind:value={model} />{/if}
		<div class="hrow">
			{#each actions as a (a.label)}<Btn icon={a.icon} primary={a.primary} confirm={a.confirm} onclick={() => run(a)}>{a.label}</Btn>{/each}
		</div>
	</Section>
{/if}
