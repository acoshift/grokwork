<script lang="ts">
	import { path, withQuery } from '#lib/api.ts';
	import { device } from '#lib/device.svelte.ts';
	import { ago, label, plural } from '#lib/format.ts';
	import { me } from '#lib/me.svelte.ts';
	import { param, setParam, to } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { CaseList, CaseRow } from '#lib/types.ts';
	import { Act, Board, Empty, Menu, Page, Pop, State, type Col, type MenuItem } from '#lib/ui/index.ts';
	import CaseView from './CaseView.svelte';
	import ProjectPick from './ProjectPick.svelte';

	let { project = '' }: { project?: string } = $props();
	const f = $derived({ scope: param('scope') || 'open', phase: param('phase'), owner: param('owner'), severity: param('severity'), sla: param('sla') });
	const list = new Resource<CaseList>(() => withQuery(project ? path('projects', project, 'cases') : '/cases', project ? f : { ...f, project: param('project') }), { live: ['cases', 'dashboard'] });
	const n = $derived(list.data);

	const count = (name: string, c?: number) => (c === undefined ? name : `${name} (${c})`);
	const phases = $derived([
		{ value: '', label: 'Any phase' },
		...(['intake', 'investigate', 'answered', 'fixing', 'shipping', 'closed'] as const).map((p) => ({ value: p, label: count(label(p), n?.[p]) }))
	]);
	const owners = $derived([
		{ value: '', label: 'Any owner' },
		{ value: 'mine', label: count('Mine', n?.mine) },
		{ value: 'unassigned', label: count('Unassigned', n?.unassigned) }
	]);
	const pick = (key: string, value: string, name: string, now: string, gap = false): MenuItem => ({ label: name, checked: now === value, gap, onclick: () => setParam(key, value) });
	const more = $derived<MenuItem[]>([
		pick('scope', '', 'Open cases', f.scope === 'open' ? '' : f.scope),
		pick('scope', 'all', 'All, with closed', f.scope),
		pick('sla', f.sla ? '' : 'breached', count('SLA breached', n?.breached), f.sla ? '' : 'breached', true),
		...['', 'critical', 'high', 'medium', 'low'].map((s, i) => pick('severity', s, s ? label(s) : 'Any severity', f.severity, i === 0))
	]);

	const id = (c: CaseRow) => c.caseKey || c.sessionId;
	const cols: Col<CaseRow>[] = $derived([
		{ label: 'Case', width: 32, text: (c) => c.title || id(c) },
		{ label: 'Key', width: 11, mono: true, text: (c) => c.caseKey },
		{ label: 'Phase', width: 11, status: true, text: (c) => c.phase },
		{ label: 'Severity', width: 9, status: true, text: (c) => c.severity, sort: (c) => ['critical', 'high', 'medium', 'low', ''].indexOf(c.severity ?? '') },
		{ label: 'SLA', width: 15, status: true, tone: (c) => (c.slaBreached ? 'bad' : c.slaHeld ? 'warning' : undefined), text: (c) => c.slaBadge?.replace(/^SLA · /, ''), sort: (c) => (c.slaBreached ? 0 : 1) },
		{ label: 'Now', width: 12, status: true, text: (c) => (c.running ? 'running' : c.needsEngineer ? 'needs engineer' : undefined) },
		{ label: 'PR', width: 11, status: true, tone: (c) => (c.prChecksFailing ? 'bad' : undefined), text: (c) => (c.prNumber ? `#${c.prNumber} ${c.prChecksFailing ? 'CI failing' : (c.prState ?? '').toLowerCase()}` : undefined) },
		{ label: 'Customer ref', width: 11, text: (c) => c.customerRef, list: false },
		{ label: 'Owner', width: 10, text: (c) => c.engineerName || c.ownerName },
		...(project ? [] : [{ label: 'Project', width: 10, text: (c: CaseRow) => c.project }]),
		{ label: 'Updated', width: 10, text: (c) => ago(c.updatedAt, true), sort: (c) => -Date.parse(c.updatedAt || '1970-01-01') }
	]);
	const sel = $derived(param('sel'));
</script>

{#snippet controls()}
	{#if !project}<ProjectPick />{/if}
	<Pop label="Phase" options={phases} value={f.phase} onpick={(v) => setParam('phase', v)} />
	<Pop label="Owner" options={owners} value={f.owner} onpick={(v) => setParam('owner', v)} />
{/snippet}

<Page
	title="Cases"
	subtitle={project}
	back={device.phone ? (project ? path('projects', project) : '/more') : undefined}
	flush
	{controls}
	sideOpen={!!sel}
	status={n ? `${plural(n.cases.length, 'case')} shown, ${n.openTotal ?? 0} open` : ' '}
>
	{#snippet actions()}
		<Menu items={more} icon="filter" label="Filter cases" />
		{#if project && me.canCase(project)}<Act icon="plus" label="New case" primary quiet={device.pad} href={to(path('projects', project, 'cases', 'new'))} />{/if}
	{/snippet}
	{#snippet side()}
		{#if sel}{#key sel}<CaseView id={sel} pane />{/key}{:else}<Empty icon="cases" title="No case selected" />{/if}
	{/snippet}
	<State of={list}>
		{#snippet children(data)}
			{#if data.cases.length}
				<Board label="Cases" rows={data.cases} {cols} key={id} href={(c) => path('cases', id(c))} selected={sel} onselect={(k) => setParam('sel', k)} min={1180} />
			{:else}
				<Empty icon="cases" title="No cases" text={data.total ? 'Change the filter to see others.' : 'Cases filed here or from Discord show up in this list.'} />
			{/if}
		{/snippet}
	</State>
</Page>
