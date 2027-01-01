<script lang="ts">
	import { path, post, withQuery } from '#lib/api.ts';
	import { ago, label, person } from '#lib/format.ts';
	import { me } from '#lib/me.svelte.ts';
	import { fromServer, prPath, to } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { IssueRow } from '#lib/types.ts';
	import { Btn, Field, FormSheet, Icon, KV, Markdown, Row, Section, State, Status } from '#lib/ui/index.ts';
	import BoundSessions from './BoundSessions.svelte';
	import Comments from './Comments.svelte';
	import Dispatch from './Dispatch.svelte';
	import MessageForm from './MessageForm.svelte';
	import RecordHead from './RecordHead.svelte';
	import { repoSlug } from './repo';
	import { start } from './start';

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
	const send = async (action: string) => {
		await post(at(action), { ...where, body: text.trim() });
		await one.reload();
	};
</script>

<State of={one}>
	{#snippet children(i)}
		{const isOpen = $derived((i.state ?? '').toUpperCase() !== 'CLOSED')}
		<div class="record">
			<div class="stack">
				<RecordHead title={i.title ?? ''} href={pane ? withQuery(at(), { repo: repoSlug(owner, repo) }) : undefined} external={i.url}>
					{#snippet facts()}
						<span class="mono">#{i.number}</span><Status text={i.state} /><Status text={i.workState} />
						{#each i.labels ?? [] as l (l)}<span>{l}</span>{/each}
					{/snippet}
					{#if me.canGitHub(project)}
						<Btn onclick={() => show('comment')}>Comment…</Btn>
						{#if isOpen}<Btn danger onclick={() => show('close')}>Close…</Btn>{/if}
					{/if}
					{#if me.canWrite && ref(i.url)}<Btn onclick={() => (writing = true)}>Send to someone…</Btn><MessageForm bind:open={writing} {project} subject={i.title} about={{ issue: ref(i.url) }} />{/if}
				</RecordHead>
				<div class="record-grid">
					<div class="stack">
						{#if i.body}<Section title="Description" padded foot={i.truncated ? 'The rest is on GitHub.' : undefined}><Markdown text={i.body} {project} repo={inRepo} /></Section>{/if}
						{#if i.tasklist?.length}
							<Section title="Steps ({i.tasklistDone ?? 0} of {i.tasklistTotal ?? i.tasklist.length} done)">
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
						<Dispatch
							{project}
							hits={i.fixHits}
							body={where}
							note="Planning writes a list of steps into the issue and changes no code. With no model picked, it runs on the review model."
							actions={[
								...(me.canStartFix(project) ? [i.plan ? ({ label: 'Implement plan', icon: 'bolt', path: at('implement'), primary: true } as const) : ({ label: 'Fix', icon: 'bolt', path: at('fix'), primary: true } as const)] : []),
								i.tasklist?.length
									? { label: 'Plan again…', icon: 'list', path: at('plan'), fresh: true, confirm: { title: 'Plan this again?', message: 'The steps in the issue are rewritten.', ok: 'Plan again' } }
									: { label: 'Plan', icon: 'list', path: at('plan'), fresh: true }
							]}
						/>
					</div>
					<div class="stack">
						<Section title="Details">
							<KV label="Author" value={person(i.author)} />
							<KV label="Work" value={label(i.workState)} />
							<KV label="Opened" value={ago(i.createdAt)} />
							<KV label="Updated" value={ago(i.updatedAt)} />
						</Section>
						{#if i.linkedPRs?.length}
							<Section title="Pull requests">
								{#each i.linkedPRs as pr (pr.url || pr.number)}
									{const here = $derived(!!pr.owner && !!pr.repo)}
									<Row href={here ? to(prPath(pr.owner, pr.repo, pr.number)) : fromServer(pr.url) || undefined} external={!here} title={pr.title || `#${pr.number}`}>
										{#snippet meta()}<span class="mono">#{pr.number}</span><Status text={pr.isDraft ? 'draft' : pr.state} />{/snippet}
									</Row>
								{/each}
							</Section>
						{/if}
						<BoundSessions sessions={i.sessions} />
					</div>
				</div>
			</div>
		</div>
		<FormSheet title="Comment on #{n}" ok="Comment" note="Posted on GitHub as the server’s GitHub account." disabled={!text.trim()} bind:open={() => form === 'comment', () => (form = undefined)} submit={() => send('comments')}>
			<Field label="Comment" rows={6} bind:value={text} />
		</FormSheet>
		<FormSheet title="Close #{n}" ok="Close issue" note="The comment is posted, then the issue is closed on GitHub." disabled={!text.trim()} bind:open={() => form === 'close', () => (form = undefined)} submit={() => send('close')}>
			<Field label="Why is it closed?" rows={4} bind:value={text} />
		</FormSheet>
	{/snippet}
</State>

<style>
	.step {
		display: flex;
		align-items: center;
		gap: 10px;
		min-height: 44px;
		padding: 8px 14px 8px 16px;
	}
	.step + .step {
		border-top: 0.5px solid var(--line);
	}
	.box {
		display: flex;
		align-items: center;
		justify-content: center;
		flex: none;
		width: 18px;
		height: 18px;
		border-radius: 5px;
		box-shadow: inset 0 0 0 1.5px var(--ter);
	}
	.done {
		background: var(--ink);
		color: var(--onink);
		box-shadow: none;
	}
	:global([data-ui='mac']) .step {
		padding: 7px 0;
		min-height: 34px;
	}
</style>
