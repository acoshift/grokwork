<script lang="ts">
	import { withQuery, type Query } from '#lib/api.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { DiffIndex } from '#lib/types.ts';
	import { Page, State } from '#lib/ui/index.ts';
	import DiffView from './DiffView.svelte';
	let { title, subtitle, back, path, query = {} }: { title: string; subtitle?: string; back: string; path: string; query?: Query } = $props();
	const index = new Resource<DiffIndex>(() => withQuery(path, query));
</script>

<Page {title} {subtitle} inline {back} wide>
	<State of={index}>
		{#snippet children(data)}<DiffView index={data} file={(p) => withQuery(path, { ...query, path: p })} />{/snippet}
	</State>
</Page>
