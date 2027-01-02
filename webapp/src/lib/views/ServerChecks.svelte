<script lang="ts">
	import { path } from '#lib/api.ts';
	import { ago, exact, sha7 } from '#lib/format.ts';
	import { to } from '#lib/nav.ts';
	import type { PRServerChecks } from '#lib/types.ts';
	import { Btn, Row, Section, Status } from '#lib/ui/index.ts';
	import { checksEnded, took } from './checks.ts';

	// The checks of a pull request that run on this server.
	let { checks, project, canRun, onrun, onstop }: { checks: PRServerChecks; project: string; canRun: boolean; onrun: () => Promise<unknown>; onstop: (id: string) => Promise<unknown> } = $props();
	const r = $derived(checks.run);
	const busy = $derived(!!r && !checksEnded(r.status));
	const at = $derived(r ? to(path('projects', project, 'checks', r.id)) : undefined);
</script>

<Section title="Checks on this server" foot={checks.reports ? 'GitHub shows these results as grokwork.' : 'On trial: GitHub does not see these results, and they block nothing.'}>
	{#snippet actions()}
		{#if canRun && r && busy}<Btn onclick={() => onstop(r.id)}>Stop</Btn>
		{:else if canRun}<Btn onclick={onrun}>{r ? 'Run again' : 'Run'}</Btn>{/if}
	{/snippet}
	{#if checks.waiting && (busy || !r)}<Row sub={checks.waiting} />{/if}
	{#if !r}
		<Row sub="Nothing was checked yet. A new commit is found within two minutes." />
	{:else}
		{#if r.note}<Row sub={r.note} />{/if}
		{#if checks.reports && r.reportError}<Row title="GitHub was not told" sub={r.reportError} />{/if}
		{#if r.ownFile}<Row sub="This pull request changes its own checks. Read .grokwork/checks.yaml in it before you trust them." />{/if}
		{#if r.conflict}<Row sub="It conflicts with {r.base}, so only the branch itself was checked." />{/if}
		{#each r.checks as c (c.name)}
			<Row title={c.name} href={at}>
				{#snippet meta()}<Status text={c.status} as={c.status === 'skipped' || c.status === 'passed' ? 'neutral' : undefined} />{#if c.seconds}<span class="nums">{took(c.seconds)}</span>{/if}{#if c.from}<span>from an earlier run</span>{/if}{#if c.error}<span>{c.error}</span>{/if}{/snippet}
			</Row>
		{/each}
		<Row title="All results and logs" href={at}>
			{#snippet meta()}<span class="mono">{sha7(r.sha)}</span>{#if checks.old}<Status text="Older commit" as="warning" />{/if}<span title={exact(r.queuedAt)}>{ago(r.queuedAt, true)}</span>{/snippet}
		</Row>
	{/if}
</Section>
