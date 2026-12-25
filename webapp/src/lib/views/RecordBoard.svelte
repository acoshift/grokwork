<script lang="ts" generics="D, T">
	import type { Snippet } from 'svelte';
	import { path } from '#lib/api.ts';
	import { device } from '#lib/device.svelte.ts';
	import { param, setParam } from '#lib/nav.ts';
	import type { Resource } from '#lib/query.svelte.ts';
	import { Board, Empty, Page, State, type Col } from '#lib/ui/index.ts';
	import type { IconName } from '#lib/ui/icons.ts';
	// A project's list of one kind of record, with the picked one beside it.
	interface Props {
		title: string;
		/** What one is called, for the empty states. */
		one: string;
		icon: IconName;
		project: string;
		of: Resource<D>;
		rows: (data: D) => T[];
		cols: Col<T>[];
		key: (row: T) => string;
		href: (row: T) => string;
		detail: Snippet<[string]>;
		controls?: Snippet;
		actions?: Snippet;
		below?: Snippet<[D]>;
		above?: Snippet<[D]>;
		empty?: string;
		checked?: string[];
		oncheck?: (keys: string[]) => void;
		canCheck?: (row: T) => boolean;
		min?: number;
	}
	let { title, one, icon, project, of, rows, cols, key, href, detail, controls, actions, below, above, empty, checked, oncheck, canCheck, min }: Props = $props();
	const sel = $derived(param('sel'));
	const n = $derived(of.data === undefined ? undefined : rows(of.data).length);
</script>

<Page {title} subtitle={project} back={device.phone ? path('projects', project) : undefined} flush {controls} {actions} sideOpen={!!sel} status={n === undefined ? ' ' : `${n} shown`}>
	{#snippet side()}
		{#if sel}{#key sel}{@render detail(sel)}{/key}{:else}<Empty {icon} title="No {one} selected" />{/if}
	{/snippet}
	<State {of}>
		{#snippet children(data)}
			{const list = $derived(rows(data))}
			{@render above?.(data)}
			{#if list.length}
				<Board label={title} rows={list} {cols} {key} {href} selected={sel} onselect={(k) => setParam('sel', k)} {checked} {oncheck} {canCheck} {min} />
			{:else}
				<Empty {icon} title="Nothing here" text={empty} />
			{/if}
			{@render below?.(data)}
		{/snippet}
	</State>
</Page>
