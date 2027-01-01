<script lang="ts">
	import type { CaseDetail } from '#lib/types.ts';
	import { next, steps } from './case.ts';
	// Where an open case is, and what has to happen next.
	let { c }: { c: CaseDetail } = $props();
	const way = $derived(steps(c.phase));
</script>

<section>
	<ol>
		{#each way.names as name, i (name)}
			<li class={{ done: i < way.now, now: i === way.now }} aria-current={i === way.now ? 'step' : undefined}>{name}</li>
		{/each}
	</ol>
	<p>{next(c)}</p>
</section>

<style>
	section {
		display: flex;
		flex-direction: column;
		gap: 12px;
		padding: 16px;
		border-radius: var(--radius);
		background: var(--cell);
	}
	ol {
		display: grid;
		grid-auto-flow: column;
		grid-auto-columns: minmax(min-content, 1fr);
		gap: 5px;
		padding: 0;
		list-style: none;
	}
	li {
		padding-top: 7px;
		border-top: 4px solid var(--fill);
		font-size: 12px;
		line-height: 15px;
		color: var(--sec);
	}
	.done {
		border-color: color-mix(in srgb, var(--blue) 45%, transparent);
	}
	.now {
		border-color: var(--blue);
		font-weight: 600;
		color: var(--ink);
	}
	:global([data-ui='mac']) section {
		padding: 0;
		border-radius: 0;
		background: none;
		max-width: 620px;
	}
</style>
