<script lang="ts">
	import { path, withQuery } from '#lib/api.ts';
	import { device } from '#lib/device.svelte.ts';
	import { ago, person } from '#lib/format.ts';
	import { param, prPath, setParam } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { ReviewList, ReviewRow } from '#lib/types.ts';
	import { Board, Empty, Page, State, type Col } from '#lib/ui/index.ts';
	import PRView from './PRView.svelte';

	let { project = '' }: { project?: string } = $props();
	const list = new Resource<ReviewList>(() => withQuery('/reviews', { project }), { live: ['ship', 'inbox'] });
	const cols: Col<ReviewRow>[] = [
		{ label: 'Pull request', width: 30, text: (r) => `${r.owner}/${r.repo}#${r.number}` },
		{ label: 'State', width: 14, status: true, text: (r) => (r.stale ? 'head moved' : r.status || r.state) },
		{ label: 'Asked by', width: 14, text: (r) => person(r.requesterName, r.requesterId) },
		{ label: 'Note', width: 30, text: (r) => r.note },
		{ label: 'Asked', width: 12, text: (r) => ago(r.createdAt, true) }
	];
	const sel = $derived(param('sel'));
	const [owner, repo, n] = $derived(sel.split('/'));
</script>

<Page title="Reviews" subtitle={project} back={device.phone ? (project ? path('projects', project) : '/more') : undefined} flush sideOpen={!!n} status={list.data ? `${list.data.pending ?? 0} waiting for you` : ' '}>
	{#snippet side()}
		{#if n}{#key sel}<PRView {owner} {repo} {n} pane />{/key}{:else}<Empty icon="reviews" title="No review selected" />{/if}
	{/snippet}
	<State of={list}>
		{#snippet children(data)}
			{const rows = $derived(data.reviews ?? data.items ?? [])}
			{#if rows.length}
				<Board label="Reviews" {rows} {cols} key={(r) => `${r.owner}/${r.repo}/${r.number}`} href={(r) => prPath(r.owner, r.repo, r.number)} selected={sel} onselect={(k) => setParam('sel', k)} />
			{:else}
				<Empty icon="reviews" title="No reviews waiting" text="When someone asks you for a team review, it shows up here." />
			{/if}
		{/snippet}
	</State>
</Page>
