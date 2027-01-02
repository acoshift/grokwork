<script lang="ts">
	import { bytes } from '#lib/format.ts';
	import { colorFile } from '#lib/highlight.svelte.ts';
	import Btn from '../Btn.svelte';
	import Code from '../Code.svelte';
	import Markdown from '../Markdown.svelte';
	import { rowsOf, textOf } from './kind';
	// Text of any kind. HTML is text too: it is shown, and never run.
	let { name, blob, as }: { name: string; blob: Blob; as: 'text' | 'markdown' | 'table' } = $props();
	const STEP = 200_000;
	const MOST = 8 * STEP;
	let limit = $state(STEP);
	let text = $state.raw<string>();
	$effect(() => {
		const all = blob;
		const to = limit;
		let live = true;
		void textOf(all, to).then((t) => live && (text = t));
		return () => (live = false);
	});
	// A part of a Markdown file can end inside of a list or a code block.
	const show = $derived(as === 'markdown' && blob.size > STEP ? 'text' : as);
	const colors = $derived(show === 'text' && text ? colorFile(name, text) : undefined);
	const rows = $derived(show === 'table' && text !== undefined ? rowsOf(text, name) : []);
	const cut = $derived(text !== undefined && blob.size > limit);
</script>

{#if text === undefined}<!-- It takes a moment at most. -->
{:else if show === 'markdown'}<div class="page"><Markdown {text} plain /></div>
{:else if show === 'table'}
	<table>
		<thead><tr>{#each rows[0] ?? [] as c, i (i)}<th scope="col">{c}</th>{/each}</tr></thead>
		<tbody>{#each rows.slice(1) as r, n (n)}<tr>{#each r as c, i (i)}<td>{c}</td>{/each}</tr>{/each}</tbody>
	</table>
{:else}<pre>{#if colors}{#each colors as line, i (i)}<Code tokens={line} />{'\n'}{/each}{:else}{text}{/if}</pre>{/if}
{#if cut}
	<div class="more">
		<span class="sec small">The first {bytes(limit)} of {bytes(blob.size)}.{limit >= MOST ? ' Save the file to read the rest.' : ''}</span>
		{#if limit < MOST}<Btn onclick={() => (limit *= 2)}>Show more</Btn>{/if}
	</div>
{/if}

<style>
	.page {
		max-width: 820px;
		margin: 0 auto;
		padding: 20px;
	}
	pre {
		padding: 16px;
		font: 12.5px/1.6 var(--mono);
		white-space: pre-wrap;
		overflow-wrap: anywhere;
		tab-size: 4;
	}
	table {
		border-collapse: separate;
		border-spacing: 0;
		font-size: 13px;
	}
	th,
	td {
		max-width: 360px;
		padding: 8px 12px;
		border-right: 0.5px solid var(--line);
		border-bottom: 0.5px solid var(--line);
		text-align: left;
		vertical-align: top;
		white-space: pre-wrap;
		overflow-wrap: break-word;
		min-width: 64px;
	}
	th {
		position: sticky;
		top: 0;
		background: color-mix(in srgb, var(--cell), var(--ink) 6%);
		font-weight: 600;
	}
	.more {
		position: sticky;
		left: 0;
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		justify-content: center;
		gap: 12px;
		padding: 16px;
	}
</style>
