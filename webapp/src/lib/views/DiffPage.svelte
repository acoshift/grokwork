<script lang="ts">
	import { withQuery, type Query } from '#lib/api.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { DiffIndex } from '#lib/types.ts';
	import { Page, State } from '#lib/ui/index.ts';
	import DiffView from './DiffView.svelte';
	let { title, subtitle, back, path, query = {}, review }: { title: string; subtitle?: string; back: string; path: string; query?: Query; review: string } = $props();
	const index = new Resource<DiffIndex>(() => withQuery(path, query));
</script>

<Page {title} {subtitle} inline {back} wide>
	<State of={index}>
		{#snippet children(data)}<DiffView index={data} file={(f) => withQuery(path, { ...query, path: f.path, old: f.oldPath })} review={data.base ? `${review}:${data.base}` : review} />{/snippet}
	</State>
</Page>
