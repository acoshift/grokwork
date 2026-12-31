<script lang="ts">
	import { path, withQuery } from '#lib/api.ts';
	import { device } from '#lib/device.svelte.ts';
	import { ago, exact, plural } from '#lib/format.ts';
	import { me } from '#lib/me.svelte.ts';
	import { here, param, setParam, setParams, to } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { AuditPage, AuditRow } from '#lib/types.ts';
	import { Board, Btn, Empty, Field, FormSheet, Page, Pop, Segmented, State, type Col } from '#lib/ui/index.ts';
	import { dayStart, outcomeTone, stamp, who } from './audit.ts';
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
	// On touch the filters scroll out of sight, so the title says what is set.
	const name = (all: { value: string; label: string }[], v: string) => (v ? (all.find((o) => o.value === v)?.label ?? v) : '');
	const subtitle = $derived(
		device.mac ? '' : [f.problems && 'Refused or failed', name(people, f.person), name(kinds, f.kind), f.project, (f.from || f.to) && dates].filter(Boolean).join(', ')
	);

	let choosing = $state(false);
	let from = $state('');
	let until = $state('');
	function choose() {
		[from, until] = [f.from, f.to];
		choosing = true;
	}

	const cols: Col<AuditRow>[] = [
		{ label: 'Action', width: 26, text: (r) => r.label },
		{ label: 'Result', width: 11, status: true, text: (r) => (r.outcome === 'ok' ? undefined : r.outcome), tone: outcomeTone },
		{ label: 'Who', width: 14, text: who },
		{ label: 'About', width: 18, text: (r) => r.about },
		{ label: 'Project', width: 12, text: (r) => r.project },
		{ label: 'When', width: 19, text: (r) => stamp(r.time), sort: (r) => -Date.parse(r.time), list: (r) => ago(r.time) }
	];
</script>

<Page title="Audit log" {subtitle} back={device.phone ? '/more' : undefined} flush bind:scroller sideOpen={!!sel} status={list.data ? `${plural(list.data.rows.length, 'row')} on this page` : ' '}>
	{#snippet controls()}
		{#if me.isAdmin}
			<Segmented label="Result" value={f.problems} options={[{ value: '', label: 'All' }, { value: '1', label: 'Refused or failed' }]} onpick={(v) => pick({ problems: v })} />
			<Pop label="Person" value={f.person} options={people} onpick={(v) => pick({ person: v })} />
			<Pop label="Kind of action" value={f.kind} options={kinds} onpick={(v) => pick({ kind: v })} />
			<Pop label="Project" value={f.project} options={projects} onpick={(v) => pick({ project: v })} />
			<Btn onclick={choose}>{dates}</Btn>
			{#if filtered}<Btn plain onclick={() => pick({ person: '', project: '', kind: '', problems: '', from: '', to: '' })}>Clear</Btn>{/if}
		{/if}
	{/snippet}
	{#snippet side()}
		{#if sel}{#key sel}<AuditView id={sel} pane />{/key}{:else}<Empty icon="list" title="No row selected" />{/if}
	{/snippet}
	{#if !me.isAdmin}
		<Empty icon="list" title="Only admins can read the audit log" />
	{:else}
		<State of={list}>
			{#snippet children(d)}
				{#if f.project}<p class="note">Some actions do not say which project they are about. They are not shown here.</p>{/if}
				{#if d.unreadable}<p class="note">{plural(d.unreadable, 'damaged line')} in the log could not be read.</p>{/if}
				{#if d.rows.length}
					<Board label="Audit log" rows={d.rows} {cols} key={(r) => r.id} href={(r) => path('audit', r.id)} selected={sel} onselect={(k) => setParam('sel', k)} min={820} />
				{:else if !d.limited}
					<Empty icon="list" title={cursor ? 'Nothing older' : 'Nothing found'} text={filtered ? 'Change the filter to see other rows.' : undefined} />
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
				{#if d.rows.length && !d.next}<p class="note end">These are the oldest{filtered ? ' that match' : ''}.</p>{/if}
			{/snippet}
		</State>
	{/if}
</Page>

<FormSheet title="Dates" ok="Show" note="Whole days, in your time zone. Leave one empty for no limit." bind:open={choosing} submit={() => pick({ from, to: until })}>
	<Field label="From" type="date" bind:value={from} />
	<Field label="To" type="date" bind:value={until} />
</FormSheet>

<style>
	.note {
		padding: 0 16px;
		font-size: 14px;
		color: var(--sec);
	}
	.end {
		text-align: center;
	}
	.pager {
		display: flex;
		justify-content: center;
		gap: 8px;
	}
	:global([data-ui='mac']) .note {
		padding: 10px 18px;
		font-size: 12px;
	}
	:global([data-ui='mac']) .pager {
		padding: 12px;
	}
</style>
