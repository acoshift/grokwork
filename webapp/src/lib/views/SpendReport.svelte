<script lang="ts">
	import { path } from '#lib/api.ts';
	import { device } from '#lib/device.svelte.ts';
	import { ago, cost, person, plural, title, tokens } from '#lib/format.ts';
	import { me } from '#lib/me.svelte.ts';
	import { sessionPath, to } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { SpendReport, SpendReportRow } from '#lib/types.ts';
	import { Board, Empty, Page, State, type Col } from '#lib/ui/index.ts';
	import Tiles from './Tiles.svelte';

	let { project = '' }: { project?: string } = $props();
	const report = new Resource<SpendReport>(() => (project ? path('projects', project, 'spend') : '/spend'), { live: ['history'] });

	const name = (r: SpendReportRow) => person(title(r.label, r.key));
	const month = (r: SpendReportRow) => new Intl.DateTimeFormat('en', { month: 'long', year: 'numeric', timeZone: 'UTC' }).format(new Date(r.key + '-01T00:00:00Z'));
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
						<Board label={heading} {rows} cols={c as Col<SpendReportRow>[]} key={(x) => x.key ?? ''} href={heading === 'By session' ? (x) => sessionPath(x.key ?? '') : heading === 'By project' ? (x) => path('projects', x.key ?? '', 'spend') : undefined} />
					</section>
				{/if}
			{/each}
			{#if !r.total.turns}<Empty icon="spend" title="No billed turns yet" />{/if}
		{/snippet}
	</State>
</Page>

<style>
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
