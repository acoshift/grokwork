<script lang="ts">
	import { path, withQuery } from '#lib/api.ts';
	import { device } from '#lib/device.svelte.ts';
	import { ago, label, refName } from '#lib/format.ts';
	import { me } from '#lib/me.svelte.ts';
	import { param, setParam, setParams, to } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import { leadPR } from '#lib/slashes.ts';
	import type { CaseList, CaseRow } from '#lib/types.ts';
	import { Act, Board, Btn, Chips, Empty, Menu, Page, Pop, State, WorkRow, type Col, type MenuItem } from '#lib/ui/index.ts';
	import { caseStatus, caseStep, deadline } from './case.ts';
	import CaseView from './CaseView.svelte';
	import { pick } from './pick.ts';
	import PickList from './PickList.svelte';
	import ProjectPick from './ProjectPick.svelte';

	let { project = '' }: { project?: string } = $props();
	const f = $derived({ scope: param('scope') || 'open', phase: param('phase'), owner: param('owner'), severity: param('severity'), sla: param('sla') });
	const list = new Resource<CaseList>(() => withQuery(project ? path('projects', project, 'cases') : '/cases', project ? f : { ...f, project: param('project') }), { live: ['cases', 'dashboard'] });
	const n = $derived(list.data);
	const where = $derived(project || param('project'));

	const PHASES = [
		['intake', 'New'],
		['investigate', 'Investigating'],
		['answered', 'Answered'],
		['fixing', 'Being fixed'],
		['shipping', 'Shipping'],
		['closed', 'Closed']
	] as const;
	const withCount = (name: string, c?: number) => (c === undefined ? name : `${name} ${c}`);
	const phases = $derived([{ value: '', label: 'Any step' }, ...PHASES.map(([p, name]) => ({ value: p, label: withCount(name, n?.[p]) }))]);
	const owners = $derived([
		{ value: '', label: 'Any owner' },
		{ value: 'mine', label: withCount('Mine', n?.mine) },
		{ value: 'unassigned', label: withCount('No engineer', n?.unassigned) }
	]);
	const scopes = $derived([
		{ value: 'open', label: withCount('Open', n?.openTotal) },
		{ value: 'all', label: 'All, with closed' }
	]);

	// The common filters. Each one stands alone, and the menu can combine them.
	const CHIPS: Record<string, Record<string, string>> = { open: {}, mine: { owner: 'mine' }, unassigned: { owner: 'unassigned' }, late: { sla: 'breached' }, closed: { phase: 'closed' } };
	const now = $derived<Record<string, string>>({ owner: f.owner, sla: f.sla, phase: f.phase, severity: f.severity, scope: f.scope === 'open' ? '' : f.scope });
	const chip = $derived(Object.keys(CHIPS).find((k) => Object.entries(now).every(([key, v]) => v === (CHIPS[k][key] ?? ''))) ?? '');
	const chips = $derived([
		{ value: 'open', label: 'Open', count: n?.openTotal },
		{ value: 'late', label: 'Late', count: n?.breached },
		{ value: 'mine', label: 'Mine', count: n?.mine },
		{ value: 'unassigned', label: 'No engineer', count: n?.unassigned },
		{ value: 'closed', label: 'Closed', count: n?.closed }
	]);
	const choose = (k: string) => setParams({ owner: '', sla: '', phase: '', severity: '', scope: '', ...CHIPS[k] });

	const item = (key: string, value: string, name: string, gap = false): MenuItem => ({ label: name, checked: now[key] === value, gap, onclick: () => setParam(key, value) });
	const severities = $derived(['', 'critical', 'high', 'medium', 'low'].map((s, i) => item('severity', s, s ? label(s) : 'Any severity', i === 0)));
	const projects = $derived(!project && (me.who?.projects.length ?? 0) > 1 ? me.who!.projects : []);
	const filters = $derived<MenuItem[]>([
		...(device.mac ? [] : [item('scope', '', 'Open cases'), item('scope', 'all', 'All, with closed')]),
		{ label: 'Only late ones', checked: !!f.sla, gap: !device.mac, onclick: () => setParam('sla', f.sla ? '' : 'breached') },
		...(device.mac ? [] : [...owners.map((o, i) => item('owner', o.value, o.label, i === 0)), ...phases.map((o, i) => item('phase', o.value, o.label, i === 0))]),
		...severities,
		...(device.mac || !projects.length ? [] : [item2('', 'All projects', true), ...projects.map((p) => item2(p, p))])
	]);
	function item2(value: string, name: string, gap = false): MenuItem {
		return { label: name, checked: param('project') === value, gap, onclick: () => setParam('project', value) };
	}

	const id = (c: CaseRow) => c.caseKey || c.sessionId;
	const sel = $derived(param('sel'));
	const all: Col<CaseRow>[] = $derived([
		{ label: 'Case', width: 29, text: (c) => c.title || id(c) },
		{ label: 'Key', width: 12, text: (c) => c.caseKey },
		{ label: 'Step', width: 17, status: true, tone: (c) => caseStep(c).tone, text: (c) => caseStep(c).text, sort: (c) => PHASES.findIndex(([p]) => p === c.phase) },
		{ label: 'Deadline', width: 15, status: true, tone: (c) => (c.slaBreached ? 'bad' : 'neutral'), text: deadline, sort: (c) => (c.slaBreached ? 0 : c.slaBadge ? 1 : 2) },
		{ label: 'How bad', width: 8, text: (c) => label(c.severity), sort: (c) => ['critical', 'high', 'medium', 'low', ''].indexOf(c.severity ?? '') },
		{ label: 'Reporter', width: 8, text: (c) => c.reporterName || c.ownerName },
		{ label: 'Engineer', width: 9, text: (c) => c.engineerName || (c.needsEngineer ? 'Nobody' : '') },
		...(n?.cases.some((c) => c.customerRef) ? [{ label: 'Reference', width: 9, text: (c: CaseRow) => c.customerRef }] : []),
		...(n?.cases.some((c) => c.prs?.length) ? [{ label: 'Fix', width: 6, text: (c: CaseRow) => refName('', leadPR(c.prs)?.number) }] : []),
		// A key starts with its project.
		...(where || n?.cases.every((c) => c.caseKey) ? [] : [{ label: 'Project', width: 8, text: (c: CaseRow) => c.project }]),
		{ label: 'Changed', width: 7, text: (c) => ago(c.updatedAt, true), sort: (c) => -Date.parse(c.updatedAt || '1970-01-01') }
	]);
	// Beside an open case there is room for the first few.
	const cols = $derived(sel ? all.slice(0, 4) : all);

	const groups = (rows: CaseRow[]) => {
		const open = rows.filter((c) => c.phase !== 'closed');
		return [
			{ title: 'Late', rows: open.filter((c) => c.slaBreached) },
			{ title: 'In work', rows: open.filter((c) => !c.slaBreached && c.phase !== 'answered') },
			{ title: 'Answered', rows: open.filter((c) => !c.slaBreached && c.phase === 'answered') },
			{ title: 'Closed', rows: rows.filter((c) => c.phase === 'closed') }
		];
	};
	/** The facts after the key: how bad it is, the time left, and who has it. */
	const facts = (c: CaseRow) => [c.severity, c.slaBreached || !/left$/.test(deadline(c)) ? '' : deadline(c), c.engineerName || c.ownerName].filter(Boolean).join(', ');
