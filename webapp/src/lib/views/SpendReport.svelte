<script lang="ts">
	import { path, withQuery } from '#lib/api.ts';
	import { device } from '#lib/device.svelte.ts';
	import { ago, cost, person, plural, title, tokens } from '#lib/format.ts';
	import { me } from '#lib/me.svelte.ts';
	import { sessionPath, to } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { SpendLimit, SpendReport, SpendReportRow } from '#lib/types.ts';
	import { Board, Btn, Empty, Page, Section, State, type Col } from '#lib/ui/index.ts';
	import Tiles from './Tiles.svelte';

	let { project = '' }: { project?: string } = $props();
	const report = new Resource<SpendReport>(() => (project ? path('projects', project, 'spend') : '/spend'), { live: ['history', 'config'] });

	const name = (r: SpendReportRow) => person(title(r.label, r.key));
	const month = (r: SpendReportRow) => new Intl.DateTimeFormat('en', { month: 'long', year: 'numeric', timeZone: 'UTC' }).format(new Date(r.key + '-01T00:00:00Z'));
	const usd = (n: number) => '$' + n.toFixed(2);
	const day = (at: string) => new Intl.DateTimeFormat('en', { day: 'numeric', month: 'long', timeZone: 'UTC' }).format(new Date(at));
	const settings = $derived(withQuery(path('projects', project, 'settings'), { pane: 'general' }));
	function outcome(l: SpendLimit) {
		if (l.atLimit === 'warn') return `This is only a warning: work ${l.reached ? 'goes on' : 'goes on after it'}. The count starts again on ${day(l.resetsAt)} (UTC).`;
		if (l.reached) return `New agent work is stopped until an admin raises the limit, or until ${day(l.resetsAt)} (UTC).`;
		return `At the limit, new agent work stops. The count starts again on ${day(l.resetsAt)} (UTC).`;
	}
	function missing(l: SpendLimit) {
		const why = [
			l.unpriced ? `${plural(l.unpriced, 'run')} on ${l.unpricedModels.map((m) => m || 'an unnamed model').join(', ')}, which ${l.unpricedModels.length === 1 ? 'has' : 'have'} no complete price` : '',
			l.unreported ? `${plural(l.unreported, 'run')} that did not report what they used` : ''
		].filter(Boolean);
		return `The real total is higher. Not counted: ${why.join(', and ')}.`;
	}
	const cols = (first: string, text = name): Col<SpendReportRow>[] => [
		{ label: first, width: 34, text, sort: first === 'Month' ? (r) => r.key ?? '' : undefined },
		{ label: 'Cost', width: 12, text: cost, sort: (r) => -(r.dollars ?? 0) },
		{ label: 'Tokens', width: 11, text: (r) => tokens(r.tokens), sort: (r) => -(r.tokens ?? 0), list: (r) => `${tokens(r.tokens)} tokens` },
		{ label: 'Turns', width: 9, text: (r) => String(r.turns ?? 0), sort: (r) => -(r.turns ?? 0), list: false },
		{ label: 'Models', width: 24, text: (r) => r.models?.join(', '), list: false },
		{ label: 'Last', width: 10, text: (r) => ago(r.lastAt, true), sort: (r) => -Date.parse(r.lastAt || '1970-01-01') }
	];
</script>

<Page title="Spend" subtitle={project} back={device.phone ? (project ? path('projects', project) : '/more') : undefined}>
	<State of={report}>
		{#snippet children(r)}
			{#if r.limit}
				{const l = $derived(r.limit)}
				<Section title={`Limit for ${month({ key: l.month })}`} padded>
					<p class={['used', 'nums', { del: l.reached }]}>{l.minimum ? 'At least ' : ''}{usd(l.usedUsd)} of {usd(l.limitUsd)} used</p>
					<progress class={{ full: l.reached }} max="100" value={Math.min(l.percent, 100)} aria-label="Used of the limit">{l.percent}%</progress>
					<p class="sec">{outcome(l)}</p>
					{#if l.minimum}<p class="warn">{missing(l)}</p>{/if}
					{#if me.isAdmin}<div><Btn href={settings}>Change limit</Btn></div>{/if}
				</Section>
			{:else if project && me.isAdmin}
				<p class="sec">This project has no spending limit. <a href={to(settings)}>Set one</a></p>
			{/if}
			<Tiles tiles={[{ label: 'Cost', value: cost(r.total) }, { label: 'Tokens', value: tokens(r.total.tokens) }, { label: 'Turns', value: r.total.turns ?? 0 }]} />
			{#if r.total.turns}
				<p class="sec">
					{tokens(r.total.input)} in, {tokens(r.total.cacheRead)} read from cache, {tokens(r.total.cacheCreation)} written to cache, {tokens(r.total.output)} out. {plural(r.total.priced, 'turn')} priced, {r.total.unpriced ?? 0} not. Last run {ago(r.total.lastAt)}.
				</p>
			{/if}
			{#if r.unpricedModels?.length}
				<p class="sec">
					{r.total.priced ? `Costs leave out turns on ${r.unpricedModels.map((m) => m || 'an unnamed model').join(', ')}, which have no complete price.` : 'No model has a price yet, so this shows tokens only.'}
					{#if me.isAdmin}<a href={to('/config', { pane: 'prices' })}>Set prices</a>{/if}
				</p>
			{/if}
			{#each [['By month', r.byMonth, cols('Month', month)], ['By project', project ? [] : r.byProject, cols('Project')], ['By person', r.byActor, cols('Person')], ['By session', r.bySession, project ? cols('Session') : cols('Session').toSpliced(4, 1, { label: 'Project', width: 24, text: (x) => x.project })]] as const as [heading, rows, c] (heading)}
				{#if rows?.length}
					<section>
						<h2>{heading}</h2>
						<Board label={heading} {rows} cols={c as Col<SpendReportRow>[]} key={(x) => x.key ?? ''} href={heading === 'By session' ? (x) => x.url ?? sessionPath(x.key ?? '') : heading === 'By project' ? (x) => path('projects', x.key ?? '', 'spend') : undefined} />
					</section>
				{/if}
			{/each}
			{#if !r.total.turns}<Empty icon="spend" title="No billed turns yet" />{/if}
		{/snippet}
	</State>
</Page>

<style>
	.used {
		font-size: 22px;
		line-height: 28px;
		font-weight: 700;
	}
	progress {
		width: 100%;
		height: 8px;
		accent-color: var(--blue);
	}
	.warn {
		color: var(--orange);
	}
	.full {
		accent-color: var(--red);
	}
	h2 {
		padding: 0 16px 7px;
		font-size: 16px;
		font-weight: 600;
		color: var(--sec);
	}
	:global([data-ui='mac']) h2 {
		padding: 0 0 6px;
		font-size: 13px;
		font-weight: 700;
		color: var(--ink);
	}
	:global([data-ui='mac']) section {
		margin: 0 -18px;
	}
	:global([data-ui='mac']) section h2 {
		padding-left: 18px;
	}
</style>
