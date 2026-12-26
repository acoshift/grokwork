<script lang="ts">
	import { withQuery } from '#lib/api.ts';
	import { device } from '#lib/device.svelte.ts';
	import { ago, exact, label, person, plural, title } from '#lib/format.ts';
	import { me } from '#lib/me.svelte.ts';
	import { param, sessionPath, setParam, to } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { SessionList, SessionRow } from '#lib/types.ts';
	import { Act, Empty, Menu, Page, Search, State, Status, type MenuItem } from '#lib/ui/index.ts';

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
	const subtitle = $derived([picked, STATES.find((s) => s[0] === show)?.[1], mine ? 'mine' : ''].filter(Boolean).join(', '));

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
	status={list.data ? `${list.data.sessions.length} of ${list.data.total ?? list.data.sessions.length} sessions` : ' '}
>
	{#snippet actions()}
		<Menu items={filters} icon="filter" label="Filter sessions" />
		{#if startAt ? me.canStart(startAt) : canStart}
			<Act icon="plus" label="New session" primary quiet href={to(startAt ? `/projects/${startAt}/start` : '/start')} />
		{/if}
	{/snippet}
	<div class="find"><Search label="Search sessions" value={q} onsearch={(v) => setParam('q', v)} wide={!device.mac} /></div>
	<State of={list}>
		{#snippet children(data)}
			{#if data.sessions.length}
				<ul aria-label="Sessions">
					{#each data.sessions as s (s.sessionId)}
						<li>
							<a href={href(s)} class={{ selected: s.sessionId === selected }} aria-current={s.sessionId === selected ? 'page' : undefined}>
								<span class="title">{title(s.goal, title(s.lastPrompt, s.sessionId))}</span>
								<span class="meta">
									{#if s.running}<Status text="running" />{:else}<Status text={s.label} />{/if}
									{#each s.prs ?? [] as pr (pr.url || pr.number)}
										{#if !device.mac}<Status text="#{pr.number} {pr.failing ? 'CI failing' : (pr.state ?? '').toLowerCase()}" />{:else}<span class="mono">#{pr.number}</span>{/if}
									{/each}
									{#if s.caseKey}<span class="mono">{s.caseKey}</span>{/if}
									{#if s.phase === 'closed'}<span>{s.resolution ? `closed: ${label(s.resolution).toLowerCase()}` : 'case closed'}</span>{/if}
									{#if !picked}<span>{s.project}</span>{/if}
									{#if s.lastUser}<span>{person(s.lastUser)}</span>{/if}
									{#if s.turnCount}<span>{plural(s.turnCount, 'turn')}</span>{/if}
									<span class="when" title={exact(s.updatedAt)}>{ago(s.updatedAt, !device.phone)}</span>
								</span>
							</a>
						</li>
					{/each}
				</ul>
				{#if (data.total ?? 0) > data.sessions.length}
					<button type="button" class="more" onclick={() => (limit += 200)}>Show more</button>
				{/if}
			{:else}
				<Empty icon="sessions" title="No sessions" text={data.unfilteredTotal ? 'Change the filter to see others.' : 'Nobody has started one here yet.'} />
			{/if}
		{/snippet}
	</State>
</Page>

<style>
	ul {
		padding: 0;
		list-style: none;
		border-radius: var(--radius);
		background: var(--cell);
		overflow: clip;
	}
	li + li {
		border-top: 0.5px solid var(--line);
	}
	a {
		display: flex;
		flex-direction: column;
		gap: 5px;
		padding: 11px 16px;
		text-decoration: none;
	}
	a:active {
		background: var(--fill);
	}
	.title {
		display: -webkit-box;
		-webkit-box-orient: vertical;
		-webkit-line-clamp: 3;
		line-clamp: 3;
		overflow: hidden;
		overflow-wrap: anywhere;
	}
	.meta {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 4px 8px;
		font-size: 13px;
		line-height: 18px;
		color: var(--sec);
	}
	.more {
		align-self: center;
		padding: 10px;
		border: 0;
		background: none;
		color: var(--blue);
	}
	:global([data-ui='pad']) a.selected {
		background: var(--sel);
	}
	:global([data-ui='mac']) .find {
		margin: -10px 0 -14px;
		display: flex;
	}
	:global([data-ui='mac']) .find :global(.search) {
		flex: 1;
	}
	:global([data-ui='mac']) ul {
		border-radius: 0;
		background: none;
		margin: 0 -10px;
	}
	:global([data-ui='mac']) li + li {
		border: 0;
	}
	:global([data-ui='mac']) a {
		padding: 8px 10px;
		gap: 4px;
		border-radius: 8px;
	}
	:global([data-ui='mac']) .title {
		font-weight: 600;
		-webkit-line-clamp: 2;
		line-clamp: 2;
	}
	:global([data-ui='mac']) .meta {
		font-size: 12px;
	}
	:global([data-ui='mac']) .when {
		white-space: nowrap;
		margin-left: auto;
	}
	:global([data-ui='mac']) a.selected,
	:global([data-ui='mac']) a.selected .meta {
		background: var(--ink);
		color: var(--onink);
	}
	:global([data-ui='mac']) a.selected :global(.status::before) {
		background: currentColor;
	}
</style>
