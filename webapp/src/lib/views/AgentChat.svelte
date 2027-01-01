<script lang="ts">
	import { innerWidth } from 'svelte/reactivity/window';
	import { path, post, withQuery } from '#lib/api.ts';
	import { device } from '#lib/device.svelte.ts';
	import { me } from '#lib/me.svelte.ts';
	import { ago, exact, title } from '#lib/format.ts';
	import { sessionPath, to } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { ProjectAgentChat, ProjectOverview } from '#lib/types.ts';
	import { Act, Btn, Composer, Empty, Icon, Markdown, Menu, Page, Row, Section, Sheet, State, Status } from '#lib/ui/index.ts';
	import { shell } from '#lib/ui/shell.svelte.ts';
	import LiveTurn from './LiveTurn.svelte';
	import Queued from './Queued.svelte';
	import { stick } from './stick.svelte';

	let { project }: { project: string } = $props();
	const at = $derived(path('projects', project, 'agent'));
	let all = $state(false);
	const chat = new Resource<ProjectAgentChat>(() => withQuery(at, { all }), { live: ['history', 'dashboard'], poll: (d) => (d?.busy ? 2000 : 0) });
	const c = $derived(chat.data);
	const overview = new Resource<ProjectOverview>(() => path('projects', project));
	const repos = $derived(overview.data?.githubRepos);
	const near = $derived((c?.tasks ?? []).flatMap((t) => (t.prs ?? []).map((pr) => pr.url)));
	let composer = $state<Composer>();
	const lastSent = $derived(c?.turns?.findLast((t) => t.prompt && !['report', 'notice'].includes(t.runKind ?? '')));
	// What the viewer sent, the newest last.
	const sent = $derived([...(c?.turns ?? []).filter((t) => !['report', 'notice'].includes(t.runKind ?? '')), ...(c?.busy && c.prompt ? [c] : []), ...(c?.queue ?? [])].map((t) => t.prompt ?? '').filter(Boolean));
	const next = $derived(c?.busy ? undefined : c?.turns?.findLast((t) => t.runKind !== 'notice')?.next);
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
	const send = async (prompt: string) => {
		await post(at, { prompt });
		await chat.reload();
		pinned.now();
	};
	// Someone who cannot change code comes here to ask.
	const asks = $derived(!me.canShip(project));
	const examples = $derived([`What does ${project} do?`, 'What changed in the last week?', 'Who can do what in this product?']);
	const stop = { title: 'Stop the agent?', message: 'Work it already started in other sessions goes on.', ok: 'Stop', danger: true };
</script>

{#snippet tasks()}
	<div class="stack">
		<Section title="Sessions it started" foot={c?.tasks?.length ? undefined : 'Sessions the agent starts for you are listed here.'}>
			{#each c?.tasks ?? [] as t (t.sessionId)}
				<Row href={to(sessionPath(t.sessionId))} title={title(t.goal, t.caseKey || t.sessionId)}>{#snippet meta()}<Status text={t.running ? 'running' : t.label} />{#if t.caseKey}<span class="mono">{t.caseKey}</span>{/if}{#each t.prs ?? [] as pr (pr.url || pr.number)}<span class="mono">#{pr.number}</span>{/each}<span>{ago(t.updatedAt)}</span>{/snippet}</Row>
			{/each}
		</Section>
	</div>
{/snippet}

<Page title="Agent" subtitle={project} inline back={device.phone ? back : undefined} bind:scroller inspector={tasks} inspectorOpen={wide && panel}>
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
		{#if c && !c.off}
			<Composer
				bind:this={composer}
				label="Message the {project} agent…"
				draft={'agent:' + project}
				{project}
				{next}
				{sent}
				{send}
			/>
		{/if}
	{/snippet}
	<State of={chat}>
		{#snippet children(c)}
			<div class="talk">
				{#if c.off}<p class="off">{c.off}</p>{/if}
				{#if c.older && !all}<div class="hrow center"><Btn onclick={() => (all = true)}>Show {c.older} earlier messages</Btn></div>{/if}
				{#each c.turns ?? [] as t, i (t.n ?? i)}
					{#if t.runKind === 'notice'}
						<div class="notice"><Markdown text={t.response} {project} {repos} plain /></div>
					{:else}
						<article>
							{#if t.runKind !== 'report' && t.prompt}<div class="ask"><Markdown text={t.prompt} {project} {repos} {near} /></div>{/if}
							{#if t === lastSent && composer}<div class="again"><Btn plain icon="pencil" onclick={() => composer?.again(t.prompt!)}>Edit and resend</Btn></div>{/if}
							{#if t.response}<Markdown text={t.response} {project} {repos} {near} />{/if}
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
				{#if c.busy}<LiveTurn run={c} {project} {repos} onstop={write('/cancel')} {stop} />{/if}
				<Queued items={c.queue} {project} own edit={at + '/queue/edit'} remove={at + '/queue/remove'} changed={chat.reload} />
			</div>
		{/snippet}
	</State>
</Page>

<Sheet title="Sessions it started" bind:open={sheet}>{@render tasks()}</Sheet>

<style>
	.talk {
		display: flex;
		flex-direction: column;
		gap: 24px;
		width: 100%;
		max-width: 680px;
		margin: 0 auto;
	}
	article {
		display: flex;
		flex-direction: column;
		gap: 10px;
		min-width: 0;
	}
	.ask {
		align-self: flex-end;
		max-width: 86%;
		padding: 10px 15px;
		border-radius: 20px;
		background: light-dark(#e6e6ec, #26262a);
	}
	.again {
		display: flex;
		justify-content: flex-end;
		margin-top: -6px;
	}
	.notice {
		text-align: center;
		color: var(--sec);
		font-size: 0.86em;
	}
	.notice :global(.md) {
		font-size: inherit;
	}
	.examples {
		display: flex;
		flex-direction: column;
		align-items: center;
		gap: 8px;
		margin-top: 10px;
	}
	.center {
		justify-content: center;
	}
	.off,
	.bad {
		overflow-wrap: anywhere;
	}
	.off {
		padding: 12px 16px;
		border-radius: 14px;
		background: var(--fill);
	}
	.bad {
		display: flex;
		gap: 7px;
		color: var(--red);
	}
	:global([data-ui='mac']) .talk {
		max-width: 632px;
	}
	:global([data-ui='mac']) .ask {
		border-radius: 12px;
		background: var(--fill);
	}
</style>
