<script lang="ts">
	import { path, post, withQuery } from '#lib/api.ts';
	import { ago, exact, refName } from '#lib/format.ts';
	import { me } from '#lib/me.svelte.ts';
	import { sessionPath, to } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import { factsWork } from '#lib/slashes.ts';
	import type { ErrorRow } from '#lib/types.ts';
	import { Btn, KV, Menu, Page, Row, Section, State, Status, WorkRow } from '#lib/ui/index.ts';
	import BoundSessions from './BoundSessions.svelte';
	import Dispatch from './Dispatch.svelte';
	import RecordHead from './RecordHead.svelte';
	import { start } from './start';

	let { project, src, id, location = '', name = '', pane }: { project: string; src: string; id: string; location?: string; name?: string; pane?: boolean } = $props();
	const at = $derived(path('projects', project, 'errors', src, id));
	const where = $derived({ location, name });
	const one = new Resource<ErrorRow>(() => withQuery(at, where), { live: ['history'] });
	const may = $derived(me.canStartFix(project));
	// The session that found the cause goes on, unless it is gone or closed. Then it is the
	// first of the others: with several of them, the server does not choose.
	const fix = (e: ErrorRow) => start(at + '/fix', { ...where, threadId: (e.fixHits?.find((h) => h.sessionId === e.watch?.sessionId) ?? e.fixHits?.[0])?.sessionId });
	async function resolve(status: string) {
		await post(at + '/resolve', { status, ...where });
		await one.reload();
	}
	type Deploy = NonNullable<NonNullable<ErrorRow['watch']>['deploy']>;
	const runPage = (d: Deploy) => (d.repo ? withQuery(path('projects', project, 'actions', d.runId), { repo: d.repo }) : (d.url ?? path('projects', project, 'deploys', d.runId)));
	const title = $derived(one.data?.title || one.data?.name || id);
	const times = (n: number) => (n === 1 ? 'once' : `${n.toLocaleString('en')} times`);
</script>

{#snippet buttons(e: ErrorRow)}
	{const resolved = $derived(e.status === 'resolved')}
	{#if !resolved}<Btn primary onclick={() => fix(e)}>Fix it</Btn>{/if}
	<Btn
		primary={resolved}
		confirm={resolved ? { title: 'Reopen this error?', message: 'It is marked open where it was reported.', ok: 'Reopen' } : { title: 'Mark this error as resolved?', message: 'It is marked resolved where it was reported.', ok: 'Resolve' }}
		onclick={() => resolve(resolved ? 'open' : 'resolved')}>{resolved ? 'Reopen…' : 'Resolve…'}</Btn
	>
{/snippet}

{#snippet body()}
	<State of={one}>
		{#snippet children(e)}
			<div class="record">
				<div class="stack">
					<RecordHead {title} href={pane ? withQuery(at, where) : undefined} external={pane ? e.url : undefined} externalLabel="Console">
						{#snippet facts()}<Status text={e.status} as={e.status === 'resolved' ? 'good' : 'neutral'} /><span>{e.resource}</span>{#if e.count}<span class="nums">{times(e.count)}</span>{/if}{#if e.lastSeen}<span title={exact(e.lastSeen)}>last seen {ago(e.lastSeen, true)}</span>{/if}{/snippet}
						{#if pane && may}{@render buttons(e)}{/if}
					</RecordHead>
					<div class="record-grid">
						<div class="stack">
							{#if e.watch}
								{const w = $derived(e.watch)}
								<!-- An agent wrote the cause from an error's text, so it is plain text. -->
								<Section title="Probable cause" foot={w.cause ? 'From an investigation that nobody checked. It can be wrong.' : undefined}>
									{#snippet actions()}{#if w.sessionId}<Btn href={to(sessionPath(w.sessionId))}>Open session</Btn>{/if}{/snippet}
									<p class="cause">{w.cause || (w.running ? 'An investigation is running.' : w.note ? `Not known: ${w.note}` : 'Nobody looked at it yet.')}</p>
								</Section>
								{#if w.deploy}
									<div class="rows"><Section title="It started after this deploy" foot={w.deploy.prs.length ? undefined : 'No new pull requests are known in it.'}>
										<Row title={[w.deploy.service, w.deploy.env].filter(Boolean).join(' to ') || 'Deploy'} href={runPage(w.deploy)} external={!!w.deploy.url && !w.deploy.repo}>
											{#snippet meta()}{#if w.deploy?.workflow}<span>{w.deploy.workflow} on GitHub Actions</span>{/if}<span class="mono">{w.deploy?.shortSha}</span><span title={exact(w.deploy?.endedAt)}>{ago(w.deploy?.endedAt, true)}</span>{/snippet}
										</Row>
										{#each w.deploy.prs as pr (`${pr.owner}/${pr.repo}#${pr.number}`)}
											<WorkRow title={pr.title || refName(pr.repo, pr.number)} work={pr.facts && factsWork(pr.facts)} where={pr.title ? refName(pr.repo, pr.number) : 'New in it'} href={withQuery(path('prs', pr.owner, pr.repo, pr.number), { project })} />
										{/each}
									</Section></div>
								{/if}
							{/if}
							{#if e.sample}<Section title="Sample"><pre class="log">{e.sample}</pre></Section>{/if}
							{#if e.recent?.length}
								<Section title="Recent events">
									{#each e.recent as r, i (i)}<Row title={r.message || r.culprit} mono>{#snippet meta()}{#if r.message}<span>{r.culprit}</span>{/if}<span>{r.extra}</span><span title={exact(r.timestamp)}>{ago(r.timestamp, true)}</span>{/snippet}</Row>{/each}
								</Section>
							{/if}
							<Dispatch
								{project}
								hits={e.fixHits}
								note={e.investigateNote}
								body={where}
								actions={[
									{ label: 'Investigate', icon: 'search', path: at + '/investigate' },
									...(may ? [{ label: 'Fix', icon: 'bolt', path: at + '/fix', primary: true } as const] : [])
								]}
							/>
						</div>
						<div class="stack">
							<Section title="Details">
								{#if e.watch}<KV label="Found" value={exact(e.watch.foundAt)} />{/if}
								<KV label="Last seen" value={exact(e.lastSeen)} />
								<KV label="Where" value={e.culprit} mono />
								<KV label="Location" value={e.location} />
								<KV label="Resource" value={e.resource} />
							</Section>
							<BoundSessions sessions={e.sessions} />
						</div>
					</div>
				</div>
			</div>
		{/snippet}
	</State>
{/snippet}

{#if pane}{@render body()}
{:else}
	{#snippet actions()}{#if one.data?.url?.startsWith('https://')}<Menu items={[{ label: 'Open in the console', icon: 'external', href: one.data.url }]} />{/if}{/snippet}
	{#snippet main()}{#if one.data}{@render buttons(one.data)}{/if}{/snippet}
	<Page {title} subtitle={project} inline late back={path('projects', project, 'errors')} {actions} main={one.data && may ? main : undefined}>{@render body()}</Page>
{/if}

<style>
	pre {
		max-height: 60dvh;
		margin: 6px var(--bleed) 0 0;
		overflow: auto;
	}
	.cause {
		padding-right: var(--bleed);
		overflow-wrap: anywhere;
	}
	/* Two lines for a pull request: in one, this column cuts its number off. */
	.rows {
		max-width: 719px;
		container-type: inline-size;
	}
</style>
