<script lang="ts">
	import { path, post, withQuery } from '#lib/api.ts';
	import { ago, person, refName } from '#lib/format.ts';
	import { me } from '#lib/me.svelte.ts';
	import { fromServer, prPath, to } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { IssueRow } from '#lib/types.ts';
	import { Btn, Field, FormSheet, Icon, KV, Markdown, Menu, Page, Row, Section, Sheet, State, Status, type MenuItem } from '#lib/ui/index.ts';
	import BoundSessions from './BoundSessions.svelte';
	import Comments from './Comments.svelte';
	import Dispatch, { type Action } from './Dispatch.svelte';
	import { issueState } from './issue.ts';
	import MessageForm from './MessageForm.svelte';
	import RecordHead from './RecordHead.svelte';
	import { repoSlug } from './repo';
	import { start } from './start';

	// On its own page it draws the page too, and in a pane only what is in it.
	let { project, n, owner, repo, pane }: { project: string; n: string; owner?: string; repo?: string; pane?: boolean } = $props();
	const at = (...rest: string[]) => path('projects', project, 'issues', n, ...rest);
	const where = $derived(owner && repo ? { owner, repo } : {});
	const one = new Resource<IssueRow>(() => withQuery(at(), where), { live: ['ship', 'history'] });

	let writing = $state(false);
	const ref = (url = '') => url.replace(/^https:\/\/github\.com\/([^/]+\/[^/]+)\/issues\/(\d+).*$|.*/, (_, r, n) => (r ? `${r}#${n}` : ''));
	const inRepo = $derived(ref(one.data?.url).split('#')[0]);
	let form = $state<'comment' | 'close'>();
	let text = $state('');
	function show(f: 'comment' | 'close') {
		text = '';
		form = f;
	}
	let starting = $state<'fix' | 'plan'>();
	const isOpen = $derived((one.data?.state ?? '').toUpperCase() !== 'CLOSED');
	const work = $derived.by((): { fix?: Action; plan: Action[] } => {
		const i = one.data;
		return {
			fix: !me.canStartFix(project) ? undefined : i?.plan ? { label: 'Implement plan', icon: 'bolt', path: at('implement'), primary: true } : { label: 'Start', icon: 'bolt', path: at('fix'), primary: true },
			plan: [
				i?.tasklist?.length
					? { label: 'Plan again…', icon: 'list', path: at('plan'), primary: true, fresh: true, confirm: { title: 'Plan this again?', message: 'The steps in the issue are rewritten.', ok: 'Plan again' } }
					: { label: 'Start', icon: 'list', path: at('plan'), primary: true, fresh: true }
			]
		};
	});
	const menu = $derived.by((): MenuItem[] => {
		const i = one.data;
		if (!i) return [];
		return [
			...(i.url ? [{ label: 'Open on GitHub', icon: 'external', href: i.url } as const] : []),
			...(me.canWrite && ref(i.url) ? [{ label: 'Send to someone…', icon: 'inbox', onclick: () => (writing = true) } as const] : []),
			...(me.canGitHub(project) ? [{ label: 'Comment…', icon: 'pencil', gap: true, onclick: () => show('comment') } as const] : []),
			...(me.canGitHub(project) && isOpen ? [{ label: 'Close issue…', icon: 'close', danger: true, gap: true, onclick: () => show('close') } as const] : [])
		];
	});
	const send = async (action: string) => {
		await post(at(action), { ...where, body: text.trim() });
		await one.reload();
	};
</script>

