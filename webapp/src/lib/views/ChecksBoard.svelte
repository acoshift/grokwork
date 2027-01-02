<script lang="ts">
	import { path, withQuery } from '#lib/api.ts';
	import { ago, sha7 } from '#lib/format.ts';
	import { me } from '#lib/me.svelte.ts';
	import { to } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { ChecksList, ChecksRun } from '#lib/types.ts';
	import { Act, type Col } from '#lib/ui/index.ts';
	import { checksOf, checksResult, checksTone, took } from './checks.ts';
	import ChecksRunView from './ChecksRunView.svelte';
	import RecordBoard from './RecordBoard.svelte';

	let { project }: { project: string } = $props();
	const list = new Resource<ChecksList>(() => path('projects', project, 'checks'), { live: ['checks', 'config'] });
	const cols: Col<ChecksRun>[] = [
		{ label: 'Change', width: 42, text: (r) => r.title || checksOf(r) },
		{ label: 'Result', width: 17, status: true, text: checksResult, tone: checksTone },
		{ label: 'Of', width: 15, text: checksOf, sort: (r) => r.number },
		{ label: 'Commit', width: 9, mono: true, text: (r) => (r.session ? undefined : sha7(r.sha)), list: false },
		{ label: 'Took', width: 8, text: (r) => took(r.seconds) },
		{ label: 'When', width: 9, text: (r) => ago(r.queuedAt, true), sort: (r) => -Date.parse(r.queuedAt) }
	];
</script>

{#snippet actions()}
	{#if me.isAdmin}<Act icon="config" label="Settings" href={to(withQuery(path('projects', project, 'settings'), { pane: 'checks' }))} />{/if}
{/snippet}

<RecordBoard title="Checks" one="check run" icon="check" {project} of={list} rows={(d) => d.runs} {cols} key={(r) => r.id} href={(r) => path('projects', project, 'checks', r.id)} {actions} empty="Nothing was checked yet. A pull request needs a .grokwork/checks.yaml in its commit.">
	{#snippet above(d)}
		{#if !d.enabled}<p class="sec">Checks of pull requests are turned off for this project.</p>
		{:else if d.waiting}<p class="sec">{d.waiting}</p>{/if}
	{/snippet}
	{#snippet detail(id)}<ChecksRunView {project} {id} pane />{/snippet}
</RecordBoard>
