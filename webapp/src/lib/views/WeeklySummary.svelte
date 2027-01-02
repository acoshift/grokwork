<script lang="ts">
	import { post, withQuery } from '#lib/api.ts';
	import { device } from '#lib/device.svelte.ts';
	import { ago, plural } from '#lib/format.ts';
	import { param, prPath, setParam, to } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { WeeklyMerge, WeeklyNumbers, WeeklyRow, WeeklySummary, WeeklyWait } from '#lib/types.ts';
	import { Board, Btn, Empty, Menu, Page, Pop, Row, Section, State, type Col } from '#lib/ui/index.ts';
	import ProjectPick from './ProjectPick.svelte';
	import Tiles from './Tiles.svelte';

	const project = $derived(param('project'));
	const summary = new Resource<WeeklySummary>(() => withQuery('/weekly', { week: param('week'), project }), { live: ['history', 'ship', 'config'] });

	// Weeks are Monday to Sunday in UTC, like the months of the spend page.
	const DAY = 86400_000;
	const iso = (t: number) => new Date(t).toISOString().slice(0, 10);
	const day = new Intl.DateTimeFormat('en-GB', { day: 'numeric', month: 'short', timeZone: 'UTC' });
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

	const setNotice = (on: boolean) => async () => {
		await post('/weekly/notice', { on });
		await summary.reload();
	};

	const least = (minimum: boolean, text: string) => (minimum ? '≥ ' + text : text);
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
	const spent = (r: WeeklyNumbers) => (r.priced ? least(unknownCost(r), '$' + r.dollars.toFixed(2)) : unknownCost(r) ? 'Not known' : '$0.00');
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
			title: 'Merged',
			value: merged,
			means: 'Pull requests merged in this week.',
			detail: (r) =>
				sentence(
					r.shipped > 0 && `${plural(r.shipped, 'session')} shipped without one.`,
					r.undated > 0 && `${plural(r.undated, 'more merged pull request')} ${r.undated === 1 ? 'has' : 'have'} no recorded date and may belong here.`
				)
		},
		{
			title: 'Wait for a merge',
			value: (r) => wait(r.toMerge),
			means: 'Typical time from the last commit being ready to merge until a person merged it or asked for the merge.',
			detail: (r) => (r.toMerge.count ? `${waits(r.toMerge)} Known for ${r.toMerge.count} of ${r.merged}.` : r.merged ? `Known for none of ${r.merged}.` : '')
		},
		{
			title: 'Wait for a reply',
			value: (r) => wait(r.toReply),
			means: 'Typical time from the end of an agent run until a person wrote again in the same session.',
			detail: (r) => (r.toReply.count ? `${waits(r.toReply)} ${plural(r.toReply.count, 'reply', 'replies')}.` : '')
		},
		{
			title: 'Rework',
			value: rework,
			means: 'Agent runs on code whose session already had an open pull request, out of all runs on code.',
			detail: (r) => (r.reworkMinimum ? 'Some pull requests have no recorded dates, so there can be more.' : '')
		},
		{
			title: 'Spend',
			value: spent,
			means: 'What agent runs in this week cost, from the same records as the Spend page.',
			detail: (r) =>
				sentence(
					r.unpriced > 0 && `${plural(r.unpriced, 'run')} used a model without a complete price.`,
					r.unreported > 0 && `${plural(r.unreported, 'run')} did not report what they used.`
				)
		}
	];
	const before = (s: WeeklySummary) => (s.current ? 'By this time last week' : 'The week before');
	const cols: Col<WeeklyRow>[] = [
		{ label: 'Project', width: 25, text: (r) => r.project },
		{ label: 'Merged', width: 13, text: merged, sort: (r) => -r.merged, list: (r) => `${merged(r)} merged` },
		{ label: 'Wait for a merge', width: 16, text: (r) => wait(r.toMerge), sort: (r) => -r.toMerge.typical, list: (r) => (r.toMerge.count ? `merge wait ${wait(r.toMerge)}` : undefined) },
		{ label: 'Wait for a reply', width: 16, text: (r) => wait(r.toReply), sort: (r) => -r.toReply.typical, list: (r) => (r.toReply.count ? `reply wait ${wait(r.toReply)}` : undefined) },
		{ label: 'Rework', width: 14, text: rework, sort: (r) => -r.rework, list: (r) => (r.runs ? `rework ${rework(r)}` : undefined) },
		{ label: 'Spend', width: 16, text: spent, sort: (r) => -r.dollars, list: (r) => (spent(r) === 'Not known' ? 'cost not known' : spent(r)) }
	];
	const SHOWN = 20;
	let all = $state(false);
	const key = (m: WeeklyMerge) => `${m.project}/${m.owner}/${m.repo}/${m.number}`;
