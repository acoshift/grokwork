<script lang="ts">
	import { ago, exact, plural, sha7, type Tone } from '#lib/format.ts';
	import { sessionPath, to } from '#lib/nav.ts';
	import type { QuickReview } from '#lib/types.ts';
	import { Btn, Row, Section, Status } from '#lib/ui/index.ts';

	// The text comes from a model that read someone's pull request, so it is shown as
	// plain text and never as Markdown.
	interface Props {
		review: QuickReview;
		canRun: boolean;
		onrun: () => Promise<unknown>;
		/** Sends the findings to a session. Left out when nothing can be fixed any more. */
		onfix?: () => Promise<unknown>;
	}
	let { review: q, canRun, onrun, onfix }: Props = $props();
	const tones: Record<string, Tone> = { high: 'bad', medium: 'warning', low: 'neutral' };
	const partly = $derived(q.unread?.length ?? 0);
	const deep = $derived(q.sensitive?.length ? `It changes ${q.sensitive.slice(0, 3).join(', ')}${q.sensitive.length > 3 ? ` and ${q.sensitive.length - 3} more` : ''}.` : q.deepReason);
</script>

{#if q.running || q.headSha || q.error || (canRun && q.canRun)}
	<Section
		title="Quick review"
		foot={q.headSha ? `By ${q.model}, from the changed lines only${partly ? `, without all of ${plural(partly, 'file')} of ${q.files}` : ''}. It can be wrong, and it does not block the merge.` : undefined}
	>
		{#snippet actions()}
			{#if q.running}<Status text="running" />
			{:else if q.findings?.length && q.fixSession}<Btn href={to(sessionPath(q.fixSession))}>Open fix session</Btn>
			{:else if q.findings?.length && !q.old && canRun && onfix}<Btn icon="bolt" onclick={onfix}>Fix findings</Btn>{/if}
			{#if !q.running && canRun && q.canRun}<Btn onclick={onrun}>{q.headSha || q.error ? 'Run again' : 'Run'}</Btn>{/if}
		{/snippet}
		{#if q.error && !q.running}<Row title="The last one failed" sub={q.error}>{#snippet meta()}<span>{ago(q.failedAt)}</span>{/snippet}</Row>{/if}
		{#if q.headSha}
			<Row title={q.summary}>
				{#snippet meta()}
					<Status text={q.findings?.length ? plural(q.findings.length, 'finding') : 'No findings'} as={q.high ? 'bad' : q.findings?.length ? 'warning' : 'good'} />
					{#if q.old}<Status text="Older commit" as="warning" />{/if}
					<span class="mono">{sha7(q.headSha)}</span>
					<span title={exact(q.at)}>{ago(q.at)}</span>
				{/snippet}
			</Row>
			{#if q.deep}<Row icon="warn" title="Consider a deep review" sub={deep} />{/if}
			{#each q.findings ?? [] as f, i (i)}
				<Row title={f.title} sub={f.detail}>
					{#snippet meta()}
						<Status text={f.severity} as={tones[f.severity]} />
						{#if f.file}<span class="mono where">{f.file}{f.line ? `:${f.line}` : ''}</span>{/if}
					{/snippet}
				</Row>
			{/each}
			{#each q.check ?? [] as c, i (i)}<Row icon="check" title={c} />{/each}
		{:else if !q.error}
			<Row sub={q.running ? 'A small model is reading the changes.' : 'A small model reads the changes and says what to look at.'} />
		{/if}
	</Section>
{/if}

<style>
	.where {
		overflow-wrap: anywhere;
	}
</style>
