<script lang="ts">
	import { path, post, withQuery } from '#lib/api.ts';
	import { device } from '#lib/device.svelte.ts';
	import { ago, person } from '#lib/format.ts';
	import { changed } from '#lib/live.ts';
	import { me } from '#lib/me.svelte.ts';
	import { param, prPath, sessionPath, setParam, to } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import { watchPRs } from '#lib/refs.svelte.ts';
	import type { Work } from '#lib/slashes.ts';
	import type { ReadyNotices, ShipBoard, ShipRow } from '#lib/types.ts';
	import { Btn, Chips, Empty, Menu, Page, Pop, State, WorkRow, type MenuItem } from '#lib/ui/index.ts';
	import { rowWork } from './facts.ts';
	import { needWords } from './need.ts';
	import { pick } from './pick.ts';
	import PickList from './PickList.svelte';
	import ProjectPick from './ProjectPick.svelte';
	import PRView from './PRView.svelte';
	import { start } from './start';

	let { project = '' }: { project?: string } = $props();
	const show = $derived(param('state') || 'open');
	const one = $derived(project || param('project'));
	const board = new Resource<ShipBoard>(() => withQuery('/ship', { project: one, state: show }), { live: ['ship', 'dashboard'] });
	const b = $derived(board.data);
	watchPRs(() => b?.rows);
	const notices = new Resource<ReadyNotices>(() => (one && me.who?.authEnabled ? path('projects', one, 'ready-notices') : null));
	const choose = (all: boolean) => async () => {
		await post(path('projects', one, 'ready-notices'), { all });
		await notices.reload();
	};

	const states = $derived<{ value: string; label: string; count?: number; more?: boolean }[]>([
		{ value: 'open', label: 'Open', count: b?.open },
		{ value: 'ready', label: 'Ready', count: b?.ready },
		{ value: 'failing', label: 'Failing', count: b?.checksFailing },
		{ value: 'conflicts', label: 'Conflicts', count: b?.conflicts },
		{ value: 'draft', label: 'Drafts', count: b?.draft },
		{ value: 'old', label: 'Old', count: b?.old },
		{ value: 'needs_team_review', label: 'Needs a team review', more: true },
		{ value: 'team_changes', label: 'Team asked for changes', more: true },
		{ value: 'team_approved', label: 'Team approved', more: true },
		{ value: 'merged', label: 'Merged', count: b?.merged, more: true },
		{ value: 'closed', label: 'Closed', count: b?.closed, more: true },
		{ value: 'all', label: 'All', more: true }
	]);
	const setState = (v: string) => setParam('state', v === 'open' ? undefined : v);
	const text = (s: { label: string; count?: number }) => (s.count === undefined ? s.label : `${s.label} ${s.count}`);

	const SORTS: [string, string, (r: ShipRow) => string | number][] = [
		['', 'Most urgent first', () => 0],
		['new', 'Newest first', (r) => -Date.parse(r.createdAt || '1970-01-01')],
		['long', 'Oldest first', (r) => Date.parse(r.createdAt || '9999-01-01')],
		['title', 'By title', (r) => (r.title || r.goal || '').toLowerCase()],
		['owner', 'By owner', (r) => person(r.ownerName, r.ownerId).toLowerCase() || '\uffff']
	];
	const order = $derived(SORTS.find((s) => s[0] === param('sort')) ?? SORTS[0]);
	const sorts = $derived<MenuItem[]>(SORTS.map(([v, name], i) => ({ label: name, checked: order[0] === v, gap: i === 0 && !device.mac, onclick: () => setParam('sort', v) })));
	const projects = $derived(!project && (me.who?.projects.length ?? 0) > 1 ? me.who!.projects : []);
	const filters = $derived<MenuItem[]>([
		...states.map((s) => ({ label: text(s), checked: show === s.value, onclick: () => setState(s.value) })),
		...sorts,
		...(projects.length ? [{ label: 'All projects', checked: !one, gap: true, onclick: () => setParam('project', undefined) }] : []),
		...projects.map((p) => ({ label: p, checked: one === p, onclick: () => setParam('project', p) }))
	]);

	const id = (r: ShipRow) => `${r.ghOwner}/${r.ghRepo}/${r.number}`;
	const sel = $derived(param('sel'));
	const [owner, repo, n] = $derived(sel.split('/'));
	// A list beside its detail, as on the sessions page.
	const beside = $derived(device.pad || (device.mac && !!n));

	type Group = 'Ready' | 'Blocked' | 'Under way' | 'Old' | 'Merged' | 'Closed';
	function group(r: ShipRow): Group {
		if (/^merged$/i.test(r.state ?? '')) return 'Merged';
		if (/^closed$/i.test(r.state ?? '')) return 'Closed';
		if (r.old) return 'Old';
		const w = rowWork(r);
		if (w.tone === 'active') return 'Under way';
		if (w.tone === 'bad' || (!r.ready && (r.facts?.review === 'waiting' || /^review_required$/i.test(r.review ?? '')))) return 'Blocked';
		return r.ready ? 'Ready' : 'Under way';
	}
	const FOOT: Partial<Record<Group, string>> = { Old: 'Open, with no commit or run for two weeks. Merge, update, or close them.' };
	function groups(rows: ShipRow[]) {
		const value = order[2];
		const sorted = rows.toSorted((a, b) => {
			const x = value(a),
				y = value(b);
			return x === y ? 0 : x < y ? -1 : 1;
		});
		const by = Map.groupBy(sorted, group);
		return (['Ready', 'Blocked', 'Under way', 'Old', 'Merged', 'Closed'] as Group[]).map((title) => ({ title, rows: by.get(title) ?? [], foot: FOOT[title] }));
	}

	/** What an old one is ready for matters less than that nobody touches it. */
	function work(r: ShipRow): Work {
		const w = rowWork(r);
		return group(r) === 'Old' && w.tone !== 'bad' ? { steps: [w.steps[0], w.steps[1], w.steps[2], ''], text: 'No change for weeks', tone: 'neutral' } : w;
	}

	const api = (r: ShipRow, ...rest: string[]) => path('prs', r.ghOwner!, r.ghRepo!, r.number!, ...rest);
	const href = (r: ShipRow) => (r.ghOwner && r.ghRepo ? to(prPath(r.ghOwner, r.ghRepo, r.number), { project: r.project }) : to(sessionPath(r.sessionId ?? '')));
	async function send(r: ShipRow, action: string) {
		await post(api(r, action), { project: r.project });
		changed('ship');
	}
	const name = (r: ShipRow) => `${r.ghRepo} ${r.number}`;
