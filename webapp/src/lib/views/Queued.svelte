<script lang="ts">
	import { post } from '#lib/api.ts';
	import { me } from '#lib/me.svelte.ts';
	import { person } from '#lib/format.ts';
	import type { QueueItem } from '#lib/types.ts';
	import { Btn, Field, FormSheet, Icon } from '#lib/ui/index.ts';
	// Messages that wait for the run before them, at the end of a conversation.
	interface Props {
		items?: QueueItem[];
		project?: string;
		/** Empty for a project agent's chat. */
		session?: string;
		/** Where a message is changed and removed. */
		edit: string;
		remove: string;
		/** May remove what others wrote too. */
		controls?: boolean;
		/** Everything in it is the viewer's own, and names nobody. */
		own?: boolean;
		changed: () => Promise<unknown>;
	}
	let { items = [], project, session, edit, remove, controls, own, changed }: Props = $props();
	// Kept apart from the item, which goes away when its run starts.
	let taskId = $state('');
	let open = $state(false);
	let text = $state('');
	const mine = (q: QueueItem) => own || (q.authorId ?? '') === (me.id ?? '');
</script>

{#each items as q (q.taskId)}
	<section aria-label="Waiting message">
		{#if q.prompt || q.intent || !q.files?.length}<p class="text">{q.prompt || q.intent || 'Message'}</p>{/if}
		{#if q.files?.length}<p class="with small sec"><Icon name="file" size={14} /><span class="trunc">{q.files.join(', ')}</span></p>{/if}
		<div class="foot">
			<span class="small sec">{own || mine(q) ? '' : `${person(q.authorName, q.authorId)}, `}{own || mine(q) ? 'Waiting' : 'waiting'}{items.length > 1 ? `, number ${q.position}` : ''}</span>
			{#if q.editable && mine(q)}<Btn plain icon="pencil" onclick={() => ((taskId = q.taskId), (text = q.prompt ?? ''), (open = true))}>Edit</Btn>{/if}
			{#if controls || mine(q)}<Btn plain icon="close" label="Remove from the queue" onclick={async () => (await post(remove, { taskId: q.taskId }), changed())} />{/if}
		</div>
	</section>
{/each}

<FormSheet
	title="Edit message"
	ok="Save"
	disabled={!text.trim() && !(own && items.find((q) => q.taskId === taskId)?.files?.length)}
	note={open && !items.some((q) => q.taskId === taskId) ? 'This message does not wait any more, so it cannot be changed. Copy your text to send it as a new one.' : undefined}
	bind:open
	submit={async () => {
		try {
			await post(edit, { taskId, prompt: text.trim() });
		} finally {
			await changed(); // also when it is too late, so that the sheet says so
		}
	}}
>
	<Field label="Message" rows={7} {project} {session} bind:value={text} autofocus />
</FormSheet>

<style>
	section {
		display: flex;
		flex-direction: column;
		align-self: flex-end;
		gap: 2px;
		max-width: 86%;
		min-width: 0;
	}
	.text {
		display: -webkit-box;
		overflow: hidden;
		-webkit-box-orient: vertical;
		-webkit-line-clamp: 6;
		line-clamp: 6;
		padding: 10px 16px;
		border: 1px dashed var(--off);
		border-radius: 22px 22px 6px 22px;
		color: var(--sec);
		white-space: pre-line;
		overflow-wrap: anywhere;
	}
	.with {
		display: flex;
		align-items: center;
		align-self: flex-end;
		gap: 6px;
		max-width: 100%;
		padding-right: 4px;
	}
	.foot {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		justify-content: flex-end;
		gap: 2px 10px;
	}
</style>