</script>

{#snippet controls()}
	<Pop label="Open or all" options={scopes} value={f.scope} onpick={(v) => setParam('scope', v === 'open' ? '' : v)} />
	<Pop label="Step" options={phases} value={f.phase} onpick={(v) => setParam('phase', v)} />
	<Pop label="Owner" options={owners} value={f.owner} onpick={(v) => setParam('owner', v)} />
	{#if !project}<ProjectPick />{/if}
{/snippet}

<Page title="Cases" subtitle={where || 'All projects'} back={device.phone ? (project ? path('projects', project) : '/more') : undefined} controls={device.mac ? controls : undefined} sideOpen={!!sel}>
	{#snippet actions()}
		<Menu items={filters} icon="filter" label="Filter cases" />
		{#if where && me.canCase(where)}<Act icon="plus" label="New case" primary quiet={device.pad} href={to(path('projects', where, 'cases', 'new'))} />{/if}
	{/snippet}
	{#snippet side()}
		{#if sel}{#key sel}<CaseView id={sel} pane />{/key}{:else}<Empty title="No case selected" />{/if}
	{/snippet}
	{#if !device.mac}<Chips label="Show" options={chips} value={chip} onpick={choose} />{/if}
	<State of={list}>
		{#snippet children(data)}
			{#if !data.cases.length}
				<Empty title="No cases" text={data.total ? 'Change the filter to see others.' : `Cases filed here${me.discord ? ' or from Discord' : ''} show up in this list.`}>
					{#if data.total && chip !== 'open'}<Btn onclick={() => choose('open')}>Show open cases</Btn>{/if}
				</Empty>
			{:else if device.mac}
				<Board label="Cases" rows={data.cases} {cols} key={id} href={(c) => path('cases', id(c))} selected={sel} onselect={(k) => setParam('sel', k)} min={sel ? 0 : 1000} />
			{:else}
				<PickList groups={groups(data.cases)} key={id} side={device.pad}>
					{#snippet row(c)}
						{const s = $derived(caseStatus(c))}
						<WorkRow href={to(path('cases', id(c)))} title={c.title || id(c)} status={s.text} tone={s.tone} where={c.caseKey || c.project} who={facts(c)} side={device.pad} selected={sel === id(c)} onclick={(ev) => pick(ev, id(c))} />
					{/snippet}
				</PickList>
			{/if}
		{/snippet}
	</State>
</Page>
