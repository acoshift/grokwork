<script lang="ts">
	import { withQuery } from '#lib/api.ts';
	import { ago, label } from '#lib/format.ts';
	import { fromServer, isExternal, param, prPath, sessionPath, to } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { TodayBoard, TodayItem } from '#lib/types.ts';
	import { Empty, Page, Row, Section, State, Status } from '#lib/ui/index.ts';
	import ProjectPick from './ProjectPick.svelte';
	import SessionRows from './SessionRows.svelte';

	const project = $derived(param('project'));
	const today = new Resource<TodayBoard>(() => withQuery('/today', { project }), { live: ['cases', 'ship', 'inbox', 'history', 'dashboard'] });

	function href(i: TodayItem) {
		if (i.caseKey) return to(`/cases/${encodeURIComponent(i.caseKey)}`);
		const pr = i.prUrl?.match(/github\.com\/([^/]+)\/([^/]+)\/pull\/(\d+)/);
		if (pr && i.kind !== 'decision') return to(prPath(pr[1], pr[2], +pr[3]));
		if (i.sessionId) return to(sessionPath(i.sessionId));
		const u = fromServer(i.url);
		return u && !isExternal(u) ? u : undefined;
	}
</script>

{#snippet controls()}<ProjectPick />{/snippet}

<Page title="Today" subtitle={project} {controls}>
	<State of={today}>
		{#snippet children(t)}
			{#if !t.waiting?.length && !t.sessions?.length}
				<Empty icon="check" title="Nothing is waiting for you" text="Cases, reviews, and questions that need you show up here." />
			{:else}
				{#if t.waiting?.length}
					<Section title="Waiting for you" foot={(t.waitingMatched ?? 0) > t.waiting.length ? `Showing ${t.waiting.length} of ${t.waitingMatched}.` : undefined}>
						{#each t.waiting as i, n (n)}
							<Row href={href(i)} title={i.title || i.caseKey || (i.prNumber ? `#${i.prNumber}` : label(i.kind))} sub={i.decisionText}>
								{#snippet meta()}
									{#each i.reasons ?? [] as r (r)}<Status text={r} />{/each}
									{#if i.caseKey}<span class="mono">{i.caseKey}</span>{/if}
									{#if !project}<span>{i.project}</span>{/if}
									<span>{ago(i.updatedAt)}</span>
								{/snippet}
							</Row>
						{/each}
					</Section>
				{/if}
				{#if t.sessions?.length}
					<Section title="Your sessions" foot={(t.sessionMatched ?? 0) > t.sessions.length ? `Showing ${t.sessions.length} of ${t.sessionMatched}.` : undefined}>
						<SessionRows sessions={t.sessions} {project} />
					</Section>
				{/if}
			{/if}
		{/snippet}
	</State>
</Page>
