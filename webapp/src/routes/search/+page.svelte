<script lang="ts">
	import { withQuery } from '#lib/api.ts';
	import { ago, namesProject } from '#lib/format.ts';
	import { me } from '#lib/me.svelte.ts';
	import { fromServer, isExternal, open, param, setParam } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { SearchResponse } from '#lib/types.ts';
	import { Chips, Empty, Page, Row, Search, Section, Slashes, State, Status } from '#lib/ui/index.ts';
	import { found } from '#lib/views/found.ts';
	import Found from '#lib/views/Found.svelte';

	const q = $derived(param('q'));
	const project = $derived(param('project'));
	const results = new Resource<SearchResponse>(() => (q ? withQuery('/search', { q, project }) : null));
	// An exact case key goes straight to its case.
	$effect(() => {
		const key = results.data?.redirect?.caseKey;
		if (key) void open(`/cases/${encodeURIComponent(key)}`);
	});
</script>

<Page title="Search">
	<div class="top">
		<div class="find"><Search label="Search cases, sessions, pull requests, issues" value={q} onsearch={(v) => setParam('q', v)} autofocus wide /></div>
		{#if (me.who?.projects.length ?? 0) > 1}
			<Chips label="Project" value={project} options={[{ value: '', label: 'All projects' }, ...me.who!.projects.map((p) => ({ value: p, label: p }))]} onpick={(v) => setParam('project', v)} />
		{/if}
	</div>
	{#if q}
		<State of={results}>
			{#snippet children(r)}
				{#each (r.groups ?? []).filter((g) => g.hits?.length) as g (g.kind)}
					<Section title={g.label} count={g.total ?? g.hits!.length} foot={g.capped ? `Showing the first ${g.hits!.length} of ${g.total}.` : undefined}>
						{#each g.hits ?? [] as h, i (i)}
							{const link = $derived(fromServer(h.href))}
							{const f = $derived(found(h, q))}
							<Row href={link || undefined} external={!!link && isExternal(link)} trail={h.at && !f.steps ? ago(h.at, true) : undefined}>
								<span class="title"><Found text={h.title ?? ''} {q} /></span>
								<span class="sub facts">
									<Status text={f.status?.text} as={f.status?.tone} />
									{#each f.facts as fact, n (n)}<span><Found text={fact} {q} /></span>{/each}
									{#if h.project && !project && !f.facts.some((x) => namesProject(x, h.project))}<span>{h.project}</span>{/if}
									{#if h.badge === 'Linear' || h.badge === 'ClickUp'}<span>{h.badge}</span>{/if}
									{#if h.at && f.steps}<span>{ago(h.at, true)}</span>{/if}
								</span>
								{#snippet end()}{#if f.steps}<Slashes steps={f.steps} />{/if}{/snippet}
							</Row>
						{/each}
					</Section>
				{/each}
				{#if !r.total}<Empty title="No results for “{q}”" text="Try fewer words, or a number such as 128." />{/if}
				{#if r.commitNote || !r.commitsSearched}
					<Section title="Commits"><p class="sec note">{project && r.commitNote ? r.commitNote : 'Choose a project to search its commits.'}</p></Section>
				{/if}
			{/snippet}
		</State>
	{:else}
		<Empty title="Search everything" text="Cases, sessions, pull requests, and issues. A case key opens its case." />
	{/if}
</Page>

<style>
	.top {
		display: flex;
		flex-direction: column;
		gap: 12px;
		max-width: 720px;
	}
	.find {
		display: flex;
	}
	.title {
		line-height: 22px;
		font-weight: 500;
		overflow-wrap: anywhere;
	}
	.sub {
		font-size: var(--sub);
		line-height: 20px;
		color: var(--sec);
		overflow-wrap: anywhere;
	}
	.note {
		padding: 4px 0;
	}
</style>
