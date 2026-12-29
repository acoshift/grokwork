<script lang="ts">
	import { path, post, withQuery } from '#lib/api.ts';
	import { ago, exact } from '#lib/format.ts';
	import { me } from '#lib/me.svelte.ts';
	import { sessionPath, to } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { ErrorRow } from '#lib/types.ts';
	import { Btn, KV, Row, Section, State, Status } from '#lib/ui/index.ts';
	import BoundSessions from './BoundSessions.svelte';
	import Dispatch from './Dispatch.svelte';
	import RecordHead from './RecordHead.svelte';
	import { start } from './start';

	let { project, src, id, location = '', name = '', pane }: { project: string; src: string; id: string; location?: string; name?: string; pane?: boolean } = $props();
	const at = $derived(path('projects', project, 'errors', src, id));
	const where = $derived({ location, name });
	const one = new Resource<ErrorRow>(() => withQuery(at, where), { live: ['history'] });
	// The session that found the cause goes on, unless it is gone or closed.
	const fix = (sessionId?: string) => start(at + '/fix', { ...where, threadId: one.data?.fixHits?.some((h) => h.sessionId === sessionId) ? sessionId : undefined });
	async function resolve(status: string) {
		await post(at + '/resolve', { status, ...where });
		await one.reload();
	}
</script>

<State of={one}>
	{#snippet children(e)}
		{const resolved = $derived(e.status === 'resolved')}
		<div class="record">
			<div class="stack">
				<RecordHead title={e.title || e.name || id} href={pane ? withQuery(at, where) : undefined} external={e.url} externalLabel="Console">
					{#snippet facts()}<Status text={e.status} />{#if e.count}<span class="nums">{e.count.toLocaleString('en')} times</span>{/if}<span title={exact(e.lastSeen)}>{ago(e.lastSeen)}</span>{/snippet}
					{#if me.canStartFix(project)}<Btn
							icon={resolved ? undefined : 'check'}
							confirm={resolved ? { title: 'Reopen this error?', message: 'It is marked open where it was reported.', ok: 'Reopen' } : { title: 'Mark this error as resolved?', message: 'It is marked resolved where it was reported.', ok: 'Resolve' }}
							onclick={() => resolve(resolved ? 'open' : 'resolved')}>{resolved ? 'Reopen…' : 'Resolve…'}</Btn>{/if}
				</RecordHead>
				<div class="record-grid">
					<div class="stack">
						{#if e.watch}
							{const w = $derived(e.watch)}
							<!-- An agent wrote the cause from an error's text, so it is plain text. -->
							<Section title="Cause" foot={w.cause ? 'Found by an investigation that nobody checked. It can be wrong.' : undefined}>
								{#snippet actions()}
									{#if w.sessionId}<Btn href={to(sessionPath(w.sessionId))}>Open session</Btn>{/if}
									{#if w.cause && !resolved && me.canStartFix(project)}<Btn icon="bolt" onclick={() => fix(w.sessionId)}>Fix</Btn>{/if}
								{/snippet}
								<Row title={w.cause || (w.running ? 'An investigation is running' : w.note ? `Not known: ${w.note}` : 'Not looked at yet')}>
									{#snippet meta()}<span title={exact(w.foundAt)}>New {ago(w.foundAt)}</span>{/snippet}
								</Row>
								{#if w.deploy}
									<Row
										title="First seen after a deploy{w.deploy.env ? ` to ${w.deploy.env}` : ''}"
										sub={w.deploy.prs.length ? undefined : 'No new pull requests are known in it.'}
										href={path('projects', project, 'deploys', w.deploy.runId)}
									>
										{#snippet meta()}{#if w.deploy?.service}<span>{w.deploy.service}</span>{/if}<span class="mono">{w.deploy?.shortSha}</span><span title={exact(w.deploy?.endedAt)}>{ago(w.deploy?.endedAt)}</span>{/snippet}
									</Row>
									{#each w.deploy.prs as pr (`${pr.owner}/${pr.repo}#${pr.number}`)}
										<Row title="{pr.owner}/{pr.repo}#{pr.number}" sub="New in that deploy" href={withQuery(path('prs', pr.owner, pr.repo, pr.number), { project })} />
									{/each}
								{/if}
							</Section>
						{/if}
						{#if e.sample}<Section title="Sample"><pre>{e.sample}</pre></Section>{/if}
						{#if e.recent?.length}
							<Section title="Recent events">
								{#each e.recent as r, i (i)}<Row title={r.message || r.culprit} sub={[r.message ? r.culprit : '', r.extra].filter(Boolean).join(', ')} mono>{#snippet meta()}<span title={exact(r.timestamp)}>{ago(r.timestamp)}</span>{/snippet}</Row>{/each}
							</Section>
						{/if}
						<Dispatch
							{project}
							hits={e.fixHits}
							note={e.investigateNote}
							body={where}
							actions={[
								{ label: 'Investigate', icon: 'search', path: at + '/investigate' },
								...(me.canStartFix(project) ? [{ label: 'Fix', icon: 'bolt', path: at + '/fix', primary: true } as const] : [])
							]}
						/>
					</div>
					<div class="stack">
						<Section title="Details">
							<KV label="Where" value={e.culprit} mono />
							<KV label="Location" value={e.location} />
							<KV label="Resource" value={e.resource} />
							<KV label="Last seen" value={exact(e.lastSeen)} />
						</Section>
						<BoundSessions sessions={e.sessions} />
					</div>
				</div>
			</div>
		</div>
	{/snippet}
</State>

<style>
	pre {
		max-height: 60dvh;
		padding: 14px 16px;
		overflow: auto;
		font-family: var(--mono);
		font-size: 12px;
		line-height: 18px;
	}
	:global([data-ui='mac']) pre {
		padding: 12px 0;
	}
</style>