</script>

{#snippet controls()}
	<Btn icon="back" label="Week before" onclick={() => pick(shift(from, -1))} />
	<Pop label="Week" {options} value={from} onpick={pick} />
	<Btn icon="chev" label="Week after" disabled={from >= thisWeek} onclick={() => pick(shift(from, 1))} />
	<ProjectPick />
{/snippet}

{#snippet actions()}
	{#if summary.data?.notice.available}
		{const on = $derived(summary.data.notice.on)}
		<Menu
			icon="bell"
			label="Weekly summary notice"
			items={[
				{ label: 'Send me this every Monday', checked: on, done: 'You get a summary of all your projects in your inbox every Monday.', onclick: setNotice(true) },
				{ label: 'Do not send it', checked: !on, done: 'You get no weekly summary in your inbox.', onclick: setNotice(false) }
			]}
		/>
	{/if}
{/snippet}

<Page title="Weekly summary" subtitle={project} back={device.phone ? '/more' : undefined} {controls} {actions}>
	<State of={summary}>
		{#snippet children(s)}
			{#if s.total.empty && !s.total.undated && !s.readyNow}
				<Empty icon="history" title="Nothing happened" text="No merges, agent runs, or costs are recorded for this week." />
			{:else}
				<Tiles tiles={metrics.map((m) => ({ label: m.title, value: m.value(s.total) || '—' }))} />
				{#if s.readyNow}
					<Section>
						<Row icon="ship" title="{plural(s.readyNow, 'pull request')} {s.readyNow === 1 ? 'waits' : 'wait'} for a merge now" href={to('/ship', { state: 'ready', project })} />
					</Section>
				{/if}
				{#if !project && s.projects.length}
					<Section title="By project">
						<Board label="By project" rows={s.projects} {cols} key={(r) => r.project} min={820} />
					</Section>
				{/if}
				<Section title="What the numbers mean" foot="Weeks run from Monday to Sunday in UTC. “≥” means at least: a part is not known. Typical is the middle value. Private chats and deleted sessions count only in the spend.">
					{#each metrics as m (m.title)}
						{const more = $derived(m.detail?.(s.total))}
						<Row title={m.title} trail={m.value(s.total) || '—'}>
							<span class="sec">{m.means}</span>
							{#if more}<span class="sec">{more}</span>{/if}
							<span class="sec">{before(s)}: {(!s.total.before.empty && m.value(s.total.before)) || 'no record'}</span>
						</Row>
					{/each}
				</Section>
				{#if s.merges.length}
					<Section title="Merged pull requests">
						{#each all ? s.merges : s.merges.slice(0, SHOWN) as m (key(m))}
							<Row title={m.title || `#${m.number}`} href={to(prPath(m.owner, m.repo, m.number))}>
								{#snippet meta()}
									<span class="mono">#{m.number}</span>
									{#if !project}<span>{m.project}</span>{/if}
									<span>{ago(m.at)}</span>
								{/snippet}
							</Row>
						{/each}
					</Section>
					{#if !all && s.merges.length > SHOWN}<div><Btn onclick={() => (all = true)}>Show all {s.merges.length}</Btn></div>{/if}
				{/if}
			{/if}
		{/snippet}
	</State>
</Page>

<style>
	.sec {
		font-size: 13px;
		line-height: 18px;
	}
</style>
