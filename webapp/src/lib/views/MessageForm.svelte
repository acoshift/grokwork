<script lang="ts">
	import { path, withQuery } from '#lib/api.ts';
	import { refName } from '#lib/format.ts';
	import { me } from '#lib/me.svelte.ts';
	import { open as openPage } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { CaseList, MessagePerson, ShipBoard } from '#lib/types.ts';
	import { Avatar, Btn, Field, FormSheet, MultiSelect } from '#lib/ui/index.ts';
	import { dialogs } from '#lib/ui/dialogs.svelte.ts';
	import { shell } from '#lib/ui/shell.svelte.ts';
	import { encodeAll } from '#lib/ui/files.ts';
	import Attach from './Attach.svelte';
	import { REMIND, remind, sender, type About } from './messages';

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
	let files = $state.raw<File[]>([]);
	// Work that is offered waits until somebody takes it.
	let chosenDays = $state<string>();
	const days = $derived(chosenDays ?? (handOver ? '1' : ''));
	const names = $derived((shell.projects?.data?.projects ?? []).map((p) => p.name));
	const where = $derived(project || picked || (names.length === 1 ? names[0] : ''));
	const people = new Resource<{ people: MessagePerson[] }>(() => (open && where ? path('projects', where, 'people') : null));
	const offer = new Resource<{ note: string; open?: { toName: string; fromName: string; url?: string } }>(() => (open && handOver ? path('sessions', handOver, 'handover') : null));
	const choice = $derived((people.data?.people ?? []).filter((p) => p.id !== me.id && (!handOver || p.canAnswer)));
	// Somebody picked for another project is not on this one.
	const chosen = $derived(to.filter((id) => choice.some((p) => p.id === id)));
	const send = sender();

	// A new message can be about something too. The lists are read when somebody asks for them.
	let attaching = $state(false);
	let thing = $state('');
	const from = $derived(open && attaching && !about && !handOver ? where : '');
	const prs = new Resource<ShipBoard>(() => (from ? withQuery('/ship', { project: from, state: 'open' }) : null));
	const cases = new Resource<CaseList>(() => (from ? withQuery('/cases', { project: from }) : null));
	const things = $derived([
		{ group: 'Pull requests', options: (prs.data?.rows ?? []).filter((r) => r.ghOwner && r.ghRepo && r.number).map((r) => ({ value: `pr ${r.ghOwner}/${r.ghRepo}#${r.number}`, label: `${refName(r.ghRepo, r.number)} ${r.title ?? ''}` })) },
		{ group: 'Cases', options: (cases.data?.cases ?? []).filter((c) => c.caseKey).map((c) => ({ value: `case ${c.caseKey}`, label: `${c.caseKey} ${c.title ?? ''}` })) }
	]);
	// What was picked in another project is not in this one's lists.
	const picks = $derived(things.some((g) => g.options.some((o) => o.value === thing)) ? thing : '');
	const attached = $derived<About | undefined>(picks.startsWith('pr ') ? { pr: picks.slice(3) } : picks.startsWith('case ') ? { caseKey: picks.slice(5) } : undefined);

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
		const body = handOver ? { to: chosen[0], text: text.trim() } : { to: chosen, subject: title.trim(), text: text.trim(), ...(about ?? attached) };
		const at = handOver ? path('sessions', handOver, 'handover') : path('projects', where, 'messages');
		const r = await send<{ conversationId: string }>(at, { ...body, ...remind(days), ...(files.length ? { attachments: await encodeAll(files) } : {}) });
		to = [];
		title = text = filled = thing = '';
		files = [];
		chosenDays = undefined;
		attaching = false;
		if (handOver) dialogs.say('Offered. It stays yours until they accept.');
		else if (about) dialogs.say('Sent.');
		else await openPage(path('messages', r.conversationId));
	}
</script>

<FormSheet
	title={handOver ? 'Hand over' : 'New message'}
	ok={handOver ? 'Offer' : 'Send'}
	disabled={!chosen.length || (!text.trim() && !files.length) || (!handOver && !title.trim()) || !!offer.data?.open}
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
		<MultiSelect
			label="To"
			placeholder="Choose people"
			options={choice.map((p) => ({ value: p.id, label: p.name, help: p.canAnswer ? undefined : 'Can read, but not answer' }))}
			note={people.error || (people.data ? 'Nobody else is on this project.' : 'Loading…')}
			bind:value={() => chosen, (v) => (to = [...to.filter((id) => !chosen.includes(id)), ...v])}
		>
			{#snippet lead(o, size)}<Avatar id={o.value} name={o.label} {size} />{/snippet}
		</MultiSelect>
	{/if}
	{#if handOver && people.data && !choice.length}<p class="sec">Nobody else on this project can take it over.</p>{/if}
	{#if !handOver}<Field label="Subject" bind:value={title} />{/if}
	{#if !handOver && !about && where}
		{#if attaching}
			<Field label="About (optional)" bind:value={() => picks, (v) => (thing = v)} options={[{ value: '', label: 'Nothing' }, ...things.filter((g) => g.options.length)]} help={prs.error || cases.error || undefined} />
		{:else}<div><Btn onclick={() => (attaching = true)}>Attach a pull request or case</Btn></div>{/if}
	{/if}
	<Field label="Message" project={where} people rows={handOver ? 9 : 6} bind:value={text} help="Only the people in it can read it. Whoever runs this server could open the files." />
	<Attach bind:files />
	<Field label="Remind me if nobody answers" options={REMIND} bind:value={() => days, (v) => (chosenDays = v)} />
</FormSheet>
