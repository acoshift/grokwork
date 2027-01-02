<script lang="ts">
	import { withQuery } from '#lib/api.ts';
	import { device } from '#lib/device.svelte.ts';
	import { ago, label, person, refName, title } from '#lib/format.ts';
	import { me } from '#lib/me.svelte.ts';
	import { param, sessionPath, setParam, to } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import { leadPR, sessionWork } from '#lib/slashes.ts';
	import type { SessionList, SessionRow } from '#lib/types.ts';
	import { Act, Btn, Empty, Menu, Page, Search, State, WorkRow, type MenuItem } from '#lib/ui/index.ts';

	let { project = '', selected = '' }: { project?: string; selected?: string } = $props();

	const STATES = [
		['active', 'Active'],
		['running', 'Running'],
		['open', 'Open'],
		['in_progress', 'In progress'],
		['blocked', 'Blocked'],
		['needs_review', 'Needs review'],
		['done', 'Done'],
		['abandoned', 'Abandoned'],
		['closed', 'Case closed'],
		['all', 'All']
	];
	const picked = $derived(project || param('project'));
	const show = $derived(param('state') || 'active');
	const mine = $derived(param('mine') === '1' || param('owner') === 'mine');
	const q = $derived(param('q'));
	let limit = $state(100);
	const list = new Resource<SessionList>(() => withQuery('/sessions', { project: picked, state: show, mine, q, limit }), {
		live: ['dashboard', 'history', 'ship'],
	});
	async function anyone() {
		await setParam('owner', undefined);
		await setParam('mine', undefined);
	}
	const projects = $derived(!project && (me.who?.projects.length ?? 0) > 1 ? me.who!.projects : []);
	const filters = $derived<MenuItem[]>([
		{ label: 'Anyone’s', checked: !mine, onclick: anyone },
		{ label: 'Mine', checked: mine, onclick: () => setParam('mine', '1') },
		...STATES.map(([v, name], i) => ({ label: name, checked: show === v, gap: i === 0, onclick: () => setParam('state', v === 'active' ? undefined : v) })),
		...(projects.length ? [{ label: 'All projects', checked: !picked, gap: true, onclick: () => setParam('project', undefined) }] : []),
		...projects.map((p) => ({ label: p, checked: picked === p, onclick: () => setParam('project', p) }))
	]);
	const total = $derived(list.data ? (list.data.total ?? list.data.sessions.length) : undefined);
	const subtitle = $derived([picked, `${total ?? ''} ${show === 'all' ? (total === 1 ? 'session' : 'sessions') : (STATES.find((s) => s[0] === show)?.[1].toLowerCase() ?? '')}`.trim(), mine ? 'only yours' : ''].filter(Boolean).join(', '));

	function where(s: SessionRow) {
		const pr = leadPR(s.prs);
		return s.caseKey || (pr?.number ? refName(pr.repo || s.project, pr.number) : picked ? '' : s.project);
	}

	// Filters travel with the link so the list beside the session stays the same.
	const href = (s: SessionRow) =>
		to(sessionPath(s.sessionId, project), { project: project ? '' : picked, state: param('state'), mine, q });
	const startAt = $derived(picked || (me.who?.projects.length === 1 ? me.who.projects[0] : ''));
	const canStart = $derived(me.who?.projects.some((p) => me.canStart(p)));
</script>

<Page
	title="Sessions"
	{subtitle}
	back={device.phone ? (project ? `/projects/${project}` : '/more') : undefined}
>
	{#snippet actions()}
		<Menu items={filters} icon="filter" label="Filter sessions" />
		{#if startAt ? me.canStart(startAt) : canStart}
			<Act icon="plus" label="New session" primary quiet href={to(startAt ? `/projects/${startAt}/start` : '/start')} />
		{/if}
	{/snippet}
	<div class="find"><Search label="Search sessions" value={q} onsearch={(v) => setParam('q', v)} wide /></div>
	<State of={list}>
		{#snippet children(data)}
			{#if data.sessions.length}
				<div class={['list', { beside: !device.phone }]} role="group" aria-label="Sessions">
					{#each data.sessions as s (s.sessionId)}
						<WorkRow
							side={!device.phone}
							href={href(s)}
							selected={s.sessionId === selected}
							title={title(s.goal, title(s.lastPrompt, s.sessionId))}
							work={s.phase === 'closed' ? { ...sessionWork(s), text: s.resolution ? `Closed, ${label(s.resolution).toLowerCase()}` : 'Case closed', tone: 'neutral' } : sessionWork(s)}
							where={where(s)}
							who={person(s.lastUser)}
							when={ago(s.updatedAt, true)}
						/>
					{/each}
				</div>
				{#if (data.total ?? 0) > data.sessions.length}
					<div><Btn onclick={() => (limit += 200)}>Show more</Btn></div>
				{/if}
			{:else}
				<Empty icon="sessions" title="No sessions" text={data.unfilteredTotal ? 'Change the filter to see others.' : 'Nobody has started one here yet.'} />
			{/if}
		{/snippet}
	</State>
</Page>

<style>
	.list {
		margin-right: calc(-1 * var(--bleed));
	}
	/* The rows are filled when they are picked, and that reaches past the text. */
	.beside {
		--bleed: 14px;
		margin-inline: -14px;
	}
	.find {
		display: flex;
		margin-block: -10px;
	}
	:global([data-ui='mac']) .find {
		margin-top: 2px;
	}
</style>
