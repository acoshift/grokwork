<script lang="ts">
	import { path, post, withQuery } from '#lib/api.ts';
	import { ago, exact } from '#lib/format.ts';
	import { me } from '#lib/me.svelte.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { ErrorRow } from '#lib/types.ts';
	import { Btn, KV, Row, Section, State, Status } from '#lib/ui/index.ts';
	import BoundSessions from './BoundSessions.svelte';
	import Dispatch from './Dispatch.svelte';
	import RecordHead from './RecordHead.svelte';

	let { project, src, id, location = '', name = '', pane }: { project: string; src: string; id: string; location?: string; name?: string; pane?: boolean } = $props();
	const at = $derived(path('projects', project, 'errors', src, id));
	const where = $derived({ location, name });
	const one = new Resource<ErrorRow>(() => withQuery(at, where), { live: ['history'] });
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
