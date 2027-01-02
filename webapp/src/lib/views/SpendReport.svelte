<script lang="ts">
	import { path, withQuery } from '#lib/api.ts';
	import { device } from '#lib/device.svelte.ts';
	import { ago, person, plural, title, tokens } from '#lib/format.ts';
	import { me } from '#lib/me.svelte.ts';
	import { sessionPath, to } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { SpendLimit, SpendReport, SpendReportRow } from '#lib/types.ts';
	import { Board, Btn, Empty, FigureBar, KV, Page, Row, Section, State, type Col } from '#lib/ui/index.ts';
	import { money, usd } from './spend.ts';

	let { project = '' }: { project?: string } = $props();
	const report = new Resource<SpendReport>(() => (project ? path('projects', project, 'spend') : '/spend'), { live: ['history', 'config'] });

	// Months are in UTC, like the spending limit's.
	const thisMonth = new Date().toISOString().slice(0, 7);
	const long = new Intl.DateTimeFormat('en', { month: 'long', timeZone: 'UTC' });
	const withYear = new Intl.DateTimeFormat('en', { month: 'long', year: 'numeric', timeZone: 'UTC' });
	const monthName = (key = '') => (key.slice(0, 4) === thisMonth.slice(0, 4) ? long : withYear).format(new Date(key + '-01T00:00:00Z'));
	const day = (at: string) => new Intl.DateTimeFormat('en', { day: 'numeric', month: 'long', timeZone: 'UTC' }).format(new Date(at));
	const name = (r: SpendReportRow) => person(title(r.label, r.key));
	const named = (models: string[] = []) => models.map((m) => m || 'an unnamed model').join(', ');
	const settings = $derived(withQuery(path('projects', project, 'settings'), { pane: 'general' }));
	const prices = to('/config', { pane: 'prices' });

	function outcome(l: SpendLimit) {
		if (l.atLimit === 'warn') return `This is only a warning: work ${l.reached ? 'goes on' : 'goes on after it'}. The count starts again on ${day(l.resetsAt)} (UTC).`;
		if (l.reached) return `New agent work is stopped until an admin raises the limit, or until ${day(l.resetsAt)} (UTC).`;
		return `At the limit, new agent work stops. The count starts again on ${day(l.resetsAt)} (UTC).`;
	}
	function missing(l: SpendLimit) {
		const why = [
			l.unpriced ? `${plural(l.unpriced, 'run')} on ${named(l.unpricedModels)}, which ${l.unpricedModels.length === 1 ? 'has' : 'have'} no complete price` : '',
			l.unreported ? `${plural(l.unreported, 'run')} that did not report what they used` : ''
		].filter(Boolean);
		return `The real total is higher. Not counted: ${why.join(', and ')}.`;
	}

	// A limit's count also knows of runs that did not report what they used.
	const monthly = (r: SpendReportRow, l = report.data?.limit) => {
		const text = money(r);
		return l?.minimum && l.month === r.key && text.startsWith('$') ? 'At least ' + text : text;
	};

	const cols: Col<SpendReportRow>[] = $derived([
		{ label: 'Session', width: project ? 40 : 36, text: name },
		...(project ? [] : [{ label: 'Project', width: 12, text: (r: SpendReportRow) => r.project }]),
		{ label: 'Model', width: project ? 20 : 18, text: (r) => r.models?.join(', ') },
		{ label: 'Tokens', width: 8, text: (r) => tokens(r.tokens), sort: (r) => -(r.tokens ?? 0) },
		{ label: 'Runs', width: 6, text: (r) => String(r.turns ?? 0), sort: (r) => -(r.turns ?? 0) },
		{ label: 'Last', width: 9, text: (r) => ago(r.lastAt, true), sort: (r) => -Date.parse(r.lastAt || '1970-01-01') },
		{ label: 'Cost', width: 11, text: money, sort: (r) => -(r.dollars ?? 0) }
	]);
	const sessionHref = (r: SpendReportRow) => r.url ?? sessionPath(r.key ?? '');

	const SHOWN = 6;
	let open = $state<Record<string, boolean>>({});
</script>

