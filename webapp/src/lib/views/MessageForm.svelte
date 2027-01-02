<script lang="ts">
	import { path, post } from '#lib/api.ts';
	import { me } from '#lib/me.svelte.ts';
	import { open as openPage } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { MessagePerson } from '#lib/types.ts';
	import { Field, FormSheet, Toggle } from '#lib/ui/index.ts';
	import { dialogs } from '#lib/ui/dialogs.svelte.ts';
	import { shell } from '#lib/ui/shell.svelte.ts';
	import { sendKey, type About } from './messages';

	interface Props {
		open: boolean;
		/** Without it the form asks for the project. */
		project?: string;
		about?: About;
		/** The subject to start with. */
		subject?: string;
		/** The session to hand over. Then it goes to one person, and waits for their answer. */
		handOver?: string;
	}
	let { open = $bindable(), project, about, subject = '', handOver }: Props = $props();

	let picked = $state('');
	let to = $state<string[]>([]);
	let title = $state('');
	let text = $state('');
	const names = $derived((shell.projects?.data?.projects ?? []).map((p) => p.name));
	const where = $derived(project || picked || (names.length === 1 ? names[0] : ''));
	const people = new Resource<{ people: MessagePerson[] }>(() => (open && where ? path('projects', where, 'people') : null));
	const offer = new Resource<{ note: string; open?: { toName: string; fromName: string; url?: string } }>(() => (open && handOver ? path('sessions', handOver, 'handover') : null));
	const choice = $derived((people.data?.people ?? []).filter((p) => p.id !== me.id && (!handOver || p.canAnswer)));
	// Somebody picked for another project is not on this one.
	const chosen = $derived(to.filter((id) => choice.some((p) => p.id === id)));
	const key = sendKey();

	let filled = '';
	$effect(() => {
		if (!open) return;
		title ||= subject;
	});
	$effect(() => {
		const note = offer.data?.note;
		if (note && filled !== handOver) {
			filled = handOver ?? '';
			text ||= note;
		}
	});

	async function submit() {
		const body = handOver ? { to: chosen[0], text: text.trim() } : { to: chosen, subject: title.trim(), text: text.trim(), ...about };
		const at = handOver ? path('sessions', handOver, 'handover') : path('projects', where, 'messages');
		const r = await post<{ conversationId: string }>(at, { ...body, idempotencyKey: key(at + JSON.stringify(body)) });
		to = [];
		title = text = filled = '';
		if (handOver) dialogs.say('Offered. It stays yours until they accept.');
		else if (about) dialogs.say('Sent.');
		else await openPage(path('messages', r.conversationId));
	}
</script>

<FormSheet
	title={handOver ? 'Hand over' : 'New message'}
	ok={handOver ? 'Offer' : 'Send'}
	disabled={!chosen.length || !text.trim() || (!handOver && !title.trim()) || !!offer.data?.open}
	bind:open
	{submit}
>
	{#if offer.data?.open}
		{const o = $derived(offer.data.open)}
		<p>{o.fromName} offered this to {o.toName} already, and waits for an answer. {#if o.url}<a href={o.url}>Open the offer</a>{/if}</p>
	{/if}
	{#if !project && names.length > 1}
		<Field label="Project" options={[{ value: '', label: 'Choose a project' }, ...names]} bind:value={picked} />
	{/if}
	{#if handOver}
		<Field label="To" options={[{ value: '', label: 'Choose a person' }, ...choice.map((p) => ({ value: p.id, label: p.name }))]} bind:value={() => chosen[0] ?? '', (v) => (to = v ? [v] : [])} help="They get it only when they accept. You stay on it as co-owner." />
	{:else if where}
		<div class="to" role="group" aria-label="To">
			<span class="sec small">To</span>
			<div class="people">
				{#each choice as p (p.id)}
					<Toggle label={p.name} help={p.canAnswer ? undefined : 'Can read, but not answer'} bind:checked={() => chosen.includes(p.id), (on) => (to = on ? [...to, p.id] : to.filter((id) => id !== p.id))} />
				{:else}
					<span class="sec">{people.error || (people.data ? 'Nobody else is on this project.' : 'Loading…')}</span>
				{/each}
			</div>
		</div>
	{/if}
	{#if handOver && people.data && !choice.length}<p class="sec">Nobody else on this project can take it over.</p>{/if}
	{#if !handOver}<Field label="Subject" bind:value={title} />{/if}
	<Field label="Message" project={where} skills={false} rows={handOver ? 9 : 6} bind:value={text} help="Only the people in it can read it. Whoever runs this server could open the files." />
</FormSheet>

<style>
	.to {
		display: flex;
		flex-direction: column;
		gap: 6px;
	}
	.people {
		display: flex;
		flex-direction: column;
		gap: 8px;
		max-height: 220px;
		overflow-y: auto;
	}
</style>
