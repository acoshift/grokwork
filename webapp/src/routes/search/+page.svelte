<script lang="ts">
	import { withQuery } from '#lib/api.ts';
	import { device } from '#lib/device.svelte.ts';
	import { me } from '#lib/me.svelte.ts';
	import { fromServer, isExternal, open, param, setParam } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { SearchResponse } from '#lib/types.ts';
	import { Empty, Page, Pop, Row, Search, Section, State, Status } from '#lib/ui/index.ts';

	const q = $derived(param('q'));
	const project = $derived(param('project'));
	const results = new Resource<SearchResponse>(() => (q ? withQuery('/search', { q, project }) : null));
	// An exact case key goes straight to its case.
	$effect(() => {
		const key = results.data?.redirect?.caseKey;
		if (key) void open(`/cases/${encodeURIComponent(key)}`);
	});
</script>

{#snippet picker()}
	<Pop label="Project" value={project} options={[{ value: '', label: 'All projects' }, ...(me.who?.projects ?? [])]} onpick={(v) => setParam('project', v)} />
{/snippet}

<Page title="Search" controls={picker}>
	<div class={{ field: device.mac }}><Search label="Search cases, sessions, pull requests, issues" value={q} onsearch={(v) => setParam('q', v)} autofocus wide /></div>
	{#if q}
		<State of={results}>
			{#snippet children(r)}
				{#each (r.groups ?? []).filter((g) => g.hits?.length) as g (g.kind)}
					<Section title="{g.label} ({g.total ?? g.hits!.length})" foot={g.capped ? `Showing the first ${g.hits!.length} of ${g.total}.` : undefined}>
						{#each g.hits ?? [] as h, i (i)}
							{const link = $derived(fromServer(h.href))}
							<Row title={h.title} href={link || undefined} external={!!link && isExternal(link)}>
								{#snippet meta()}
									<Status text={h.badge} />
									{#if h.mono}<span class="mono">{h.mono}</span>{/if}
									{#if h.project && !project}<span>{h.project}</span>{/if}
									{#if h.detail}<span>{h.detail}</span>{/if}
								{/snippet}
							</Row>
						{/each}
					</Section>
				{/each}
				{#if !r.total}<Empty icon="search" title="No results for “{q}”" />{/if}
				{#if r.commitNote || !r.commitsSearched}<p class="sec small inset">{r.commitNote || 'Pick a project to search its commits too.'}</p>{/if}
			{/snippet}
		</State>
	{:else}
		<Empty icon="search" title="Search everything" text="Cases, sessions, pull requests, and issues. A case key opens its case." />
	{/if}
</Page>

<style>
	.field {
		display: flex;
		max-width: 520px;
	}
</style>
