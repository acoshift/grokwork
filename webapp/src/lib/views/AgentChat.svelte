<script lang="ts">
	import { innerWidth } from 'svelte/reactivity/window';
	import { path, post, withQuery } from '#lib/api.ts';
	import { device } from '#lib/device.svelte.ts';
	import { me } from '#lib/me.svelte.ts';
	import { ago, exact, person, refName, title } from '#lib/format.ts';
	import { sessionPath, to } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import { caseName, sessionWork } from '#lib/slashes.ts';
	import type { ProjectAgentChat } from '#lib/types.ts';
	import { Act, Btn, Composer, Empty, Icon, Markdown, Menu, Page, Section, Sheet, State, WorkRow } from '#lib/ui/index.ts';
	import type { Attachment } from '#lib/ui/files.ts';
	import { shell } from '#lib/ui/shell.svelte.ts';
	import LiveTurn from './LiveTurn.svelte';
	import NextSteps from './NextSteps.svelte';
	import Queued from './Queued.svelte';
	import SessionFiles from './SessionFiles.svelte';
	import { stick } from './stick.svelte';
	import WorkCard from './WorkCard.svelte';

	let { project }: { project: string } = $props();
	const at = $derived(path('projects', project, 'agent'));
	let all = $state(false);
	const chat = new Resource<ProjectAgentChat>(() => withQuery(at, { all }), { live: ['history', 'dashboard'], poll: (d) => (d?.busy ? 2000 : 0) });
	const c = $derived(chat.data);
	// Tells the server how far the viewer has read, so that no device shows it as new. It
	// looks again after each read, and a page that comes back to the front reads first.
	let told = '';
	$effect(() => {
		const n = (c?.older ?? 0) + (c?.turns?.length ?? 0);
		const mark = `${at} ${n}`;
		if (!n || c?.project !== project || mark === told || document.visibilityState !== 'visible') return;
		told = mark;
		post(at + '/read', { turn: n }).catch(() => {
			if (told === mark) told = '';
		});
	});
	const near = $derived((c?.tasks ?? []).flatMap((t) => (t.prs ?? []).map((pr) => pr.url)));
	let composer = $state<Composer>();
	const lastSent = $derived(c?.turns?.findLast((t) => !['report', 'notice'].includes(t.runKind ?? '')));
	// What the viewer sent, the newest last.
	const sent = $derived([...(c?.turns ?? []).filter((t) => !['report', 'notice'].includes(t.runKind ?? '')), ...(c?.busy && c.prompt ? [c] : []), ...(c?.queue ?? [])].map((t) => t.prompt ?? '').filter(Boolean));
	const next = $derived(c?.busy ? undefined : c?.turns?.findLast((t) => t.runKind !== 'notice')?.next);
	// What runs for the viewer now, or waits for them, is worth a card under the last message.
	const working = $derived((c?.tasks ?? []).filter((t) => t.running || t.label === 'needs_review').slice(0, 3));
	const write = (action: string, body?: Record<string, unknown>) => async () => {
		await post(at + action, body);
		await chat.reload();
	};
	let scroller = $state<HTMLElement>();
	const pinned = stick(() => scroller, () => project);
	// Beside the chat where there is room, and in a sheet where there is not.
	const wide = $derived(device.mac && innerWidth.current! >= 1180);
	let sheet = $state(false);
	let panel = $state(true);
	// A phone's first page lists the agents, so Back leads there unless the person
	// came from the project itself.
	const home = $derived(path('projects', project));
	const back = $derived(shell.previous === home ? home : '/');
	const send = async (prompt: string, attachments: Attachment[] = []) => {
		await post(at, { prompt, ...(attachments.length ? { attachments } : {}) });
		await chat.reload();
		pinned.now();
	};
	// Someone who cannot change code comes here to ask.
	const asks = $derived(!me.canShip(project));
	const examples = $derived([`What does ${project} do?`, 'What changed in the last week?', 'Who can do what in this product?']);
	const stop = { title: 'Stop the agent?', message: 'Work it already started in other sessions goes on.', ok: 'Stop', danger: true };
</script>

