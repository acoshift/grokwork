<script lang="ts">
	import { path, post, withQuery } from '#lib/api.ts';
	import { device } from '#lib/device.svelte.ts';
	import { ago, person } from '#lib/format.ts';
	import { me } from '#lib/me.svelte.ts';
	import { param, prPath, sessionPath, setParam } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import { watchPRs } from '#lib/refs.svelte.ts';
	import type { ReadyNotices, ShipBoard, ShipRow } from '#lib/types.ts';
	import { Board, Empty, Menu, Page, Pop, State, type Col } from '#lib/ui/index.ts';
	import { needWords } from './need.ts';
	import ProjectPick from './ProjectPick.svelte';
	import PRView from './PRView.svelte';

	let { project = '' }: { project?: string } = $props();
	const show = $derived(param('state') || 'open');
	const board = new Resource<ShipBoard>(() => withQuery('/ship', { project: project || param('project'), state: show }), { live: ['ship', 'dashboard'] });
	const b = $derived(board.data);
	watchPRs(() => b?.rows);
	const one = $derived(project || param('project'));
	const notices = new Resource<ReadyNotices>(() => (one && me.who?.authEnabled ? path('projects', one, 'ready-notices') : null));
	const choose = (all: boolean) => async () => {
		await post(path('projects', one, 'ready-notices'), { all });
		await notices.reload();
	};
	const count = (name: string, n?: number) => (n === undefined ? name : `${name} (${n})`);
	const states = $derived([
		{ value: 'open', label: count('Open', b?.open) },
		{ value: 'ready', label: count('Ready to merge', b?.ready) },
		{ value: 'conflicts', label: count('Conflicts', b?.conflicts) },
		{ value: 'draft', label: count('Draft', b?.draft) },
		{ value: 'failing', label: count('CI failing', b?.checksFailing) },
		{ value: 'needs_team_review', label: 'Needs team review' },
		{ value: 'team_changes', label: 'Team changes' },
		{ value: 'team_approved', label: 'Team approved' },
		{ value: 'old', label: count('Old', b?.old) },
		{ value: 'merged', label: count('Merged', b?.merged) },
		{ value: 'closed', label: count('Closed', b?.closed) },
		{ value: 'all', label: 'All' }
	]);
	const id = (r: ShipRow) => `${r.ghOwner}/${r.ghRepo}/${r.number}`;
	const cols: Col<ShipRow>[] = $derived([
		{ label: 'Pull request', width: 34, text: (r) => r.title || r.goal || `#${r.number}` },
		{ label: 'Number', width: 9, mono: true, text: (r) => `#${r.number}`, sort: (r) => r.number ?? 0 },
		{ label: 'State', width: 10, status: true, text: (r) => (r.mergeJob ? 'merging' : r.running ? 'running' : r.deepReview?.running ? 'deep review' : r.isDraft && r.state === 'OPEN' ? 'draft' : r.state) },
		{ label: 'Checks', width: 12, status: true, tone: (r) => (r.checksFailing ? 'bad' : undefined), text: (r) => r.checks },
		{ label: 'Review', width: 15, status: true, text: (r) => r.review },
		...(b?.rows.some((r) => r.quickReview?.need) ? [{ label: 'Human review', width: 17, status: true, tone: (r: ShipRow) => needWords(r.quickReview?.need)?.tone, text: (r: ShipRow) => needWords(r.quickReview?.need)?.short }] : []),
		{ label: 'Merge', width: 11, status: true, text: (r) => (r.state === 'OPEN' ? r.mergeState : undefined), list: false },
		{ label: 'Team', width: 13, status: true, text: (r) => (r.teamRollup && r.teamRollup !== 'none' ? r.teamRollup : undefined), list: false },
		{ label: 'Owner', width: 10, text: (r) => (r.imported ? 'Not from a session' : person(r.ownerName, r.ownerId) + ((r.sessionCount ?? 0) > 1 ? ` +${r.sessionCount! - 1}` : '')) },
		...(project ? [] : [{ label: 'Project', width: 11, text: (r: ShipRow) => r.project }]),
		{ label: 'Opened', width: 9, text: (r) => ago(r.createdAt, true), sort: (r) => -Date.parse(r.createdAt || '1970-01-01') }
	]);
	const sel = $derived(param('sel'));
	const [owner, repo, n] = $derived(sel.split('/'));
</script>

{#snippet controls()}
	{#if !project}<ProjectPick />{/if}
	<Pop label="Show" options={states} value={show} onpick={(v) => setParam('state', v === 'open' ? undefined : v)} />
{/snippet}

{#snippet actions()}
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

<Page title="Ship" subtitle={project} back={device.phone ? (project ? path('projects', project) : '/more') : undefined} flush {controls} {actions} sideOpen={!!n} status={b ? `${b.rows.length} shown, ${b.open ?? 0} open, ${b.approved ?? 0} approved, ${b.changesRequested ?? 0} with changes requested` : ' '}>
	{#snippet side()}
		{#if n}{#key sel}<PRView {owner} {repo} {n} pane />{/key}{:else}<Empty icon="ship" title="No pull request selected" />{/if}
	{/snippet}
	<State of={board}>
		{#snippet children(data)}
			{#if data.rows.length}
				<Board label="Pull requests" rows={data.rows} {cols} key={id} href={(r) => (r.ghOwner && r.ghRepo ? prPath(r.ghOwner, r.ghRepo, r.number) : sessionPath(r.sessionId ?? ''))} selected={sel} onselect={(k) => setParam('sel', k)} min={1140} />
			{:else}
				<Empty icon="ship" title="No pull requests" text="Pull requests that sessions open are tracked here." />
			{/if}
		{/snippet}
	</State>
</Page>
