<script lang="ts">
	import { path, withQuery } from '#lib/api.ts';
	import { device } from '#lib/device.svelte.ts';
	import { ago, exact, label, namesProject, plural } from '#lib/format.ts';
	import { me } from '#lib/me.svelte.ts';
	import { here, param, setParam, setParams, to } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { AuditPage, AuditRow } from '#lib/types.ts';
	import { Act, Board, Btn, Empty, Field, FormSheet, Page, Row, Section, Segmented, State, type Col } from '#lib/ui/index.ts';
	import { about, byDay, dayStart, outcomeTone, stamp, timeIn, who } from './audit.ts';
	import AuditView from './AuditView.svelte';

	const FILTERS = ['person', 'project', 'kind', 'problems', 'from', 'to'] as const;
	const f = $derived(Object.fromEntries(FILTERS.map((k) => [k, param(k)])) as Record<(typeof FILTERS)[number], string>);
	const cursor = $derived(param('cursor'));
	const sel = $derived(param('sel'));
	const filtered = $derived(FILTERS.some((k) => f[k]));

	const list = new Resource<AuditPage>(() =>
		me.isAdmin ? withQuery('/audit', { person: f.person, project: f.project, kind: f.kind, problems: f.problems, since: dayStart(f.from), before: dayStart(f.to, 1), cursor }) : null
	);
	// A place in the log belongs to the filter it was found with.
	const pick = (values: Partial<typeof f>) => setParams({ ...values, cursor: undefined, sel: undefined });
	const at = (cur?: string) => to(here(), { ...f, cursor: cur });

	// A page further back is a new address, so Back returns to the one before.
	let scroller = $state<HTMLElement>();
	$effect(() => {
		void cursor;
		scroller?.scrollTo({ top: 0 });
	});

	// The lists stay while the next page loads.
	let known = $state.raw<Pick<AuditPage, 'kinds' | 'people'>>({ kinds: [], people: [] });
	$effect(() => {
		if (list.data) known = list.data;
	});
	const kinds = $derived([{ value: '', label: 'All actions' }, ...known.kinds.map((k) => ({ value: k.key, label: k.label }))]);
	const people = $derived([{ value: '', label: 'Everyone' }, ...known.people.map((p) => ({ value: p.id, label: p.name.replace(/#0$/, '') })), { value: 'anonymous', label: 'No account' }]);
	const projects = $derived([{ value: '', label: 'All projects' }, ...(me.who?.projects ?? []).map((p) => ({ value: p, label: p }))]);

	const day = (d: string) => new Intl.DateTimeFormat('en', { month: 'short', day: 'numeric', year: 'numeric' }).format(new Date(dayStart(d)!));
	const dates = $derived.by(() => {
		const a = dayStart(f.from) && day(f.from);
		const b = dayStart(f.to) && day(f.to);
		if (a && b) return a === b ? a : `${a} to ${b}`;
		return a ? `Since ${a}` : b ? `Until ${b}` : 'Any date';
	});
	// The filters are in a sheet, so the line under the title says what is set.
	const name = (all: { value: string; label: string }[], v: string) => (v ? (all.find((o) => o.value === v)?.label ?? v) : '');
	const subtitle = $derived(
		[f.problems && 'Refused or failed', name(people, f.person), name(kinds, f.kind), f.project, (f.from || f.to) && dates].filter(Boolean).join(', ') || 'What people and agents changed'
	);

	let choosing = $state(false);
	let draft = $state({ person: '', kind: '', project: '', from: '', to: '' });
	function choose() {
		draft = { person: f.person, kind: f.kind, project: f.project, from: f.from, to: f.to };
		choosing = true;
	}
	const clear = () => pick({ person: '', project: '', kind: '', problems: '', from: '', to: '' });
	const result = (r: AuditRow) => (r.outcome === 'ok' ? 'Done' : label(r.outcome));
	const facts = (r: AuditRow) => [who(r), about(r), !namesProject(about(r), r.project) && r.project].filter(Boolean).join(', ');

	const cols: Col<AuditRow>[] = [
		{ label: 'Action', width: 26, text: (r) => r.label },
		{ label: 'Result', width: 11, status: true, text: result, tone: outcomeTone },
		{ label: 'Who', width: 14, text: who },
		{ label: 'About', width: 18, text: about },
		{ label: 'Project', width: 12, text: (r) => r.project },
		{ label: 'When', width: 19, text: (r) => stamp(r.time), sort: (r) => -Date.parse(r.time) }
	];
</script>

<Page title="Audit log" {subtitle} back={device.phone ? '/more' : undefined} bind:scroller sideOpen={!!sel}>
	{#snippet controls()}
		{#if me.isAdmin}
			<Segmented label="Result" value={f.problems} options={[{ value: '', label: 'All' }, { value: '1', label: 'Refused or failed' }]} onpick={(v) => pick({ problems: v })} />
		{/if}
	{/snippet}
	{#snippet actions()}
		{#if me.isAdmin}
			{#if filtered}<Act icon="close" label="Clear the filter" onclick={clear} />{/if}
			<Act icon="filter" label="Filter" onclick={choose} />
		{/if}
	{/snippet}
	{#snippet side()}
		{#if sel}{#key sel}<AuditView id={sel} pane />{/key}{:else}<Empty title="No row selected" />{/if}
	{/snippet}
	{#if !me.isAdmin}
		<Empty title="Only admins can read the audit log" />
	{:else}
		<State of={list}>
			{#snippet children(d)}
				{#if f.project}<p class="note">Some actions do not say which project they are about. They are not shown here.</p>{/if}
				{#if d.unreadable}<p class="note">{plural(d.unreadable, 'damaged line')} in the log could not be read.</p>{/if}
				{#if d.rows.length}
					{#if device.mac}
						<Board label="Audit log" rows={d.rows} {cols} key={(r) => r.id} href={(r) => path('audit', r.id)} selected={sel} onselect={(k) => setParam('sel', k)} min={820} />
					{:else}
						{#each byDay(d.rows) as g (g.name)}
							<Section title={g.name}>
								{#each g.rows as r (r.id)}
									<Row
										title={r.label}
										status={result(r)}
										tone={outcomeTone(r)}
										sub={facts(r)}
										trail={g.name === 'Today' ? ago(r.time, true) : timeIn(r.time)}
										selected={sel === r.id}
										{...device.phone ? { href: to(path('audit', r.id)) } : { onclick: () => void setParam('sel', r.id) }}
									/>
								{/each}
							</Section>
						{/each}
					{/if}
				{:else if !d.limited}
					<Empty title={cursor ? 'Nothing older' : 'Nothing found'} text={filtered ? 'Change the filter to see other rows.' : undefined} />
				{/if}
				{#if d.limited}
					<p class="note stop" role="status">
						{d.rows.length ? 'The search stopped here because the log is long.' : 'Nothing found yet. The search stopped because the log is long.'}
						{#if d.reached}It has looked back to {exact(d.reached)}.{/if} There can be more before that.
					</p>
				{/if}
				{#if cursor || d.next}
					<div class="pager">
						{#if cursor}<Btn href={at()}>Newest</Btn>{/if}
						{#if d.next}<Btn primary={d.limited} href={at(d.next)}>{d.limited ? 'Keep looking' : 'Older'}</Btn>{/if}
					</div>
				{/if}
				{#if d.rows.length && !d.next}<p class="note">These are the oldest{filtered ? ' that match' : ''}.</p>{/if}
			{/snippet}
		</State>
	{/if}
</Page>

<FormSheet title="Filter" ok="Show" bind:open={choosing} submit={() => pick({ ...draft })}>
	<Field label="Person" options={people} bind:value={draft.person} />
	<Field label="Kind of action" options={kinds} bind:value={draft.kind} />
	<Field label="Project" options={projects} bind:value={draft.project} />
	<Field label="From" type="date" bind:value={draft.from} />
	<Field label="To" type="date" bind:value={draft.to} help="Whole days, in your time zone. Leave one empty for no limit." />
</FormSheet>

<style>
	.note {
		font-size: var(--small);
		line-height: 18px;
		color: var(--sec);
	}
	.pager {
		display: flex;
		gap: 8px;
	}
</style>
