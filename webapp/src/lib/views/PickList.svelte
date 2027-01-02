<script lang="ts" generics="T">
	import type { Snippet } from 'svelte';
	import { Section } from '#lib/ui/index.ts';
	import { arrows } from './pick.ts';
	// Rows in groups, for a page that shows the picked one beside them. row draws one,
	// with side={side}. Groups without rows are left out.
	interface Props {
		groups: { title?: string; rows: T[]; foot?: string }[];
		key: (row: T) => string;
		side: boolean;
		row: Snippet<[T]>;
	}
	let { groups, key, side, row }: Props = $props();
</script>

<div class={['stack', { side }]} {@attach arrows}>
	{#each groups.filter((g) => g.rows.length) as g (g.title)}
		<Section title={g.title} count={g.title ? g.rows.length : undefined} foot={g.foot}>
			<div class="rows">{#each g.rows as r (key(r))}{@render row(r)}{/each}</div>
		</Section>
	{/each}
</div>

<style>
	/* The picked row is filled, and that reaches past the text. */
	.side {
		--bleed: 0px;
	}
	.side .rows {
		margin-inline: -14px;
	}
</style>
