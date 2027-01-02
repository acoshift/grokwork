<script lang="ts">
	import { path, post, withQuery } from '#lib/api.ts';
	import { device } from '#lib/device.svelte.ts';
	import { ago, label, person, plural } from '#lib/format.ts';
	import { me } from '#lib/me.svelte.ts';
	import { fromServer, isExternal, param, prPath, sessionPath, to } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import { watchPRs } from '#lib/refs.svelte.ts';
	import type { ShipRow, TodayBoard, TodayItem } from '#lib/types.ts';
	import { Btn, Empty, Page, Row, Section, State, Status } from '#lib/ui/index.ts';
	import ProjectPick from './ProjectPick.svelte';
	import SessionRows from './SessionRows.svelte';
	import { start } from './start';
	import { needWords } from './need.ts';

	const project = $derived(param('project'));
	const today = new Resource<TodayBoard>(() => withQuery('/today', { project }), { live: ['cases', 'ship', 'inbox', 'history', 'dashboard'] });
	watchPRs(() => [...(today.data?.ready ?? []), ...(today.data?.conflicts ?? [])]);

	function href(i: TodayItem) {
		if (i.caseKey) return to(`/cases/${encodeURIComponent(i.caseKey)}`);
		const pr = i.prUrl?.match(/github\.com\/([^/]+)\/([^/]+)\/pull\/(\d+)/);
		if (pr && i.kind !== 'decision') return to(prPath(pr[1], pr[2], +pr[3]));
		if (i.sessionId) return to(sessionPath(i.sessionId));
		const u = fromServer(i.url);
		return u && !isExternal(u) ? u : undefined;
	}

	async function merge(r: ShipRow) {
		await post(path('prs', r.ghOwner!, r.ghRepo!, r.number!, 'merge'), { project: r.project });
		await today.reload();
	}
</script>

{#snippet controls()}<ProjectPick />{/snippet}

<Page title="Today" subtitle={project} {controls}>
	<State of={today}>
		{#snippet children(t)}
			{#if !t.waiting?.length && !t.sessions?.length && !t.ready?.length && !t.conflicts?.length && !t.oldPrs}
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
				{#if t.ready?.length || t.oldPrs}
					<Section title="Ready to merge" foot={(t.readyMatched ?? 0) > (t.ready?.length ?? 0) ? `Showing ${t.ready?.length ?? 0} of ${t.readyMatched}.` : undefined}>
						{#each t.ready ?? [] as r (`${r.project}/${r.ghOwner}/${r.ghRepo}/${r.number}`)}
							<!-- On a phone, only the pull request page has it. -->
							{#snippet button()}
								<Btn confirm={{ title: `Merge ${r.ghRepo}#${r.number}?`, message: r.title, ok: 'Merge' }} done="Added to the merge queue." onclick={() => merge(r)}>Merge</Btn>
							{/snippet}
							<Row href={to(prPath(r.ghOwner!, r.ghRepo!, r.number!), { project: r.project })} title={r.title || r.goal || `#${r.number}`} sub={r.mergeJob?.phase ?? r.quickReview?.summary} end={!device.phone && me.canMerge(r.project) && !r.mergeJob ? button : undefined}>
								{#snippet meta()}
									<span class="mono">{r.ghRepo}#{r.number}</span>
									<Status text={r.checks} />
									{const need = $derived(needWords(r.quickReview?.need))}
									{#if need}<Status text={need.short} as={need.tone} />{/if}
									{#if r.quickReview?.running}<Status text="Quick review running" />
									{:else if r.quickReview}<Status text={r.quickReview.findings ? plural(r.quickReview.findings, 'finding') : 'No findings'} as={r.quickReview.high ? 'bad' : r.quickReview.findings ? 'warning' : 'good'} />{/if}
									{#if r.deepReview?.running}<Status text="Deep review running" />
									{:else if r.quickReview?.deep && !need}<Status text="Deep review suggested" as="warning" />{/if}
									{#if r.mergeState === 'BEHIND'}<Status text="behind" />{/if}
									{#if !project && r.project && r.project !== r.ghRepo}<span>{r.project}</span>{/if}
									<span>{r.ownerName || r.ownerId ? person(r.ownerName, r.ownerId) : ''}</span>
									<span>{ago(r.createdAt)}</span>
								{/snippet}
							</Row>
						{/each}
						{#if t.oldPrs}
							<Row href={to(project ? path('projects', project, 'ship') : '/ship', { state: 'old' })} title={plural(t.oldPrs, 'old pull request')} sub="Open, with no commit or run for two weeks. Merge, update, or close them." />
						{/if}
					</Section>
				{/if}
				{#if t.conflicts?.length}
					<Section title="Conflicts" foot={(t.conflictsMatched ?? 0) > t.conflicts.length ? `Showing ${t.conflicts.length} of ${t.conflictsMatched}.` : undefined}>
						{#each t.conflicts as r (`${r.project}/${r.ghOwner}/${r.ghRepo}/${r.number}`)}
							{#snippet button()}
								<Btn confirm={{ title: `Resolve conflicts in ${r.ghRepo}#${r.number}?`, message: 'A new session brings the branch up to date and resolves its conflicts.', ok: 'Resolve' }} onclick={() => start(path('prs', r.ghOwner!, r.ghRepo!, r.number!, 'resolve-conflicts'), { project: r.project })}>Resolve</Btn>
							{/snippet}
							<Row href={to(prPath(r.ghOwner!, r.ghRepo!, r.number!), { project: r.project })} title={r.title || r.goal || `#${r.number}`} end={me.canStart(r.project) && !r.running && !r.queue ? button : undefined}>
								{#snippet meta()}
									<span class="mono">{r.ghRepo}#{r.number}</span>
									{#if r.running || r.queue}<Status text="running" />{/if}
									{#if !project && r.project && r.project !== r.ghRepo}<span>{r.project}</span>{/if}
									<span>{r.ownerName || r.ownerId ? person(r.ownerName, r.ownerId) : ''}</span>
									<span>{ago(r.createdAt)}</span>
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
