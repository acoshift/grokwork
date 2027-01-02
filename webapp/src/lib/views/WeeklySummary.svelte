<script lang="ts">
	import { post, withQuery } from '#lib/api.ts';
	import { device } from '#lib/device.svelte.ts';
	import { ago, plural, refName } from '#lib/format.ts';
	import { me } from '#lib/me.svelte.ts';
	import { param, prPath, setParam, to } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { ShipBoard, WeeklyMerge, WeeklyNumbers, WeeklyRow, WeeklySummary, WeeklyWait } from '#lib/types.ts';
	import { Board, Btn, Empty, Menu, Page, Pop, Row, Section, State, Toggle, WorkRow, type Col, type MenuItem } from '#lib/ui/index.ts';
	import { act } from '#lib/ui/dialogs.svelte.ts';
	import { merging, type Work } from '#lib/slashes.ts';
	import ProjectPick from './ProjectPick.svelte';
	import ShipRows from './ShipRows.svelte';
	import { usd } from './spend.ts';

	const project = $derived(param('project'));
	const summary = new Resource<WeeklySummary>(() => withQuery('/weekly', { week: param('week'), project }), { live: ['history', 'ship', 'config'] });
	// The summary only counts what waits. The ship board knows which ones they are, and has the
	// ones too that somebody asked to merge already.
	const waiting = new Resource<ShipBoard>(() => (summary.data?.readyNow ? withQuery('/ship', { project, state: 'ready' }) : null), { live: ['ship'] });

	// Weeks are Monday to Sunday in UTC, like the months of the spend page.
	const DAY = 86400_000;
	const iso = (t: number) => new Date(t).toISOString().slice(0, 10);
	const day = new Intl.DateTimeFormat('en', { day: 'numeric', month: 'short', timeZone: 'UTC' });
	const monday = (t: number) => iso(t - ((new Date(t).getUTCDay() + 6) % 7) * DAY);
	const thisWeek = monday(Date.now());
	const from = $derived(summary.data?.from ?? (param('week') || thisWeek));
	const shift = (week: string, n: number) => iso(Date.parse(week) + n * 7 * DAY);
	const name = (week: string) => `${day.format(Date.parse(week))} to ${day.format(Date.parse(week) + 6 * DAY)}`;
	const weeks = Array.from({ length: 12 }, (_, i) => {
		const week = shift(thisWeek, -i);
		return { value: week, label: i ? name(week) : 'This week' };
	});
	const options = $derived(weeks.some((w) => w.value === from) ? weeks : [...weeks, { value: from, label: name(from) }]);
	const pick = (week: string) => setParam('week', week >= thisWeek ? undefined : week);

	const weekMenu = $derived<MenuItem[]>([
		{ label: 'Week before', onclick: () => pick(shift(from, -1)) },
		{ label: 'Week after', disabled: from >= thisWeek, onclick: () => pick(shift(from, 1)) },
		...options.map((w, i) => ({ label: w.label, checked: w.value === from, gap: !i, onclick: () => pick(w.value) }))
	]);
	const projects = $derived(me.who?.projects ?? []);
	const projectMenu = $derived<MenuItem[]>(
		projects.length > 1 ? [{ label: 'All projects', checked: !project, onclick: () => setParam('project', undefined) }, ...projects.map((p) => ({ label: p, checked: p === project, onclick: () => setParam('project', p) }))] : []
	);

	async function setNotice(on: boolean) {
		await act(() => post('/weekly/notice', { on }), on ? 'You get a summary of all your projects in your inbox every Monday.' : 'You get no weekly summary in your inbox.');
		await summary.reload();
	}

	/** A part is not known, so the number is the least that it can be. */
	const least = (minimum: boolean, text: string) => (minimum ? text + ' or more' : text);
	function span(s: number) {
		const d = Math.floor(s / 86400),
			h = Math.floor(s / 3600),
			m = Math.floor(s / 60);
		if (d) return h % 24 ? `${d}d ${h % 24}h` : `${d}d`;
		if (h) return m % 60 ? `${h}h ${m % 60}m` : `${h}h`;
		return m ? `${m}m` : 'under 1m';
	}
	const merged = (r: WeeklyNumbers) => least(r.undated > 0, String(r.merged));
	const wait = (w: WeeklyWait) => (w.count ? least(w.minimum, span(w.typical)) : '');
	const rework = (r: WeeklyNumbers) => (r.runs ? `${least(r.reworkMinimum, String(r.rework))} of ${r.runs}` : '');
	const unknownCost = (r: WeeklyNumbers) => r.unpriced + r.unreported > 0;
	const spent = (r: WeeklyNumbers) => (r.priced ? least(unknownCost(r), usd(r.dollars)) : unknownCost(r) ? 'Not known' : '$0.00');
	const waits = (w: WeeklyWait) => `Longest ${span(w.longest)}, ${span(w.total)} in total.`;
	const sentence = (...parts: (string | false | 0 | undefined)[]) => parts.filter(Boolean).join(' ');

	interface Metric {
		title: string;
		value: (r: WeeklyNumbers) => string;
		/** What the number is, in one line. */
		means: string;
		detail?: (r: WeeklyRow) => string;
	}
	const metrics: Metric[] = [
		{
			title: 'Pull requests merged',
			value: merged,
			means: 'In this week.',
			detail: (r) =>
				sentence(
					r.shipped > 0 && `${plural(r.shipped, 'session')} shipped without one.`,
					r.undated > 0 && `${plural(r.undated, 'more merged pull request')} ${r.undated === 1 ? 'has' : 'have'} no recorded date and may belong here.`
				)
		},
		{
			title: 'Wait for a merge',
			value: (r) => wait(r.toMerge),
			means: 'From ready to merged, or to the request to merge.',
			detail: (r) => (r.toMerge.count ? `${waits(r.toMerge)} Known for ${r.toMerge.count} of ${r.merged}.` : r.merged ? `Known for none of ${r.merged}.` : '')
		},
		{
			title: 'Wait for a person',
			value: (r) => wait(r.toReply),
			means: 'From an agent’s answer to the next message.',
			detail: (r) => (r.toReply.count ? `${waits(r.toReply)} ${plural(r.toReply.count, 'reply', 'replies')}.` : '')
		},
		{
			title: 'Work done again',
			value: rework,
			means: 'Runs on code whose pull request was open already.',
			detail: (r) => (r.reworkMinimum ? 'Some pull requests have no recorded dates, so there can be more.' : '')
		},
		{
			title: 'Spend',
			value: spent,
			means: 'What agent runs cost.',
			detail: (r) =>
				sentence(
					r.unpriced > 0 && `${plural(r.unpriced, 'run')} used a model without a complete price.`,
					r.unreported > 0 && `${plural(r.unreported, 'run')} did not report what they used.`
				)
		}
	];
	const before = (s: WeeklySummary) => (s.current ? 'Last week' : 'Week before');
	const cols: Col<WeeklyRow>[] = [
		{ label: 'Project', width: 20, text: (r) => r.project },
		{ label: 'Merged', width: 13, text: merged, sort: (r) => -r.merged },
		{ label: 'Wait for a merge', width: 17, text: (r) => wait(r.toMerge), sort: (r) => -r.toMerge.typical },
		{ label: 'Wait for a person', width: 17, text: (r) => wait(r.toReply), sort: (r) => -r.toReply.typical },
		{ label: 'Work done again', width: 16, text: rework, sort: (r) => -r.rework },
		{ label: 'Spend', width: 17, text: spent, sort: (r) => -r.dollars }
	];
	const inList = (r: WeeklyRow) =>
		[
			`${merged(r)} merged`,
			r.toMerge.count && `merge wait ${wait(r.toMerge)}`,
			r.toReply.count && `reply wait ${wait(r.toReply)}`,
			r.rework && `${rework(r)} runs done again`,
			spent(r) === 'Not known' ? 'cost not known' : spent(r)
		]
			.filter(Boolean)
			.join(', ');
	const SHOWN = 20;
	const WAITING = 5;
	let all = $state(false);
	const key = (m: WeeklyMerge) => `${m.project}/${m.owner}/${m.repo}/${m.number}`;
	const done: Work = { steps: ['done', 'done', 'done', 'done'], text: 'Merged', tone: 'neutral' };
	const title = $derived(from >= thisWeek ? 'This week' : name(from));
	const subtitle = $derived([from >= thisWeek ? `${day.format(Date.parse(from))} to now` : 'Weekly summary', project || 'all projects'].join(', '));
