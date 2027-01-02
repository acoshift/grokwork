<script lang="ts">
	import { page } from '$app/state';
	import { path, post, withQuery } from '#lib/api.ts';
	import { ago, refName } from '#lib/format.ts';
	import { param } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { LiveRun, PRDetail } from '#lib/types.ts';
	import { Composer, Empty, Markdown, Page, State } from '#lib/ui/index.ts';
	import LiveTurn from '#lib/views/LiveTurn.svelte';
	import ModelField from '#lib/views/ModelField.svelte';
	import SessionFiles from '#lib/views/SessionFiles.svelte';
	import { stick } from '#lib/views/stick.svelte.ts';

	const p = $derived(page.params as { owner: string; repo: string; n: string });
	const at = $derived(path('prs', p.owner, p.repo, p.n));
	const project = $derived(param('project'));
	const thread = new Resource<LiveRun>(() => withQuery(at + '/ask', { project }), { live: ['history'], poll: (d) => (d?.running ? 2000 : 0) });
	const pr = new Resource<PRDetail>(() => withQuery(at, { project }));
	let model = $state('');
	let scroller = $state<HTMLElement>();
	const pinned = stick(() => scroller, () => at);
</script>

<Page title="Ask about {refName(p.repo, p.n)}" subtitle="Ask about {refName(p.repo, p.n)}" inline late back={withQuery(at, { project })} bind:scroller>
	{#snippet bottom()}
		<Composer
			label="Ask about this change"
			draft={'ask' + at}
			attach
			project={pr.data?.project}
			next={thread.data?.running ? undefined : thread.data?.turns?.at(-1)?.next}
			send={async (prompt, attachments) => {
				await post(at + '/ask', { prompt, ...(attachments.length ? { attachments } : {}), ...(project ? { project } : {}), ...(model ? { model } : {}) });
				await thread.reload();
				pinned.now();
			}}
		/>
	{/snippet}
	<State of={thread}>
		{#snippet children(t)}
			<div class="talk">
				<p class="sec note">Only you see this. Nothing is posted on GitHub.</p>
				{#each t.turns ?? [] as turn, i (turn.n ?? i)}
					<article>
						<div class="bubble"><Markdown text={turn.prompt} project={pr.data?.project} repo="{p.owner}/{p.repo}" /></div>
						{#if t.sessionId && turn.n}<SessionFiles id={t.sessionId} files={turn.files} from={turn.n} sent />{/if}
						<Markdown text={turn.response} project={pr.data?.project} repo="{p.owner}/{p.repo}" />
						{#if turn.error}<p class="del">{turn.error}</p>{/if}
						<span class="small sec">{ago(turn.at, true)}</span>
					</article>
				{/each}
				{#if t.running}<LiveTurn run={t} id={t.sessionId} files={t.runFiles} after={t.turns?.length} project={pr.data?.project} />
				{:else if !t.turns?.length}
					<Empty title={pr.data?.title ?? 'Ask about this pull request'} text="An agent reads the change and the code around it, and answers here." />
					{#if pr.data?.project}<div class="model"><ModelField project={pr.data.project} kind="ask" bind:value={model} /></div>{/if}
				{/if}
			</div>
		{/snippet}
	</State>
</Page>

<style>
	article {
		display: flex;
		flex-direction: column;
		gap: 14px;
	}
	.note {
		font-size: var(--sub);
	}
	.model {
		max-width: 340px;
	}
</style>
