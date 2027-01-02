<script lang="ts">
	import { path, withQuery } from '#lib/api.ts';
	import { colorHunk, type Token } from '#lib/highlight.svelte.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import { Section, State } from '#lib/ui/index.ts';
	import DiffText from './DiffText.svelte';
	// What one recorded change did to one project file.
	let { project, id, file }: { project: string; id: string; file: string } = $props();
	const diff = new Resource<{ diff: string; clipped?: boolean }>(() => withQuery(path('projects', project, 'folder', 'diff'), { id, path: file }));
	// The lines before the first hunk only repeat the file's name.
	const lines = (d: string) => {
		const all = d.replace(/\n$/, '').split('\n');
		const at = all.findIndex((l) => l.startsWith('@@'));
		return at < 0 ? [] : all.slice(at);
	};
	// Each hunk is colored by itself: the code between two of them is missing.
	function inColor(rows: string[]) {
		const out: (Token[] | undefined)[] = [];
		for (let i = 0; i < rows.length; ) {
			let end = rows.findIndex((l, j) => j > i && l.startsWith('@@'));
			if (end < 0) end = rows.length;
			out.push(undefined, ...colorHunk(file, rows.slice(i + 1, end)));
			i = end;
		}
		return out;
	}
</script>

<State of={diff}>
	{#snippet children(d)}
		{const rows = $derived(lines(d.diff))}
		{const colors = $derived(inColor(rows))}
		<Section foot={d.clipped ? 'Only the start is shown.' : undefined}>
			{#if rows.length}
				<pre>{#each rows as l, i (i)}<span class={{ add: l.startsWith('+'), del: l.startsWith('-'), at: /^(@@|\\)/.test(l) }}>{#if /^(@@|\\)/.test(l)}{l}{:else}<DiffText tokens={colors[i]} text={l} />{/if}</span>{/each}</pre>
			{:else}<p>This file has no text to compare.</p>{/if}
		</Section>
	{/snippet}
</State>

<style>
	pre {
		margin: 0;
		padding: 8px 0;
		overflow-x: auto;
		border-block: 1px solid var(--line);
		font: 12px/20px var(--mono);
	}
	span {
		display: block;
		width: max-content;
		min-width: 100%;
		padding-right: var(--bleed);
		color: var(--ink);
	}
	.add {
		background: color-mix(in srgb, var(--ok) 15%, transparent);
	}
	.del {
		background: color-mix(in srgb, var(--stop) 12%, transparent);
	}
	.at {
		-webkit-user-select: none;
		user-select: none;
	}
	.at,
	p {
		color: var(--sec);
	}
</style>
