<script lang="ts">
	import { path, withQuery } from '#lib/api.ts';
	import { ago, sha7 } from '#lib/format.ts';
	import { me } from '#lib/me.svelte.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { ChecksList, ChecksRun } from '#lib/types.ts';
	import { Btn, type Col } from '#lib/ui/index.ts';
	import { took } from './checks.ts';
	import ChecksRunView from './ChecksRunView.svelte';
	import RecordBoard from './RecordBoard.svelte';

	let { project }: { project: string } = $props();
	const list = new Resource<ChecksList>(() => path('projects', project, 'checks'), { live: ['checks', 'config'] });
	const failed = (r: ChecksRun) => r.checks.filter((c) => c.status === 'failed').map((c) => c.name);
	const cols: Col<ChecksRun>[] = [
		{ label: 'Pull request', width: 42, text: (r) => r.title || `${r.repo}#${r.number}` },
		{ label: 'Number', width: 14, mono: true, text: (r) => `${r.repo}#${r.number}`, sort: (r) => r.number },
		{ label: 'Result', width: 12, status: true, text: (r) => r.status },
		{ label: 'Failed', width: 14, text: (r) => failed(r).join(', ') || undefined },
		{ label: 'Commit', width: 9, mono: true, text: (r) => sha7(r.sha), list: false },
		{ label: 'Took', width: 8, text: (r) => took(r.seconds) },
		{ label: 'When', width: 10, text: (r) => ago(r.queuedAt, true), sort: (r) => -Date.parse(r.queuedAt) }
	];
</script>

{#snippet controls()}
	{#if list.data && !list.data.enabled && me.isAdmin}<Btn href={withQuery(path('projects', project, 'settings'), { pane: 'general' })}>Settings</Btn>{/if}
{/snippet}

<RecordBoard title="Checks" one="check run" icon="check" {project} of={list} rows={(d) => d.runs} {cols} key={(r) => r.id} href={(r) => path('projects', project, 'checks', r.id)} {controls} empty="Nothing was checked yet. A pull request needs a .grokwork/checks.yaml in its commit.">
	{#snippet above(d)}
		{#if !d.enabled}<p class="top">Checks on this server are turned off for this project.</p>
		{:else if d.waiting}<p class="top">{d.waiting}</p>{/if}
	{/snippet}
	{#snippet detail(id)}<ChecksRunView {project} {id} pane />{/snippet}
</RecordBoard>

<style>
	.top {
		padding: 12px 16px;
		color: var(--sec);
	}
</style>
