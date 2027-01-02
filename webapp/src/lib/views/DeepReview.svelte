<script lang="ts">
	import { path } from '#lib/api.ts';
	import { device } from '#lib/device.svelte.ts';
	import { ago, exact, person, plural, sha7, type Tone } from '#lib/format.ts';
	import { me } from '#lib/me.svelte.ts';
	import { sessionPath, to } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { LiveRun, PRDeepReview } from '#lib/types.ts';
	import { Btn, Field, FormSheet, Row, Section, Status } from '#lib/ui/index.ts';
	import ModelField from './ModelField.svelte';

	// An agent wrote this after it read someone's pull request, so it is shown as plain
	// text and never as Markdown.
	interface Props {
		review: PRDeepReview;
		project: string;
		/** Starts a review. It goes on in the background, and the result comes to this page. */
		onrun: (body?: { model?: string; extra?: string }) => Promise<unknown>;
		onstop: (sessionId: string) => Promise<unknown>;
		/** Sends the findings to a session. Left out when nothing can be fixed any more. */
		onfix?: () => Promise<unknown>;
		/** The review that ran is over. */
		onend: () => Promise<unknown>;
	}
	let { review, project, onrun, onstop, onfix, onend }: Props = $props();
	const tones: Record<string, Tone> = { critical: 'bad', high: 'bad', medium: 'warning', low: 'neutral' };
	const run = $derived(review.run);
	const d = $derived(review.result);
	const running = $derived(run?.state === 'running');
	// What went wrong with the newest one. An older result stays below it.
	const broken = $derived(run?.state === 'failed' || run?.state === 'stopped');
	const canRun = $derived(me.canStart(project));
	const may = $derived(canRun && !running && !review.blocked);
	// The log is an agent's whole work, which is for people who work on the code.
	const log = (id: string) => (me.canShip(project) ? to(sessionPath(id, project)) : undefined);
	const findings = $derived(d?.findings?.length ?? 0);
	const fixable = $derived(!running && findings > 0 && !!(d?.fixSession || (!d?.old && canRun && onfix)));

	const live = new Resource<LiveRun>(() => (running ? path('sessions', run!.sessionId, 'live') : null), { live: ['dashboard'], poll: () => 5000 });
	$effect(() => {
		if (running && live.data?.running === false) void onend();
	});

	let options = $state(false);
	let model = $state('');
	let extra = $state('');
	async function runWith() {
		await onrun({ ...(model ? { model } : {}), ...(extra.trim() ? { extra: extra.trim() } : {}) });
		model = extra = '';
	}
</script>

{#snippet logLink(id: string)}
	{#if log(id)}<a href={log(id)}>Full log</a>{/if}
{/snippet}

{#if run || d || canRun}
	<Section
		title="Deep review"
		foot={d ? `By ${d.model}, started by ${person(d.by, d.byId)}. An agent read the whole change and the code around it. It can be wrong, and it blocks nothing.` : undefined}
	>
		{#snippet actions()}
			{#if running}
				<Status text="running" />
				{#if me.controls(run?.byId)}<Btn confirm={{ title: 'Stop this review?', message: 'There will be no result.', ok: 'Stop' }} onclick={() => onstop(run!.sessionId)}>Stop</Btn>{/if}
			{:else if findings && d?.fixSession}<Btn href={to(sessionPath(d.fixSession, project))}>Open fix session</Btn>
			{:else if findings && !d?.old && canRun && onfix}<Btn icon="bolt" onclick={onfix}>Fix findings</Btn>{/if}
			{#if may}
				<!-- A phone has no room for three. The sheet behind the last one runs it too. -->
				{#if !(device.phone && fixable)}<Btn onclick={() => onrun()}>{run || d ? 'Run again' : 'Run'}</Btn>{/if}
				<Btn icon="more" label={device.phone && fixable ? 'Run again' : 'Model and instructions'} onclick={() => (options = true)} />
			{/if}
		{/snippet}
		{#if running && run}
			<Row title={live.data?.activity || run.activity || 'Starting'}>
				{#snippet meta()}
					<span class="nums">{live.data?.elapsed || run.elapsed}</span>
					<span>Started by {person(run.by, run.byId)}</span>
					{#if run.model}<span>{run.model}</span>{/if}
					<span class="mono">{sha7(run.headSha)}</span>
					{#if run.old}<Status text="Older commit" as="warning" />{/if}
				{/snippet}
			</Row>
		{:else if broken && run}
			<Row title={run.state === 'failed' ? 'The last one failed' : `Stopped${run.stoppedBy ? ` by ${run.stoppedBy}` : ''}`} sub={run.error}>
				{#snippet meta()}<span title={exact(run.endedAt)}>{ago(run.endedAt)}</span>{@render logLink(run.sessionId)}{/snippet}
			</Row>
		{/if}
		{#if review.blocked && !running && canRun}<Row icon="warn" title="Cannot start now" sub={review.blocked} />{/if}
		{#if d}
			<Row title={d.summary ?? ''}>
				{#snippet meta()}
					<Status text={findings ? plural(findings, 'finding') : 'No findings'} as={d.high ? 'bad' : findings ? 'warning' : 'good'} />
					{#if d.old}<Status text="Older commit" as="warning" />{/if}
					<span class="mono">{sha7(d.headSha)}</span>
					<span title={exact(d.endedAt)}>{ago(d.endedAt)}</span>
					{#if d.commentUrl?.startsWith('https://')}<a href={d.commentUrl} target="_blank" rel="noopener noreferrer">On GitHub</a>{/if}
					{@render logLink(d.sessionId)}
				{/snippet}
			</Row>
			{#if d.commentError}<Row icon="warn" title="Not posted on GitHub" sub={d.commentError} />{/if}
			{#each d.findings ?? [] as f, i (i)}
				<Row title={f.title} sub={f.detail}>
					{#snippet meta()}
						<Status text={f.severity} as={tones[f.severity]} />
						{#if f.file}<span class="mono where">{f.file}{f.line ? `:${f.line}` : ''}</span>{/if}
					{/snippet}
				</Row>
			{/each}
			{#if d.notCovered}<Row title="Not covered" sub={d.notCovered} />{/if}
		{:else if !run && !review.blocked}
			<Row
				icon={review.suggested ? 'warn' : undefined}
				title={review.suggested ? 'Suggested for this change' : undefined}
				sub={review.suggested || 'An agent reads the whole change and the code around it.'}
			>
				{#snippet meta()}{#if review.defaultModel}<span>{review.defaultModel}</span>{/if}<span>Takes several minutes</span>{/snippet}
			</Row>
		{/if}
	</Section>

	<FormSheet title="Deep review" ok="Run" bind:open={options} submit={runWith}>
		<ModelField {project} kind="review" bind:value={model} />
		<Field label="Extra instructions" rows={3} placeholder="Optional" {project} bind:value={extra} />
	</FormSheet>
{/if}

<style>
	.where {
		overflow-wrap: anywhere;
	}
	a {
		color: var(--blue);
	}
</style>