{#snippet mainFor(i: IssueRow)}
	{#if work.fix}<Btn primary onclick={() => (starting = 'fix')}>{i.plan ? 'Implement plan' : 'Fix it'}</Btn>{/if}
	{#if me.canStart(project)}<Btn primary={!work.fix} onclick={() => (starting = 'plan')}>{i.tasklist?.length ? 'Plan again' : 'Plan'}</Btn>{/if}
{/snippet}

{#snippet main()}{#if one.data}{@render mainFor(one.data)}{/if}{/snippet}

{#snippet body()}
<State of={one}>
	{#snippet children(i)}
		<div class="record">
			<div class="stack">
				<RecordHead title={i.title ?? ''} href={pane ? withQuery(at(), { repo: repoSlug(owner, repo) }) : undefined}>
					{#snippet facts()}
						{const now = $derived(issueState(i))}
						{#if pane}<span>#{i.number}</span>{/if}
						<Status text={now.text} as={now.tone} />
						{#if i.author}<span>{person(i.author)}</span>{/if}
						{#if i.createdAt}<span>{ago(i.createdAt, true)}</span>{/if}
						{#each i.labels ?? [] as l (l)}<span>{l}</span>{/each}
					{/snippet}
					{#if pane}{@render mainFor(i)}<Menu items={menu} label="Issue actions" />{/if}
				</RecordHead>
				<div class="record-grid">
					<div class="stack">
						{#if i.body}<Section title="Description" padded foot={i.truncated ? 'The rest is on GitHub.' : undefined}><Markdown text={i.body} {project} repo={inRepo} /></Section>{/if}
						{#if i.tasklist?.length}
							<Section title="Steps" foot="{i.tasklistDone ?? 0} of {i.tasklistTotal ?? i.tasklist.length} done.">
								{#each i.tasklist as t, x (x)}
									<div class="step row">
										<span class={['box', { done: t.checked }]}>{#if t.checked}<Icon name="check" size={13} weight={3} /><span class="sr">Done</span>{/if}</span>
										<div class="grow"><Markdown text={t.text} {project} repo={inRepo} /></div>
										{#if t.sessionUrl || t.threadId}<Btn plain href={fromServer(t.sessionUrl) || to(path('sessions', t.threadId!))}>Session</Btn>
										{:else if !t.checked && isOpen && me.canStartFix(project)}<Btn onclick={() => start(at('items', 'start'), { ...where, item: t.rawLine || t.text })}>Start</Btn>{/if}
									</div>
								{/each}
							</Section>
						{/if}
						<Comments comments={i.comments} {project} repo={inRepo} />
					</div>
					<div class="stack">
						<Section title="Details">
							<KV label="Author" value={person(i.author)} />
							<KV label="Opened" value={ago(i.createdAt, true)} />
							<KV label="Updated" value={ago(i.updatedAt, true)} />
						</Section>
						{#if i.linkedPRs?.length}
							<Section title="Pull requests">
								{#each i.linkedPRs as pr (pr.url || pr.number)}
									{const here = $derived(!!pr.owner && !!pr.repo)}
									<Row href={here ? to(prPath(pr.owner, pr.repo, pr.number)) : fromServer(pr.url) || undefined} external={!here} title={pr.title || `#${pr.number}`}>
										{#snippet meta()}<Status text={pr.isDraft ? 'draft' : pr.state} as="neutral" /><span>{refName(pr.repo, pr.number)}</span>{/snippet}
									</Row>
								{/each}
							</Section>
						{/if}
						<BoundSessions sessions={i.sessions} />
					</div>
				</div>
			</div>
		</div>
		<FormSheet title="Comment on issue #{n}" ok="Comment" note="Posted on GitHub as the server’s GitHub account." disabled={!text.trim()} bind:open={() => form === 'comment', () => (form = undefined)} submit={() => send('comments')}>
			<Field label="Comment" rows={6} bind:value={text} />
		</FormSheet>
		<FormSheet title="Close issue #{n}" ok="Close issue" note="The comment is posted, then the issue is closed on GitHub." disabled={!text.trim()} bind:open={() => form === 'close', () => (form = undefined)} submit={() => send('close')}>
			<Field label="Why is it closed?" rows={4} bind:value={text} />
		</FormSheet>
		<Sheet title={starting === 'plan' ? 'Plan this issue' : 'Fix this issue'} bind:open={() => !!starting, () => (starting = undefined)}>
			<Dispatch
				{project}
				heading=""
				hits={starting === 'plan' ? [] : i.fixHits}
				body={where}
				note={starting === 'plan' ? 'It writes a list of steps into the issue and changes no code. With no model picked, it runs on the review model.' : undefined}
				actions={starting === 'plan' ? work.plan : work.fix ? [work.fix] : []}
			/>
		</Sheet>
	{/snippet}
</State>
{/snippet}

{#if pane}{@render body()}
{:else}
	{const ref = $derived(refName(inRepo.split('/')[1] || project, n))}
	<Page title={one.data?.title || ref} subtitle={ref} inline late back={path('projects', project, 'issues')} main={one.data && (work.fix || me.canStart(project)) ? main : undefined}>
		{#snippet actions()}<Menu items={menu} label="Issue actions" />{/snippet}
		{@render body()}
	</Page>
{/if}
{#if me.canWrite && one.data && ref(one.data.url)}<MessageForm bind:open={writing} {project} subject={one.data.title} about={{ issue: ref(one.data.url) }} />{/if}

<style>
	.step {
		display: flex;
		align-items: center;
		gap: 14px;
		min-height: 46px;
		padding: 8px var(--bleed) 8px 0;
	}
	.step + .step {
		border-top: 1px solid var(--line);
	}
	.box {
		display: flex;
		align-items: center;
		justify-content: center;
		flex: none;
		width: 18px;
		height: 18px;
		border-radius: 5px;
		box-shadow: inset 0 0 0 1.5px var(--off);
	}
	.done {
		background: var(--ink);
		color: var(--inv);
		box-shadow: none;
	}
	:global([data-ui='mac']) .step {
		min-height: 40px;
	}
</style>
