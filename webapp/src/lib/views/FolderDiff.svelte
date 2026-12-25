<script lang="ts">
	import { path, withQuery } from '#lib/api.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import { Section, State } from '#lib/ui/index.ts';
	// What one recorded change did to one project file.
	let { project, id, file }: { project: string; id: string; file: string } = $props();
	const diff = new Resource<{ diff: string; clipped?: boolean }>(() => withQuery(path('projects', project, 'folder', 'diff'), { id, path: file }));
	// The lines before the first hunk only repeat the file's name.
	const lines = (d: string) => {
		const all = d.replace(/\n$/, '').split('\n');
		const at = all.findIndex((l) => l.startsWith('@@'));
		return at < 0 ? [] : all.slice(at);
	};
</script>

<State of={diff}>
	{#snippet children(d)}
		{const rows = $derived(lines(d.diff))}
		<Section foot={d.clipped ? 'Only the start is shown.' : undefined}>
			{#if rows.length}
				<pre>{#each rows as l, i (i)}<span class={{ add: l.startsWith('+'), del: l.startsWith('-'), at: l.startsWith('@@') }}>{l + '\n'}</span>{/each}</pre>
			{:else}<p>This file has no text to compare.</p>{/if}
		</Section>
	{/snippet}
</State>

<style>
	pre {
		margin: 0;
		padding: 10px 0;
		overflow-x: auto;
		font: 12px/1.6 var(--mono);
	}
	span {
		display: block;
		width: max-content;
		min-width: 100%;
		padding: 0 14px;
	}
	.add {
		background: color-mix(in srgb, var(--green) 14%, transparent);
	}
	.del {
		background: color-mix(in srgb, var(--red) 12%, transparent);
	}
	.at,
	p {
		color: var(--sec);
	}
	p {
		padding: 12px 16px;
	}
</style>