{#snippet actions()}{#if me.isAdmin && !device.phone}<Btn href={prices}>Set prices</Btn>{/if}{/snippet}

<!-- Each bar is beside the largest of its group: by cost, or by tokens while nothing has a price. -->
{#snippet group(heading: string, rows: SpendReportRow[] | undefined, text: (r: SpendReportRow) => string, href?: (r: SpendReportRow) => string, value = money)}
	{#if rows?.length}
		{const priced = $derived(rows.some((r) => r.priced))}
		{const size = (r: SpendReportRow) => (priced ? r.dollars : r.tokens) ?? 0}
		{const top = $derived(Math.max(...rows.map(size)) || 1)}
		<section aria-label={heading}>
			<h2>{heading}</h2>
			{#each open[heading] ? rows : rows.slice(0, SHOWN) as r (r.key)}
				<svelte:element this={href ? 'a' : 'div'} class="figure" href={href ? to(href(r)) : undefined} title={r.models?.join(', ') || undefined}>
					<FigureBar label={text(r)} value={priced ? value(r) : `${tokens(r.tokens)} tokens`} part={size(r) / top} start={[priced && `${tokens(r.tokens)} tokens`, plural(r.turns, 'run')].filter(Boolean).join(', ')} end={ago(r.lastAt, true)} />
				</svelte:element>
			{/each}
			{#if !open[heading] && rows.length > SHOWN}<div class="all"><Btn onclick={() => (open[heading] = true)}>Show all {rows.length}</Btn></div>{/if}
		</section>
	{/if}
{/snippet}

<Page title="Spend" subtitle={project || 'All projects'} back={project ? path('projects', project) : device.phone ? '/more' : undefined} {actions}>
	<State of={report}>
		{#snippet children(r)}
			{const now = $derived<SpendReportRow>(r.byMonth?.find((m) => m.key === thisMonth) ?? { key: thisMonth })}
			{const sum = $derived(monthly(now))}
			{#if r.total.turns}
				<div class="now">
					{#if sum.startsWith('At least ')}<p class="least">At least</p>{/if}
					<p class="sum">{sum.replace('At least ', '')}</p>
					<p class="sec">in {monthName(thisMonth)} so far, {now.turns ? `for ${tokens(now.tokens)} tokens` : 'with no runs yet'}</p>
				</div>
			{:else}
				<Empty title="Nothing spent yet" text="What each agent run costs is added up here." />
			{/if}
			{#if r.limit}
				{const l = $derived(r.limit)}
				<Section title="Limit for {monthName(l.month)}" padded>
					<FigureBar label="{l.minimum ? 'At least ' : ''}{usd(l.usedUsd)} of {usd(l.limitUsd)}" value="{l.minimum && l.percent < 100 ? 'At least ' : ''}{Math.floor(l.percent)}%" part={l.percent / 100} tone={l.reached ? 'bad' : l.percent >= 80 ? 'warning' : undefined} />
					<p class="sec">{outcome(l)}</p>
					{#if l.minimum}<p class="warn">{missing(l)}</p>{/if}
					{#if me.isAdmin}<div><Btn href={to(settings)}>Change limit</Btn></div>{/if}
				</Section>
			{:else if project && me.isAdmin}
				<p class="sec">This project has no spending limit. <a href={to(settings)}>Set one</a></p>
			{/if}
			<div class="groups">
				{@render group('By month', r.byMonth, (x) => monthName(x.key), undefined, (x) => monthly(x))}
				{#if !project}{@render group('By project', r.byProject, name, (x) => path('projects', x.key ?? '', 'spend'))}{/if}
				{@render group('By person', r.byActor, name)}
			</div>
			{#if r.total.turns}
				<div class="note">
					<p class="sec small">
						{#if r.unpricedModels?.length}{r.total.priced ? '“At least” means that a model has no complete price, so the real cost is higher.' : 'No model has a price yet, so the costs are not known.'} Without a complete price: {named(r.unpricedModels)}.{' '}{/if}Runs that did not report what they used are not counted here.
					</p>
					{#if r.unpricedModels?.length && me.isAdmin && device.phone}<div><Btn href={prices}>Set prices</Btn></div>{/if}
				</div>
			{/if}
			{#if r.bySession?.length}
				<Section title="Sessions that cost most">
					{#if device.mac}
						<Board label="Sessions that cost most" rows={r.bySession} {cols} key={(x) => x.key ?? ''} href={sessionHref} min={760} />
					{:else}
						{#each r.bySession as x (x.key)}
							<Row title={name(x)} sub={[!project && x.project, `${tokens(x.tokens)} tokens`, ago(x.lastAt, true)].filter(Boolean).join(', ')} trail={money(x)} href={to(sessionHref(x))} />
						{/each}
					{/if}
				</Section>
			{/if}
			{#if r.total.turns}
				<div class="total">
					<Section title="All time">
						<KV label="Cost" value={money(r.total)} />
						<KV label="Runs" value="{r.total.turns}{r.total.unpriced ? `, ${r.total.unpriced} without a price` : ''}" />
						<KV label="Tokens" value={tokens(r.total.tokens)} />
						<KV label="Sent" value={tokens(r.total.input)} />
						<KV label="From cache" value={tokens(r.total.cacheRead)} />
						<KV label="To cache" value={tokens(r.total.cacheCreation)} />
						<KV label="Written" value={tokens(r.total.output)} />
						<KV label="Last run" value={ago(r.total.lastAt)} />
					</Section>
				</div>
			{/if}
		{/snippet}
	</State>
</Page>

<style>
	.least {
		font-size: 20px;
		line-height: 25px;
		font-weight: 600;
	}
	.sum {
		font-size: 48px;
		line-height: 54px;
		font-weight: 700;
		letter-spacing: -0.03em;
		overflow-wrap: anywhere;
	}
	.groups {
		display: grid;
		grid-template-columns: repeat(auto-fit, minmax(min(260px, 100%), 1fr));
		gap: 26px 48px;
	}
	h2 {
		font-size: 20px;
		line-height: 25px;
		font-weight: 700;
		letter-spacing: -0.01em;
	}
	.figure {
		display: block;
		text-decoration: none;
	}
	.all {
		padding-top: 8px;
	}
	.note {
		display: flex;
		flex-direction: column;
		gap: 12px;
	}
	.warn {
		color: var(--wait);
	}
	.total {
		max-width: 480px;
	}
	:global([data-ui='mac']) h2 {
		font-size: 17px;
		line-height: 22px;
	}
	:global([data-ui='mac']) .sum {
		font-size: 52px;
		line-height: 56px;
	}
	@media (hover: hover) {
		a.figure:hover :global(.grow) {
			text-decoration: underline;
			text-underline-offset: 3px;
		}
	}
</style>
