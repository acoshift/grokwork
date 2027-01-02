<script lang="ts">
	import { path, withQuery } from '#lib/api.ts';
	import { device } from '#lib/device.svelte.ts';
	import { ago, label, person } from '#lib/format.ts';
	import { me } from '#lib/me.svelte.ts';
	import { param, prPath, setParam, to } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { Step, Work } from '#lib/slashes.ts';
	import type { ReviewList, ReviewRow } from '#lib/types.ts';
	import { Empty, Menu, Page, Segmented, State, WorkRow, type MenuItem } from '#lib/ui/index.ts';
	import { factsWork } from './facts.ts';
	import { pick } from './pick.ts';
	import PickList from './PickList.svelte';
	import ProjectPick from './ProjectPick.svelte';
	import PRView from './PRView.svelte';

	let { project = '' }: { project?: string } = $props();
	const show = $derived(param('status') || 'pending');
	const STATES = [
		{ value: 'pending', label: 'Waiting' },
		{ value: 'completed', label: 'Done' },
		{ value: 'all', label: 'All' },
		{ value: 'obsolete', label: 'Obsolete' },
		{ value: 'cancelled', label: 'Cancelled' }
	];
	const where = $derived(project || param('project'));
	const list = new Resource<ReviewList>(() => withQuery('/reviews', { project: where, status: show }), { live: ['ship', 'inbox'] });
	const setState = (v: string) => setParam('status', v === 'pending' ? undefined : v);
	const tabs = $derived(STATES.filter((s, i) => i < 3 || s.value === show).map((s) => (s.value === 'pending' && list.data ? { ...s, label: `Waiting ${list.data.pending ?? 0}` } : s)));
	const projects = $derived(!device.mac && !project && (me.who?.projects.length ?? 0) > 1 ? me.who!.projects : []);
	const filters = $derived<MenuItem[]>([
		...STATES.map((s) => ({ label: s.label, checked: show === s.value, onclick: () => setState(s.value) })),
		...(projects.length ? [{ label: 'All projects', checked: !where, gap: true, onclick: () => setParam('project', undefined) }] : []),
		...projects.map((p) => ({ label: p, checked: where === p, onclick: () => setParam('project', p) }))
	]);

	function work(r: ReviewRow): Work {
		const over = /^(merged|closed)$/i.test(r.state ?? '');
		const merged: Step = /^merged$/i.test(r.state ?? '') ? 'done' : '';
		if (r.status !== 'pending') return { steps: ['done', merged, r.status === 'completed' ? 'done' : merged, merged], text: r.status === 'completed' ? 'Done' : label(r.status), tone: 'neutral' };
		// What is asked of the viewer is the status. The rest of the work is in the slashes.
		const text = over ? `${label(r.state)} already` : r.stale ? 'New commits since' : 'Waits for you';
		const all = r.facts && factsWork(r.facts).steps;
		return { steps: ['done', all?.[1] ?? merged, merged || 'wait', all?.[3] ?? merged], text, tone: over ? 'neutral' : 'warning' };
	}
	const id = (r: ReviewRow) => `${r.owner}/${r.repo}/${r.number}/${r.id}`;
	const sel = $derived(param('sel'));
	const [owner, repo, n] = $derived(sel.split('/'));
	const beside = $derived(device.pad || (device.mac && !!n));
</script>

{#snippet controls()}
	<Segmented label="Show" options={tabs} value={show} onpick={setState} />
	{#if device.mac && !project}<ProjectPick />{/if}
{/snippet}

<Page title="Reviews" {controls} subtitle={where || 'What people asked you to read'} back={device.phone ? (project ? path('projects', project) : '/more') : undefined} sideOpen={!!n}>
	{#snippet actions()}<Menu items={filters} icon="filter" label="Filter reviews" />{/snippet}
	{#snippet side()}
		{#if n}{#key sel}<PRView {owner} {repo} {n} pane />{/key}{:else}<Empty title="No review selected" />{/if}
	{/snippet}
	<State of={list}>
		{#snippet children(data)}
			{const rows = $derived(data.reviews ?? data.items ?? [])}
			{#if rows.length}
				<PickList groups={[{ rows }]} key={id} side={beside}>
					{#snippet row(r)}
						<div class={['one', { beside }]}>
							<WorkRow href={to(prPath(r.owner, r.repo, r.number), { project: r.project })} title={r.title || `${r.repo} ${r.number}`} work={work(r)} where={r.title ? `${r.repo} ${r.number}` : r.project === r.repo ? undefined : r.project} who="from {person(r.requesterName, r.requesterId)}" when={ago(r.createdAt, true)} side={beside} selected={sel === id(r)} onclick={(ev) => pick(ev, id(r))} />
							{#if r.note}<p>“{r.note}”</p>{/if}
						</div>
					{/snippet}
				</PickList>
			{:else}
				<Empty title={show === 'pending' ? 'No reviews waiting' : 'No reviews'} text={show === 'pending' ? 'When someone asks you for a team review, it shows up here.' : 'Change the filter to see others.'} />
			{/if}
		{/snippet}
	</State>
</Page>

<style>
	:global(.one) + .one:not(.beside) {
		border-top: 1px solid var(--line);
	}
	.one {
		container-type: inline-size;
	}
	p {
		padding: 0 var(--bleed) 12px 0;
		font-size: var(--sub);
		line-height: 20px;
		color: var(--sec);
		overflow-wrap: anywhere;
	}
	/* Under the title, which comes after the slashes there. */
	@container (min-width: 720px) {
		:global([data-ui='mac']) p {
			padding-left: 60px;
		}
	}
	.beside p {
		padding: 0 14px 10px;
	}
</style>
