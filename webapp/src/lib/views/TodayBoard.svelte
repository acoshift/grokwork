<script lang="ts">
	import { path, post, withQuery } from '#lib/api.ts';
	import { ago, label, person, plural, refName } from '#lib/format.ts';
	import { me } from '#lib/me.svelte.ts';
	import { fromServer, isExternal, param, prPath, sessionPath, to } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import { watchPRs } from '#lib/refs.svelte.ts';
	import { todayWork } from '#lib/slashes.ts';
	import type { ShipRow, TodayBoard, TodayItem } from '#lib/types.ts';
	import { Btn, Empty, Page, Row, Section, State, WorkRow } from '#lib/ui/index.ts';
	import ProjectPick from './ProjectPick.svelte';
	import SessionRows from './SessionRows.svelte';
	import ShipRows from './ShipRows.svelte';
	import { start } from './start';

	const project = $derived(param('project'));
	const today = new Resource<TodayBoard>(() => withQuery('/today', { project }), { live: ['cases', 'ship', 'inbox', 'history', 'dashboard'] });
	watchPRs(() => [...(today.data?.ready ?? []), ...(today.data?.conflicts ?? [])]);

	const prOf = (i: TodayItem) => i.prUrl?.match(/github\.com\/([^/]+)\/([^/]+)\/pull\/(\d+)/);
	function href(i: TodayItem) {
		if (i.caseKey) return to(`/cases/${encodeURIComponent(i.caseKey)}`);
		const pr = prOf(i);
		if (pr && i.kind !== 'decision') return to(prPath(pr[1], pr[2], +pr[3]));
		if (i.sessionId) return to(sessionPath(i.sessionId));
		const u = fromServer(i.url);
		return u && !isExternal(u) ? u : undefined;
	}

	const more = (shown: number, all = 0) => (all > shown ? `Showing ${shown} of ${all}.` : undefined);
	async function merge(r: ShipRow) {
		await post(path('prs', r.ghOwner!, r.ghRepo!, r.number!, 'merge'), { project: r.project });
		await today.reload();
	}
</script>

{#snippet mergeButton(r: ShipRow)}
	{#if me.canMerge(r.project) && !r.mergeJob}<Btn confirm={{ title: `Merge ${refName(r.ghRepo, r.number)}?`, message: r.title, ok: 'Merge' }} done="Added to the merge queue." onclick={() => merge(r)}>Merge</Btn>{/if}
{/snippet}
{#snippet resolveButton(r: ShipRow)}
	{#if me.canStart(r.project) && !r.running && !r.queue}
		<Btn confirm={{ title: `Resolve conflicts in ${refName(r.ghRepo, r.number)}?`, message: 'A new session brings the branch up to date and resolves its conflicts.', ok: 'Resolve' }} onclick={() => start(path('prs', r.ghOwner!, r.ghRepo!, r.number!, 'resolve-conflicts'), { project: r.project })}>Resolve</Btn>
	{/if}
{/snippet}

{#snippet controls()}<ProjectPick />{/snippet}

<Page title="Today" subtitle={project} {controls}>
	<State of={today}>
		{#snippet children(t)}
			{#if !t.waiting?.length && !t.sessions?.length && !t.ready?.length && !t.conflicts?.length && !t.oldPrs}
				<Empty icon="check" title="Nothing is waiting for you" text="Cases, reviews, and questions that need you show up here." />
			{:else}
				{#if t.waiting?.length}
					<Section title="Waiting for you" count={t.waitingMatched || t.waiting.length} foot={more(t.waiting.length, t.waitingMatched)}>
						{#each t.waiting as i, n (n)}
							<WorkRow href={href(i)} title={i.decisionText || i.title || i.prTitle || i.caseKey || (i.prNumber ? `#${i.prNumber}` : label(i.kind))} work={todayWork(i)} where={i.caseKey || (i.prNumber ? refName(prOf(i)?.[2] ?? i.project, i.prNumber) : i.project)} who={person(i.ownerName)} when={ago(i.updatedAt, true)} />
						{/each}
					</Section>
				{/if}
				{#if t.ready?.length || t.oldPrs}
					<Section title="Ready to merge" count={t.readyMatched || (t.ready?.length ?? 0)} foot={more(t.ready?.length ?? 0, t.readyMatched)}>
						<ShipRows rows={t.ready ?? []} action={mergeButton} />
						{#if t.oldPrs}
							<Row href={to(project ? path('projects', project, 'ship') : '/ship', { state: 'old' })} title={plural(t.oldPrs, 'old pull request')} sub="Open, with no commit or run for two weeks. Merge, update, or close them." />
						{/if}
					</Section>
				{/if}
				{#if t.conflicts?.length}
					<Section title="Conflicts" count={t.conflictsMatched || t.conflicts.length} foot={more(t.conflicts.length, t.conflictsMatched)}>
						<ShipRows rows={t.conflicts} action={resolveButton} />
					</Section>
				{/if}
				{#if t.sessions?.length}
					<Section title="Your sessions" count={t.sessionMatched || t.sessions.length} foot={more(t.sessions.length, t.sessionMatched)}>
						<SessionRows sessions={t.sessions} {project} />
					</Section>
				{/if}
			{/if}
		{/snippet}
	</State>
</Page>
