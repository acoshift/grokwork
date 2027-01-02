<script lang="ts">
	import { ago, exact } from '#lib/format.ts';
	import { Section, Status } from '#lib/ui/index.ts';
	import { autoOf, quotasOf, room, when, type Quota } from './models';
	import type { Conf } from './schema';

	// How full the plan of each account is.
	let { conf }: { conf: Conf } = $props();

	const WINDOWS: Record<string, string> = { five_hour: '5 hours', seven_day: '7 days', weekly: 'Week', monthly: 'Month' };
	const mark = $derived(conf.model === 'auto' ? autoOf(conf).maxUsedPercent : undefined);
	const resets = (q: Quota) => (q.blockedUntil && !q.windows.some((w) => w.resetsAt === q.blockedUntil) ? q.blockedUntil : '');
</script>

<Section
	title="Plan limits"
	foot="{mark ? `The mark at ${mark}% is where Auto moves on to the next plan. ` : ''}Claude and Grok are asked every 5 minutes while a setting uses them, and Gemini while it is installed and one of its models is on. A project’s own Claude account is asked when you open this page, with one very short request. Gemini has no limits to show when it is paid by use."
>
	{#each quotasOf(conf) as q (q.account)}
		{const r = $derived(room(q, mark))}
		<div class="plan">
			<div class="line name"><span class="grow">{q.projects.length ? `${q.agent} account of ${q.projects.join(', ')}` : q.agent}</span><Status text={r.text} as={r.tone} /></div>
			{#if q.signedOut}<p>Run “agy login” on the server, as the user that runs Grok Work. After a sign-in over SSH, see “Gemini models” in the README.</p>{/if}
			{#each q.windows as w (w.name)}
				{const full = $derived(w.usedPercent >= 100)}
				<div class="bar" aria-hidden="true">
					<i class={{ full }} style:width="{Math.min(100, w.usedPercent)}%"></i>{#if mark}<b style:left="{mark}%"></b>{/if}
				</div>
				<div class="line small"><span class="grow">{WINDOWS[w.name] ?? w.name}, {w.usedPercent}% used</span>{#if w.resetsAt}<span title={exact(w.resetsAt)}>Resets {when(w.resetsAt)}</span>{/if}</div>
			{/each}
			<!-- A full window says when it resets. A refusal without one has only this. -->
			{#if resets(q)}<div class="small">Refused until {when(resets(q))}</div>{/if}
			{#if q.observedAt}<div class="small">Read {ago(q.observedAt)}</div>{/if}
		</div>
	{/each}
</Section>

<style>
	.plan {
		padding: 10px var(--bleed) 10px 0;
	}
	.line {
		display: flex;
		align-items: baseline;
		justify-content: space-between;
		gap: 12px;
	}
	.name {
		line-height: 22px;
		font-weight: 500;
	}
	.name :global(.status) {
		font-size: var(--sub);
	}
	.small,
	p {
		font-size: 13px;
		line-height: 18px;
		color: var(--sec);
	}
	.bar {
		position: relative;
		height: 10px;
		margin: 8px 0 4px;
		overflow: hidden;
		border-radius: 5px;
		background: var(--fill);
	}
	i {
		display: block;
		height: 100%;
		background: var(--ink);
	}
	.full {
		background: var(--stop);
	}
	b {
		position: absolute;
		top: 0;
		width: 2px;
		height: 100%;
		background: var(--sec);
	}
</style>