{#snippet stopIt()}<Btn icon="stop" danger label="Stop the agent" confirm={stop} onclick={write('/cancel')} />{/snippet}

{#snippet tasks()}
	<div class="stack">
		<Section title="Sessions it started" foot={c?.tasks?.length ? undefined : 'Sessions the agent starts for you are listed here.'}>
			{#each c?.tasks ?? [] as t (t.sessionId)}
				<WorkRow href={to(sessionPath(t.sessionId))} title={title(t.goal, t.caseTitle || t.caseKey || t.sessionId)} work={sessionWork(t)} where={[caseName(t), ...(t.prs ?? []).map((pr) => refName(pr.repo, pr.number))].filter(Boolean).join(', ')} who={person(t.ownerName)} when={ago(t.updatedAt, true)} />
			{/each}
		</Section>
	</div>
{/snippet}

<Page title="{project} agent" subtitle={c?.busy ? c.activity || 'Working' : undefined} tone="active" inline back={device.phone ? back : undefined} bind:scroller inspector={tasks} inspectorOpen={wide && panel}>
	{#snippet actions()}
		<Act icon="panel" label="Sessions it started" quiet onclick={() => (wide ? (panel = !panel) : (sheet = true))} />
		<Menu
			items={[
				...(device.phone ? [{ label: 'Open the project', icon: 'projects', href: to(home) } as const] : []),
				{
					label: 'New conversation…',
					icon: 'plus',
					disabled: c?.busy || !c?.started,
					confirm: { title: 'Start a new conversation?', message: 'The agent forgets the messages so far. They stay here for you to read.', ok: 'Start new' },
					onclick: async () => {
						await write('/new')();
						all = false;
					}
				},
				...(c?.busy ? [{ label: 'Stop…', icon: 'stop', danger: true, gap: true, confirm: stop, onclick: write('/cancel') } as const] : [])
			]}
		/>
	{/snippet}
	{#snippet bottom()}
		<NextSteps steps={c?.steps} at={at + '/steps'} {project} changed={chat.reload} />
		{#if c && !c.off}
			<Composer
				bind:this={composer}
				label="Ask or tell the {project} agent"
				draft={'agent:' + project}
				attach
				{project}
				{next}
				{sent}
				{send}
				beside={c.busy ? stopIt : undefined}
			/>
		{/if}
	{/snippet}
	<State of={chat}>
		{#snippet children(c)}
			<div class="talk">
				{#if c.off}<p class="notice">{c.off}</p>{/if}
				{#if c.older && !all}<div class="hrow center"><Btn onclick={() => (all = true)}>Show {c.older} earlier messages</Btn></div>{/if}
				{#each c.turns ?? [] as t, i (t.n ?? i)}
					{#if t.runKind === 'notice'}
						<div class="event"><Markdown text={t.response?.replaceAll(' · ', ', ')} {project} plain /></div>
					{:else}
						<article>
							{#if t.runKind !== 'report' && t.prompt}<div class="bubble"><Markdown text={t.prompt} {project} {near} /></div>{/if}
							{#if t.n}<SessionFiles id={at} base={at} files={t.files} from={t.n} sent />{/if}
							{#if t === lastSent && t.prompt && composer}<div class="again"><Btn plain icon="pencil" onclick={() => composer?.again(t.prompt!)}>Edit and resend</Btn></div>{/if}
							{#if t.response}<Markdown text={t.response} {project} {near} />{/if}
							{#if t.error || t.status === 'cancelled' || t.status === 'error'}<p class="bad"><Icon name="warn" size={16} />{t.error || (t.status === 'cancelled' ? 'Stopped.' : 'This turn failed.')}</p>{/if}
							<span class="small sec" title={exact(t.at)}>{ago(t.at)}</span>
						</article>
					{/if}
				{:else}
					{#if !c.busy && !c.off && asks}
						<Empty icon="agent" title="Ask how it works" text="It reads the code of {project} and answers in plain words. It changes nothing in the code. Only you see this chat.">
							<div class="examples">{#each examples as q (q)}<Btn onclick={() => send(q)}>{q}</Btn>{/each}</div>
						</Empty>
					{:else if !c.busy && !c.off}
						<Empty icon="agent" title="Ask it to do something" text="It starts sessions, checks on them, files cases, and tells you what is going on in {project}. Only you see this chat." />
					{/if}
				{/each}
				{#if c.busy}<LiveTurn run={c} id={at} base={at} files={c.runFiles} after={(c.older ?? 0) + (c.turns?.length ?? 0)} {project} onstop={c.off ? write('/cancel') : undefined} {stop} />{/if}
				{const last = $derived(c.busy ? undefined : working)}
				{#if last?.length}<div class="made">{#each last as t (t.sessionId)}<WorkCard session={t} />{/each}</div>{/if}
				<Queued items={c.queue} {project} own edit={at + '/queue/edit'} remove={at + '/queue/remove'} changed={chat.reload} />
			</div>
		{/snippet}
	</State>
</Page>

<Sheet title="Sessions it started" bind:open={sheet}>{@render tasks()}</Sheet>

<style>
	article {
		display: flex;
		flex-direction: column;
		gap: 12px;
		min-width: 0;
	}
	.again {
		display: flex;
		justify-content: flex-end;
		margin-block: -10px -6px;
	}
	.event {
		color: var(--sec);
		font-size: var(--sub);
	}
	.examples,
	.made {
		display: flex;
		flex-direction: column;
		gap: 10px;
	}
	.examples {
		align-items: flex-start;
		margin-top: 14px;
	}
	.examples :global(.btn) {
		padding-block: 8px;
		white-space: normal;
		text-align: left;
	}
	.center {
		justify-content: center;
	}
	.bad {
		display: flex;
		gap: 7px;
		color: var(--stop);
		overflow-wrap: anywhere;
	}
</style>
