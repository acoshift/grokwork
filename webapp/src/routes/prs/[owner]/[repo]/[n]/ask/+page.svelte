<script lang="ts">
	import { page } from '$app/state';
	import { path, post, withQuery } from '#lib/api.ts';
	import { ago } from '#lib/format.ts';
	import { param } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { LiveRun, PRDetail } from '#lib/types.ts';
	import { Composer, Empty, Markdown, Page, State } from '#lib/ui/index.ts';
	import LiveTurn from '#lib/views/LiveTurn.svelte';
	import ModelField from '#lib/views/ModelField.svelte';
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

<Page title="Ask" subtitle={pr.data?.title ?? `#${p.n}`} inline back={withQuery(at, { project })} bind:scroller>
	{#snippet bottom()}
		<Composer
			label="Ask about this pull request…"
			draft={'ask' + at}
			project={pr.data?.project}
			next={thread.data?.running ? undefined : thread.data?.turns?.at(-1)?.next}
			send={async (prompt) => {
				await post(at + '/ask', { prompt, ...(project ? { project } : {}), ...(model ? { model } : {}) });
				await thread.reload();
				pinned.now();
			}}
		/>
	{/snippet}
	<State of={thread}>
		{#snippet children(t)}
			<div class="talk">
				{#each t.turns ?? [] as turn, i (turn.n ?? i)}
					<article>
						<div class="ask"><Markdown text={turn.prompt} project={pr.data?.project} repo="{p.owner}/{p.repo}" /></div>
						<Markdown text={turn.response} project={pr.data?.project} repo="{p.owner}/{p.repo}" />
						{#if turn.error}<p class="del">{turn.error}</p>{/if}
						<span class="small sec">{ago(turn.at)}</span>
					</article>
				{/each}
				{#if t.running}<LiveTurn run={t} project={pr.data?.project} />
				{:else if !t.turns?.length}
					<Empty icon="ask" title="Ask about this pull request" text="Only you see this thread. Nothing is posted to GitHub.">
						{#if pr.data?.project}<div class="model"><ModelField project={pr.data.project} kind="ask" bind:value={model} /></div>{/if}
					</Empty>
				{/if}
			</div>
		{/snippet}
	</State>
</Page>

<style>
	.talk {
		display: flex;
		flex-direction: column;
		gap: 26px;
		width: 100%;
		max-width: 680px;
		margin: 0 auto;
	}
	article {
		display: flex;
		flex-direction: column;
		gap: 10px;
	}
	.ask {
		padding: 10px 14px;
		border-radius: 16px;
		background: var(--fill);
	}
	.model {
		width: 260px;
		margin-top: 12px;
		text-align: left;
	}
</style>
