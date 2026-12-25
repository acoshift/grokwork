<script lang="ts">
	import { path, withQuery } from '#lib/api.ts';
	import { device } from '#lib/device.svelte.ts';
	import { ago, person } from '#lib/format.ts';
	import { param, prPath, setParam } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { ReviewList, ReviewRow } from '#lib/types.ts';
	import { Board, Empty, Page, Pop, State, type Col } from '#lib/ui/index.ts';
	import ProjectPick from './ProjectPick.svelte';
	import PRView from './PRView.svelte';

	let { project = '' }: { project?: string } = $props();
	const show = $derived(param('status') || 'pending');
	const STATES = [
		{ value: 'pending', label: 'Waiting' },
		{ value: 'completed', label: 'Completed' },
		{ value: 'obsolete', label: 'Obsolete' },
		{ value: 'cancelled', label: 'Cancelled' },
		{ value: 'all', label: 'All' }
	];
	const list = new Resource<ReviewList>(() => withQuery('/reviews', { project: project || param('project'), status: show }), { live: ['ship', 'inbox'] });
	const cols: Col<ReviewRow>[] = [
		{ label: 'Pull request', width: 30, text: (r) => `${r.owner}/${r.repo}#${r.number}` },
		{ label: 'State', width: 14, status: true, text: (r) => (r.stale && r.status === 'pending' ? 'head moved' : r.status) },
		{ label: 'PR', width: 10, status: true, text: (r) => r.state },
		{ label: 'Asked by', width: 14, text: (r) => person(r.requesterName, r.requesterId) },
		{ label: 'Note', width: 30, text: (r) => r.note },
		{ label: 'Asked', width: 12, text: (r) => ago(r.createdAt, true) }
	];
	const sel = $derived(param('sel'));
	const [owner, repo, n] = $derived(sel.split('/'));
</script>

{#snippet controls()}
	{#if !project}<ProjectPick />{/if}
	<Pop label="Show" options={STATES} value={show} onpick={(v) => setParam('status', v === 'pending' ? undefined : v)} />
{/snippet}

<Page title="Reviews" {controls} subtitle={project} back={device.phone ? (project ? path('projects', project) : '/more') : undefined} flush sideOpen={!!n} status={list.data ? `${list.data.pending ?? 0} waiting for you` : ' '}>
	{#snippet side()}
		{#if n}{#key sel}<PRView {owner} {repo} {n} pane />{/key}{:else}<Empty icon="reviews" title="No review selected" />{/if}
	{/snippet}
	<State of={list}>
		{#snippet children(data)}
			{const rows = $derived(data.reviews ?? data.items ?? [])}
			{#if rows.length}
				<Board label="Reviews" {rows} {cols} key={(r) => `${r.owner}/${r.repo}/${r.number}/${r.id}`} href={(r) => prPath(r.owner, r.repo, r.number)} selected={sel} onselect={(k) => setParam('sel', k)} />
			{:else}
				<Empty icon="reviews" title={show === 'pending' ? 'No reviews waiting' : 'No reviews'} text={show === 'pending' ? 'When someone asks you for a team review, it shows up here.' : 'Change the filter to see others.'} />
			{/if}
		{/snippet}
	</State>
</Page>