</script>

{#snippet controls()}
	<Btn icon="back" label="Week before" onclick={() => pick(shift(from, -1))} />
	<Pop label="Week" {options} value={from} onpick={pick} />
	<Btn icon="chev" label="Week after" disabled={from >= thisWeek} onclick={() => pick(shift(from, 1))} />
	<ProjectPick />
{/snippet}
{#snippet actions()}
	<Menu icon="history" label="Choose a week" items={weekMenu} />
	<Menu icon="filter" label="Choose a project" items={projectMenu} />
{/snippet}

<Page {title} {subtitle} back={device.phone ? '/more' : undefined} controls={device.mac ? controls : undefined} actions={device.mac ? undefined : actions}>
	<State of={summary}>
		{#snippet children(s)}
			{#if s.total.empty && !s.total.undated && !s.readyNow}
				<Empty title="Nothing happened" text="No merges, agent runs, or costs are recorded for this week." />
			{:else}
				<div>
					<dl>
						{#each metrics as m (m.title)}
							<div class="figure">
								<dt>{m.title}</dt>
								<dd class="value">{m.value(s.total) || 'No record'}</dd>
								<dd class="before">{before(s)} {(!s.total.before.empty && m.value(s.total.before)) || 'no record'}</dd>
								<dd class="means">{m.means}</dd>
								{#if m.detail?.(s.total)}<dd class="detail">{m.detail(s.total)}</dd>{/if}
							</div>
						{/each}
					</dl>
					<p class="foot">Weeks run from Monday to Sunday in UTC.{#if s.current}{' '}Last week is counted up to the same moment.{/if} “Or more” means that a part is not known. A wait is the middle one of all waits. Private chats and deleted sessions count only in the spend.</p>
				</div>
				{#if s.readyNow}
					{const rows = $derived((waiting.data?.rows ?? []).filter((r) => !merging(r.mergeJob)).slice(0, WAITING))}
					<Section title="Waiting for a merge now" count={s.readyNow}>
						<ShipRows {rows} />
						{#if rows.length < s.readyNow}<Row title={rows.length ? `Show all ${s.readyNow}` : 'Show them'} href={to('/ship', { state: 'ready', project })} />{/if}
					</Section>
				{/if}
				{#if !project && s.projects.length}
					<Section title="By project">
						{#if device.mac}<Board label="By project" rows={s.projects} {cols} key={(r) => r.project} min={820} />
						{:else}{#each s.projects as r (r.project)}<Row title={r.project} sub={inList(r)} />{/each}{/if}
					</Section>
				{/if}
				{#if s.merges.length}
					<Section title="Merged pull requests" count={s.merges.length}>
						{#each all ? s.merges : s.merges.slice(0, SHOWN) as m (key(m))}
							<WorkRow title={m.title || refName(m.repo, m.number)} href={to(prPath(m.owner, m.repo, m.number))} work={done} where={refName(m.repo, m.number)} when={ago(m.at, true)} />
						{/each}
					</Section>
					{#if !all && s.merges.length > SHOWN}<div><Btn onclick={() => (all = true)}>Show all {s.merges.length}</Btn></div>{/if}
				{/if}
			{/if}
			{#if s.notice.available}
				<div class="toggle"><Toggle label="Tell me every Monday" help="A summary of all your projects, in your inbox." bind:checked={() => s.notice.on, (on) => void setNotice(on)} /></div>
			{/if}
		{/snippet}
	</State>
</Page>

<style>
	dl {
		margin-right: calc(-1 * var(--bleed));
	}
	.figure {
		display: grid;
		grid-template: 'name value' auto 'means before' auto 'detail detail' auto / minmax(0, 1fr) auto;
		align-items: baseline;
		gap: 1px 14px;
		padding: 12px var(--bleed) 12px 0;
	}
	.figure + .figure {
		border-top: 1px solid var(--line);
	}
	dt {
		grid-area: name;
		font-weight: 500;
	}
	.value {
		grid-area: value;
		font-size: 22px;
		line-height: 28px;
		font-weight: 700;
		letter-spacing: -0.01em;
		text-align: right;
	}
	.before {
		grid-area: before;
		font-size: 13px;
		line-height: 18px;
		text-align: right;
		color: var(--sec);
	}
	.means {
		grid-area: means;
		font-size: var(--sub);
		line-height: 20px;
		color: var(--sec);
	}
	.detail {
		grid-area: detail;
		padding-top: 2px;
		font-size: 13px;
		line-height: 18px;
		color: var(--sec);
	}
	.foot {
		padding-top: 8px;
		font-size: 13px;
		line-height: 18px;
		color: var(--sec);
	}
	.toggle {
		max-width: 560px;
	}
	/* Room for the figures side by side. */
	:global(:is([data-ui='mac'], [data-ui='pad'])) dl {
		display: grid;
		grid-template-columns: repeat(auto-fit, minmax(230px, 1fr));
		gap: 26px 40px;
		margin-right: 0;
	}
	:global(:is([data-ui='mac'], [data-ui='pad'])) .figure {
		display: block;
		padding: 0;
		border: 0;
	}
	:global(:is([data-ui='mac'], [data-ui='pad'])) :is(.value, .before) {
		text-align: left;
	}
	:global(:is([data-ui='mac'], [data-ui='pad'])) .value {
		font-size: 26px;
		line-height: 34px;
	}
	:global(:is([data-ui='mac'], [data-ui='pad'])) .means {
		padding-top: 4px;
		line-height: 18px;
	}
	:global(:is([data-ui='mac'], [data-ui='pad'])) .foot {
		padding-top: 18px;
	}
</style>
