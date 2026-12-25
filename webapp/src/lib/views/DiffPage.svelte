<script lang="ts">
	import { withQuery, type Query } from '#lib/api.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { DiffIndex } from '#lib/types.ts';
	import { Page, Segmented, State } from '#lib/ui/index.ts';
	import DiffView from './DiffView.svelte';
	let { title, subtitle, back, path, query = {}, review }: { title: string; subtitle?: string; back: string; path: string; query?: Query; review: string } = $props();
	// Empty until one is picked: the server opens the first one with changes.
	let repo = $state('');
	const q = $derived<Query>(repo ? { ...query, repo } : query);
	const index = new Resource<DiffIndex>(() => withQuery(path, q));
	const marks = (d: DiffIndex) => [review, d.repo, d.base].filter(Boolean).join(':');
</script>

<Page {title} {subtitle} inline {back} wide>
	<State of={index}>
		{#snippet children(data)}
			{#if (data.repos?.length ?? 0) > 1}
				<div class="repos"><Segmented label="Repository" options={data.repos!.map((r) => ({ value: r, label: r }))} value={data.repo ?? ''} onpick={(r) => (repo = r)} /></div>
			{/if}
			{#key data.repo}
				<DiffView index={data} file={(f) => withQuery(path, { ...query, ...(data.repo ? { repo: data.repo } : {}), path: f.path, old: f.oldPath })} review={marks(data)} />
			{/key}
		{/snippet}
	</State>
</Page>

<style>
	.repos {
		display: flex;
		margin-bottom: 12px;
		overflow-x: auto;
	}
</style>