</script>

{#snippet action(r: ShipRow)}
	{const g = $derived(group(r))}
	{const status = $derived(rowWork(r))}
	{#if !r.ghOwner || !r.ghRepo}
		<!-- It has no page of its own, so there is nothing to do here. -->
	{:else if g === 'Ready'}
		{#if me.canMerge(r.project)}<Btn confirm={{ title: `Merge ${name(r)}?`, message: [r.title, needWords(r.facts?.need ?? r.quickReview?.need)?.tone === 'bad' ? 'The quick review says that a person has to read it first.' : ''].filter(Boolean).join('. '), ok: 'Merge' }} done="Added to the merge queue." onclick={() => send(r, 'merge')}>Merge</Btn>{/if}
	{:else if g === 'Old'}
		{#if me.canGitHub(r.project)}<Btn confirm={{ title: `Close ${name(r)}?`, message: 'It is closed on GitHub without merging.', ok: 'Close pull request', danger: true }} onclick={() => send(r, 'close')}>Close</Btn>{/if}
	{:else if g === 'Blocked' && me.canStart(r.project)}
		{#if status.text === 'Conflicts'}
			<Btn confirm={{ title: `Resolve conflicts in ${name(r)}?`, message: 'A new session brings the branch up to date and resolves its conflicts.', ok: 'Resolve' }} onclick={() => start(api(r, 'resolve-conflicts'), { project: r.project })}>Resolve</Btn>
		{:else if (r.facts ? r.facts.checks === 'failed' : r.checksFailing) && (r.sessionCount ?? 0) < 2}
			<Btn confirm={{ title: `Fix the failing checks of ${name(r)}?`, message: 'An agent reads the logs, fixes the code, and pushes to this branch.', ok: 'Fix' }} onclick={() => start(api(r, 'address-ci'), { project: r.project })}>Fix</Btn>
		{/if}
	{/if}
{/snippet}

{#snippet controls()}
	<Pop label="Show" options={states.map((s) => ({ value: s.value, label: text(s) }))} value={show} onpick={setState} />
	{#if !project}<ProjectPick />{/if}
{/snippet}

{#snippet actions()}
	{#if device.mac}<Menu items={sorts} icon="updown" label="Sort pull requests" />{:else}<Menu items={filters} icon="filter" label="Filter pull requests" />{/if}
	{#if notices.data?.available}
		<Menu
			icon="bell"
			label="Ready to merge notices"
			items={[
				{ label: 'Tell me when my work is ready', checked: !notices.data.all, done: 'You get notices for pull requests you worked on.', onclick: choose(false) },
				{ label: 'Tell me when any pull request is ready', checked: notices.data.all, done: 'You get a notice when any pull request here becomes ready to merge.', onclick: choose(true) }
			]}
		/>
	{/if}
{/snippet}

<Page
	title="Ship"
	subtitle="{show === 'open' ? 'Open pull requests' : states.find((s) => s.value === show)?.label} in {one || 'all projects'}"
	back={device.phone ? (project ? path('projects', project) : '/more') : undefined}
	controls={device.mac ? controls : undefined}
	{actions}
	sideOpen={!!n}
	status={b ? `${b.approved ?? 0} approved, ${b.changesRequested ?? 0} with changes asked for` : ' '}
>
	{#snippet side()}
		{#if n}{#key sel}<PRView {owner} {repo} {n} pane />{/key}{:else}<Empty title="No pull request selected" />{/if}
	{/snippet}
	{#if !device.mac}<Chips label="Show" options={states.filter((s) => !s.more || s.value === show)} value={show} onpick={setState} />{/if}
	<State of={board}>
		{#snippet children(data)}
			{#if data.rows.length}
				<PickList groups={groups(data.rows)} key={(r) => `${r.project}/${id(r)}`} side={beside}>
					{#snippet row(r)}
						{#snippet button()}{@render action(r)}{/snippet}
						<WorkRow
							href={href(r)}
							title={r.title || r.goal || name(r)}
							work={work(r)}
							note={r.deepReview?.running ? 'Deep review is running' : undefined}
							where="{r.ghRepo || r.project} {r.number}"
							who={r.imported ? undefined : person(r.ownerName, r.ownerId) + ((r.sessionCount ?? 0) > 1 ? ` +${r.sessionCount! - 1}` : '')}
							when={ago(r.createdAt, true)}
							side={beside}
							selected={sel === id(r)}
							onclick={r.ghOwner && r.ghRepo ? (ev) => pick(ev, id(r)) : undefined}
							action={button}
						/>
					{/snippet}
				</PickList>
			{:else}
				<Empty title="No pull requests" text={data.total && show !== 'all' ? 'Change the filter to see others.' : 'Pull requests that sessions open are tracked here.'} />
			{/if}
		{/snippet}
	</State>
</Page>
