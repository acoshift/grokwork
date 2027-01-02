<script lang="ts">
	import { ago, exact, plural } from '#lib/format.ts';
	import type { PRCheckRun } from '#lib/types.ts';
	import { Btn, Row, Section, Status } from '#lib/ui/index.ts';
	import { checkLog, checkTook, checkWord } from './checks.ts';
	// The checks on GitHub of a pull request, each with its time and its log.
	let { runs }: { runs: PRCheckRun[] } = $props();
	const MAX = 6;
	const ORDER = ['fail', 'pending', 'cancel', 'pass', 'skipping'];
	const at = (c: PRCheckRun) => (ORDER.indexOf(c.result) + ORDER.length + 1) % (ORDER.length + 1);
	// What failed or still runs comes first, and is never behind Show all.
	const sorted = $derived(runs.toSorted((a, b) => at(a) - at(b)));
	const first = $derived(Math.max(MAX, runs.filter((c) => c.result === 'fail' || c.result === 'pending').length));
	let all = $state(false);
	const shown = $derived(all ? sorted : sorted.slice(0, first));
</script>

<Section title="Checks on GitHub" count={runs.length}>
	{#each shown as c, i (i)}
		{const log = $derived(checkLog(c))}
		{const time = $derived(checkTook(c))}
		<Row title={c.name}>
			{#snippet meta()}<Status {...checkWord(c)} />{#if time}<span class="nums">{time}</span>{/if}{#if c.finishedAt}<span title={exact(c.finishedAt)}>{ago(c.finishedAt)}</span>{/if}{/snippet}
			{#snippet end()}{#if log}<Btn href={log} label="Log of {c.name} on GitHub">Log</Btn>{/if}{/snippet}
		</Row>
	{/each}
	{#if sorted.length > shown.length}<Row title="Show {plural(sorted.length - shown.length, 'more check')}" onclick={() => (all = true)} />{/if}
</Section>
